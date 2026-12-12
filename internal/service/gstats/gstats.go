// Package gstats is GameSpy persistent storage and game stats on TCP 29920:
// game authentication, profile authentication (password proof, auth token,
// CD key), per-profile persistent data and game snapshots.
// docs/services/gstats.md describes it.
package gstats

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"strconv"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Port is the well-known gstats TCP port.
const Port = 29920

// Profile is the part of an account profile gstats needs.
type Profile struct {
	ID, UserID int
	Nick       string
}

// Errors an Accounts implementation returns; each selects the \errmsg\ of a
// failed \pauthr\ or \getpidr\. storage.ErrNotFound counts as ErrNoSuchProfile.
var (
	ErrNoSuchProfile  = errors.New("gstats: no such profile")
	ErrBadCredentials = errors.New("gstats: invalid credentials")
	ErrBadUniqueNick  = errors.New("gstats: invalid uniquenick")
)

// Accounts is what gstats needs from the accounts service.
type Accounts interface {
	// Profile finds a profile by ID.
	Profile(ctx context.Context, id int) (Profile, error)
	// AuthProfile checks a password proof: response is the hex MD5 of the
	// user's password followed by challenge (web backend ProfileIDAuth).
	AuthProfile(ctx context.Context, profileID int, challenge, response string) (Profile, error)
	// AuthToken checks a GP auth token (web backend PreAuth): response is
	// the hex MD5 of the token's signature followed by challenge.
	AuthToken(ctx context.Context, token, challenge, response string) (Profile, error)
	// UserProfile finds the user's profile with nick, creating it when the
	// user has none (web backend LookupProfileFromCDKey).
	UserProfile(ctx context.Context, userID int, nick string) (Profile, error)
}

// Store is the storage gstats uses.
type Store interface {
	PersistData(ctx context.Context, k storage.PersistKey, since time.Time) (storage.PersistData, error)
	SetPersistData(ctx context.Context, k storage.PersistKey, data []byte) (time.Time, error)
	PersistValues(ctx context.Context, k storage.PersistKey, keys []string, since time.Time) ([]storage.PersistValue, error)
	SetPersistValues(ctx context.Context, k storage.PersistKey, values []storage.PersistValue) (time.Time, error)
	CreateGameSnapshot(ctx context.Context, gameID, profileID int, ip, challenge string) (int64, error)
	AppendGameSnapshot(ctx context.Context, id int64, u storage.GameSnapshotUpdate) error
	GameSnapshot(ctx context.Context, id int64) (storage.GameSnapshot, error)
	CDKeyByHash(ctx context.Context, gameID int, hash string) (storage.CDKey, error)
	CDKeyProfiles(ctx context.Context, cdkeyID int64) ([]int, error)
}

// SnapshotProcessor receives each completed game snapshot (upstream
// published it to the openspy.gamestats exchange). It runs without Runtime.Mu.
type SnapshotProcessor interface {
	SnapshotCompleted(ctx context.Context, s storage.GameSnapshot)
}

// Deps are the service's collaborators; Processor is optional.
type Deps struct {
	Accounts  Accounts
	Store     Store
	Processor SnapshotProcessor
}

// Options are the service's settings; zero values take the defaults.
type Options struct {
	// KeepAlive is how often the server sends \ka\ (upstream 600 s).
	KeepAlive time.Duration
	// IdleTimeout closes a silent connection (default 1 h; upstream none).
	IdleTimeout time.Duration
	// CDKeyFallbackProfile, when set, is the profile a failed CD key
	// \authp\ signs in as (upstream PersistCdKeyAuthFallbackProfile).
	CDKeyFallbackProfile int
}

// Defaults.
const (
	DefaultKeepAlive   = 600 * time.Second
	DefaultIdleTimeout = time.Hour
)

// maxWaiting bounds \updgame\ messages held for an unknown session key
// (upstream MAX_SESSKEY_WAIT), per key and in distinct keys.
const maxWaiting = 10

// Service is the gstats protocol of one runtime.
type Service struct {
	rt    *service.Runtime
	deps  Deps
	opts  Options
	peers map[*service.Session]*peer
}

type peer struct {
	challenge string
	sesskey   int32
	game      *catalog.Game
	// profile is the current profile (upstream m_profile); authed holds
	// every profile this connection proved.
	profile  Profile
	authed   map[int]bool
	lastLID  int
	games    map[int]int64
	waiting  map[int][]kv.Message
	lastPing time.Time
}

var _ service.Protocol = (*Service)(nil)

// New returns the service.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	if opts.KeepAlive <= 0 {
		opts.KeepAlive = DefaultKeepAlive
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = DefaultIdleTimeout
	}
	return &Service{rt: rt, deps: deps, opts: opts, peers: map[*service.Session]*peer{}}
}

// Name is the listener's name.
func (g *Service) Name() string { return "gstats" }

// IdleTimeout overrides the runtime's idle limit.
func (g *Service) IdleTimeout() time.Duration { return g.opts.IdleTimeout }

// Open sends the login challenge.
func (g *Service) Open(_ context.Context, s *service.Session) {
	p := &peer{
		challenge: challenge(), sesskey: sessionKey(), authed: map[int]bool{},
		games: map[int]int64{}, waiting: map[int][]kv.Message{}, lastPing: g.rt.Now(),
	}
	g.peers[s] = p
	g.send(s, `\lc\1\challenge\`+p.challenge+`\id\1`)
}

// Read reads and decodes one message.
func (g *Service) Read(_ *service.Session, r *bufio.Reader) (any, error) {
	b, err := gstats.ReadMessage(r, gstats.MaxMessage)
	if err != nil {
		return nil, err
	}
	m := gstats.Parse(b)
	if len(m.Pairs) == 0 {
		return nil, service.ErrSkip
	}
	return m, nil
}

// Close forgets the connection.
func (g *Service) Close(s *service.Session) { delete(g.peers, s) }

// Handle dispatches one message.
func (g *Service) Handle(ctx context.Context, s *service.Session, msg any) (service.Outcome, error) {
	p := g.peers[s]
	m, ok := msg.(kv.Message)
	if p == nil || !ok {
		return service.Close, nil
	}
	cmd := m.Command()
	s.Log.Debug("message received", "command", cmd)
	switch cmd {
	case "auth":
		return g.auth(s, p, m)
	case "authp":
		return g.authp(ctx, s, p, m)
	case "ka":
	case "newgame":
		return g.newgame(ctx, s, p, m)
	case "updgame":
		return g.updgame(ctx, s, p, m)
	case "getpid":
		return g.getpid(ctx, s, p, m)
	case "getpd":
		return g.getpd(ctx, s, p, m)
	case "setpd":
		// Upstream ignores setpd until a profile is known (m_user.id).
		if p.profile.UserID != 0 {
			return g.setpd(ctx, s, p, m)
		}
	}
	return service.Keep, nil
}

// Run sends \ka\ to each connection every KeepAlive.
func (g *Service) Run(ctx context.Context) error {
	tick := time.NewTicker(min(g.opts.KeepAlive/4, 30*time.Second))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			g.rt.Mu.Lock()
			now := g.rt.Now()
			for s, p := range g.peers {
				if now.Sub(p.lastPing) > g.opts.KeepAlive {
					p.lastPing = now
					g.send(s, `\ka\`)
				}
			}
			g.rt.Mu.Unlock()
		}
	}
}

// Report counts each connection whose game authenticated, by its proved
// profile when it has one.
func (g *Service) Report(r *stats.Report) {
	for s, p := range g.peers {
		if p.game == nil {
			continue
		}
		key := "gstats:" + s.ID
		if p.profile.ID != 0 && p.authed[p.profile.ID] {
			key = "pid:" + strconv.Itoa(p.profile.ID)
		}
		r.Online(p.game.Name, key)
	}
}

func (g *Service) send(s *service.Session, msg string) { s.Send(gstats.Encode([]byte(msg))) }

// fail sends a fatal error and closes the connection.
func (g *Service) fail(s *service.Session, code errorCode, reason string) (service.Outcome, error) {
	e := errorTable[code]
	g.send(s, `\error\\err\`+strconv.Itoa(int(code))+`\errmsg\`+e+`\fatal\1`)
	s.Log.Info("fatal error sent", "code", int(code), "reason", reason)
	return service.Close, nil
}

func (g *Service) gameID(p *peer) int {
	if p.game == nil {
		return 0
	}
	return p.game.ID
}

const alphanum = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func challenge() string {
	b := make([]byte, gstats.ChallengeLen)
	rand.Read(b)
	for i := range b {
		b[i] = alphanum[int(b[i])%len(alphanum)]
	}
	return string(b)
}

// sessionKey stays below 0x10000000 so gs_sesskey has eight hex digits
// whether a client pads to four or eight (docs/services/gstats.md).
func sessionKey() int32 {
	var b [4]byte
	rand.Read(b[:])
	return int32(binary.BigEndian.Uint32(b[:])%0x0FFFFFFF) + 1
}

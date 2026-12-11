// Package gp is GameSpy Presence (TCP 29900): login with the GP proof,
// account and profile commands, buddy and block lists, buddy messages
// (offline ones kept until the next login) and buddy status, with a direct
// in-process hub instead of upstream's AMQP between GP instances.
// docs/services/gp.md.
package gp

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"strconv"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Accounts is what GP needs from the account service (*accounts.Service).
type Accounts interface {
	ProofNickEmail(ctx context.Context, l accounts.NickEmail, c accounts.Challenge, app string) (accounts.GPLogin, error)
	ProofUniquenick(ctx context.Context, uniquenick string, namespaceID int, c accounts.Challenge, app string) (accounts.GPLogin, error)
	ProofPreAuth(ctx context.Context, token string, c accounts.Challenge, app string) (accounts.GPLogin, error)
	ProofLoginTicket(ctx context.Context, ticket string, c accounts.Challenge, app string) (accounts.GPLogin, error)
	NewSession(userID, profileID int64, app string, ttl time.Duration) accounts.Session
	DeleteSession(key string) bool
	Register(ctx context.Context, r accounts.Registration) (storage.User, storage.Profile, error)
	User(ctx context.Context, id int64) (storage.User, error)
	Profile(ctx context.Context, id int64) (storage.Profile, error)
	ProfileWithUser(ctx context.Context, id int64) (storage.User, storage.Profile, error)
	ProfilesOfUser(ctx context.Context, userID int64, namespaceID int) ([]storage.Profile, error)
	NewProfile(ctx context.Context, userID int64, nick, uniquenick string, namespaceID int) (storage.Profile, error)
	UpdateProfile(ctx context.Context, p storage.Profile) error
	UpdateUser(ctx context.Context, u storage.User, password string) error
	DeleteProfile(ctx context.Context, profileID int64) error
	BuddyRequestCutoff() time.Time
}

// Lists is the buddy, block, request and offline-message storage
// (storage.Accounts).
type Lists interface {
	AddBuddy(ctx context.Context, from, to int64) error
	RemoveBuddy(ctx context.Context, from, to int64) (bool, error)
	Buddies(ctx context.Context, from int64) ([]int64, error)
	AddBlock(ctx context.Context, from, to int64) error
	RemoveBlock(ctx context.Context, from, to int64) (bool, error)
	Blocks(ctx context.Context, from int64) ([]int64, error)
	BlockedBy(ctx context.Context, to int64) ([]int64, error)
	AddBuddyRequest(ctx context.Context, r storage.BuddyRequest) error
	TakeBuddyRequest(ctx context.Context, from, to int64, since time.Time) (bool, error)
	BuddyRequests(ctx context.Context, to int64, since time.Time) ([]storage.BuddyRequest, error)
	AddOfflineMessage(ctx context.Context, m storage.OfflineMessage, limit int) (bool, error)
	TakeOfflineMessages(ctx context.Context, to int64) ([]storage.OfflineMessage, error)
}

// CDKeys registers CD keys to profiles (the cdkey service). It returns
// ErrCDKeyInvalid, ErrCDKeyAlreadySet or ErrCDKeyTaken for the GP errors.
type CDKeys interface {
	AssociateCDKey(ctx context.Context, gameID int, profileID int64, cdkey string) error
}

// CD key registration errors CDKeys returns.
var (
	ErrCDKeyInvalid    = errors.New("gp: cd key invalid")
	ErrCDKeyAlreadySet = errors.New("gp: profile already has a cd key")
	ErrCDKeyTaken      = errors.New("gp: cd key registered to another profile")
)

// Deps are GP's collaborators; CDKeys may be nil.
type Deps struct {
	Accounts Accounts
	Lists    Lists
	CDKeys   CDKeys
}

// Options are GP's settings.
type Options struct {
	// KeepAlive is how often the server sends \ka\; default 60 s.
	KeepAlive time.Duration
	// IdleTimeout closes a silent connection; default 6 h (upstream has
	// none; failed keep-alive writes catch dead peers).
	IdleTimeout time.Duration
	// OfflineMessages caps pending offline messages per profile; default
	// 50, negative disables offline delivery (upstream's refusal).
	OfflineMessages int
	// App names GP's auth sessions; default "gp".
	App string
}

// Service is the GP service of the presence runtime.
type Service struct {
	rt    *service.Runtime
	deps  Deps
	opts  Options
	peers map[*service.Session]*peer
}

// peer is one GP connection's state, guarded by Runtime.Mu.
type peer struct {
	s         *service.Session
	challenge string
	loggedIn  bool
	user      storage.User
	profile   storage.Profile
	namespace int
	gamename  string
	key       string
	renewAt   time.Time
	status    gp.Status
	buddies   map[int64]gp.Status
	blocks    map[int64]bool
	blockedBy map[int64]bool
	lastPing  time.Time
}

// New builds the GP service.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	if opts.KeepAlive <= 0 {
		opts.KeepAlive = 60 * time.Second
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = 6 * time.Hour
	}
	if opts.OfflineMessages == 0 {
		opts.OfflineMessages = 50
	}
	if opts.App == "" {
		opts.App = "gp"
	}
	return &Service{rt: rt, deps: deps, opts: opts, peers: map[*service.Session]*peer{}}
}

var _ service.Protocol = (*Service)(nil)

// Name is the listener name.
func (g *Service) Name() string { return "gp" }

// IdleTimeout overrides Runtime.Timeout.
func (g *Service) IdleTimeout() time.Duration { return g.opts.IdleTimeout }

const challengeChars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func randomChallenge() string {
	b := make([]byte, 10)
	rand.Read(b)
	for i := range b {
		b[i] = challengeChars[int(b[i])%len(challengeChars)]
	}
	return string(b)
}

// Open sends the login challenge: \lc\1\challenge\C\id\1.
func (g *Service) Open(_ context.Context, s *service.Session) {
	p := &peer{s: s, challenge: randomChallenge(), lastPing: g.rt.Now(), status: gp.OfflineStatus}
	g.peers[s] = p
	s.Send(gp.Frame(`\lc\1\challenge\` + p.challenge + `\id\1`))
}

// Read reads one \final\-terminated message.
func (g *Service) Read(_ *service.Session, r *bufio.Reader) (any, error) { return gp.ReadMessage(r) }

// Close takes the profile offline.
func (g *Service) Close(s *service.Session) {
	if p := g.peers[s]; p != nil {
		g.leave(p, "disconnected")
		delete(g.peers, s)
	}
}

type handler func(g *Service, ctx context.Context, p *peer, m kv.Message) (service.Outcome, error)

type command struct {
	login bool
	fn    handler
}

// commands is upstream's GPPeer::RegisterCommands, plus statusinfo and
// inviteto accepted and ignored.
var commands = map[string]command{
	"newuser":       {false, (*Service).newUser},
	"login":         {false, (*Service).login},
	"ka":            {false, nil},
	"logout":        {false, (*Service).logout},
	"status":        {true, (*Service).setStatus},
	"statusinfo":    {true, nil},
	"inviteto":      {true, nil},
	"addbuddy":      {true, (*Service).addBuddy},
	"delbuddy":      {true, (*Service).delBuddy},
	"removeblock":   {true, (*Service).removeBlock},
	"delblock":      {true, (*Service).removeBlock},
	"addblock":      {true, (*Service).addBlock},
	"revoke":        {true, (*Service).revoke},
	"authadd":       {true, (*Service).authAdd},
	"getprofile":    {true, (*Service).getProfile},
	"bm":            {true, (*Service).buddyMessage},
	"pinvite":       {true, (*Service).profileInvite},
	"newprofile":    {true, (*Service).newProfile},
	"delprofile":    {true, (*Service).delProfile},
	"registernick":  {true, (*Service).registerNick},
	"registercdkey": {true, (*Service).registerCDKey},
	"updatepro":     {true, (*Service).updatePro},
	"updateui":      {true, (*Service).updateUI},
}

// Handle dispatches by the first key; unknown commands, and commands that
// need a login before one, are ignored as upstream.
func (g *Service) Handle(ctx context.Context, s *service.Session, msg any) (service.Outcome, error) {
	m := msg.(kv.Message)
	p := g.peers[s]
	cmd := m.Command()
	c, ok := commands[cmd]
	s.Log.Debug("gp message", "command", cmd)
	if !ok || (c.login && !p.loggedIn) || c.fn == nil {
		return service.Keep, nil
	}
	return c.fn(g, ctx, p, m)
}

// fail sends an error; fatal codes close the connection.
func (g *Service) fail(p *peer, code gp.ErrorCode, extra string) (service.Outcome, error) {
	p.s.Send(gp.Frame(gp.ErrorMessage(code, extra)))
	if code.Fatal() {
		return service.Close, nil
	}
	return service.Keep, nil
}

func (g *Service) send(p *peer, msg string) { p.s.Send(gp.Frame(msg)) }

// online lists the logged-in connections of a profile.
func (g *Service) online(pid int64) []*peer {
	var out []*peer
	for _, q := range g.peers {
		if q.loggedIn && q.profile.ID == pid {
			out = append(out, q)
		}
	}
	return out
}

// currentStatus is a profile's status across its connections.
func (g *Service) currentStatus(pid int64) gp.Status {
	for _, q := range g.online(pid) {
		if q.status.Status != gp.StatusOffline {
			return q.status
		}
	}
	return gp.OfflineStatus
}

// inform sends p a status for pid when pid is on p's buddy or block list;
// blocked profiles always look offline (upstream inform_status_update).
func (g *Service) inform(p *peer, pid int64, st gp.Status, update bool) {
	_, buddy := p.buddies[pid]
	if !buddy && !p.blocks[pid] {
		return
	}
	if update && buddy {
		p.buddies[pid] = st
	}
	if p.blocks[pid] || p.blockedBy[pid] || st.Status == gp.StatusOffline {
		st = gp.OfflineStatus
	}
	g.send(p, gp.BuddyMessage(gp.BMStatus, pid, 0, gp.StatusText(st)))
}

// broadcast tells every connection watching pid about its status.
func (g *Service) broadcast(pid int64, st gp.Status) {
	for _, q := range g.peers {
		if q.loggedIn {
			g.inform(q, pid, st, true)
		}
	}
}

// deliver sends a buddy message to every connection of to; it reports
// whether to was online.
func (g *Service) deliver(to int64, msg string) bool {
	targets := g.online(to)
	for _, q := range targets {
		g.send(q, msg)
	}
	return len(targets) > 0
}

// leave logs a connection out of its profile.
func (g *Service) leave(p *peer, reason string) {
	if !p.loggedIn {
		return
	}
	pid := p.profile.ID
	p.loggedIn = false
	g.deps.Accounts.DeleteSession(p.key)
	p.s.Log.Info("gp logout", "profile_id", pid, "reason", reason)
	g.broadcast(pid, g.currentStatus(pid))
}

// Run sends keep-alives and renews login tickets until ctx ends.
func (g *Service) Run(ctx context.Context) error {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
		g.rt.Mu.Lock()
		g.tick(g.rt.Now())
		g.rt.Mu.Unlock()
	}
}

// renewEarly renews a session 5 minutes before it expires (SESSION_RENEW_OFFSET).
const renewEarly = 5 * time.Minute

func (g *Service) tick(now time.Time) {
	for _, p := range g.peers {
		if now.Sub(p.lastPing) >= g.opts.KeepAlive {
			p.lastPing = now
			g.send(p, `\ka\`)
		}
		if p.loggedIn && !p.renewAt.IsZero() && now.After(p.renewAt) {
			sess := g.deps.Accounts.NewSession(p.user.ID, p.profile.ID, g.opts.App, 0)
			g.deps.Accounts.DeleteSession(p.key)
			p.key, p.renewAt = sess.Key, sess.ExpiresAt.Add(-renewEarly)
			g.send(p, `\lt\`+sess.Key)
		}
	}
}

// Report counts logged-in profiles per game that named itself at login.
func (g *Service) Report(r *stats.Report) {
	for _, p := range g.peers {
		if !p.loggedIn || p.gamename == "" {
			continue
		}
		if game, ok := g.rt.Catalog.ByName(p.gamename); ok {
			r.Online(game.Name, "pid:"+strconv.FormatInt(p.profile.ID, 10))
		}
	}
}

// Online reports whether a profile has a logged-in GP connection.
func (g *Service) Online(profileID int64) bool { return len(g.online(profileID)) > 0 }

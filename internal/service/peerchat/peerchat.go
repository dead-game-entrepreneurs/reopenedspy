// Package peerchat is GameSpy's IRC server (TCP 6667) for lobbies, rooms and
// in-game chat. docs/services/peerchat.md describes it.
package peerchat

import (
	"bufio"
	"context"
	"errors"
	"net/netip"
	"sort"
	"strconv"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/peerchat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Port is peerchat's well-known TCP port.
const Port = 6667

// prefix is the server name in numerics and server messages; upstream's
// Server::getServerName always returns "s".
const prefix = "s"

// Store is the storage peerchat uses (storage.Peerchat).
type Store interface {
	CreatePeerchatUsermode(ctx context.Context, m storage.PeerchatUsermode) (storage.PeerchatUsermode, error)
	PeerchatUsermodes(ctx context.Context, now time.Time) ([]storage.PeerchatUsermode, error)
	DeletePeerchatUsermode(ctx context.Context, id int64) (storage.PeerchatUsermode, error)
	SetPeerchatChanprops(ctx context.Context, p storage.PeerchatChanprops) (storage.PeerchatChanprops, error)
	PeerchatChanprops(ctx context.Context) ([]storage.PeerchatChanprops, error)
	DeletePeerchatChanprops(ctx context.Context, mask string) error
	PeerchatOperFlags(ctx context.Context, profileID int) (int, error)
}

// Profile is an authenticated GameSpy profile.
type Profile struct {
	UserID, ProfileID, NamespaceID int
	Nick, Uniquenick               string
}

// Accounts checks LOGIN, LOGINPREAUTH and OPER and serves REGISTERNICK; any
// error fails. Passwords may be plain or their MD5 hex.
type Accounts interface {
	// LoginUniquenick checks the profile with uniquenick in namespaceID
	// (partnerCode -1 means any partner).
	LoginUniquenick(ctx context.Context, uniquenick string, namespaceID, partnerCode int, password string) (Profile, error)
	// LoginEmail checks the profile nick of the account email.
	LoginEmail(ctx context.Context, email, nick string, namespaceID int, password string) (Profile, error)
	// LoginPreAuth checks a GP pre-authentication token and its challenge.
	LoginPreAuth(ctx context.Context, token, challenge string) (Profile, error)
	// RegisterUniquenick gives a profile a uniquenick in namespaceID.
	RegisterUniquenick(ctx context.Context, profileID, namespaceID int, uniquenick string) error
}

// Deps are peerchat's collaborators.
type Deps struct {
	// Store defaults to the runtime's store.
	Store Store
	// Accounts may be nil: logins then fail and REGISTERNICK reports 711.
	Accounts Accounts
	// KeyOverlay may be nil; it replaces channel keys clients publish.
	KeyOverlay KeyOverlay
}

// KeyOverlay supplies current values for a member's channel keys, for games
// whose clients publish stale ones (docs/services/peerchat.md#key-overlay).
// It runs with the runtime lock held, so it must not wait on storage.
type KeyOverlay interface {
	ChannelKeys(gameID, profileID int) map[string]string
}

// Options are peerchat settings; zero values take upstream's defaults.
type Options struct {
	// ServerName appears in the 001 and 002 welcome lines ("Matrix").
	ServerName string
	// Tick is the housekeeping period (250ms); flood weight decays by 25
	// per tick.
	Tick time.Duration
	// PingInterval is how often the server pings (120s).
	PingInterval time.Duration
	// PingTimeout disconnects a silent client (300s).
	PingTimeout time.Duration
	// RegistrationTimeout disconnects a client that never sent NICK and
	// USER (60s).
	RegistrationTimeout time.Duration
	// TemporaryUsermodeLifetime bounds MODE +b bans, staging room records
	// and non-global SETUSERMODE records (300s).
	TemporaryUsermodeLifetime time.Duration
	// ChannelExpiry removes an empty stay-open (+z) channel (1h).
	ChannelExpiry time.Duration
	// RefreshInterval reloads usermodes and chanprops from storage (60s).
	RefreshInterval time.Duration
}

func (o *Options) defaults() {
	set := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	if o.ServerName == "" {
		o.ServerName = "Matrix"
	}
	set(&o.Tick, 250*time.Millisecond)
	set(&o.PingInterval, 120*time.Second)
	set(&o.PingTimeout, 300*time.Second)
	set(&o.RegistrationTimeout, 60*time.Second)
	set(&o.TemporaryUsermodeLifetime, 300*time.Second)
	set(&o.ChannelExpiry, time.Hour)
	set(&o.RefreshInterval, time.Minute)
}

// Limits from upstream server/Peer.h.
const (
	maxFloodWeight     = 10000
	floodDecayPerTick  = 25
	floodWarningWeight = 5500
	maxUserChannels    = 32
	maxPartialLine     = 1024
	maxLine            = 64 * 1024
)

// Service is the peerchat server of one runtime ("chat").
type Service struct {
	rt   *service.Runtime
	deps Deps
	opts Options
	key  *service.Key[user]

	users    map[int]*user
	nicks    map[string]*user
	channels map[string]*channel
	nextUser int
	nextChan int

	usermodes []usermode // persistent, from storage
	temporary []usermode // negative IDs
	nextTemp  int64
	chanprops []storage.PeerchatChanprops
}

// New creates the service; serve it as a service.Protocol and run Run.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	opts.defaults()
	if deps.Store == nil {
		deps.Store = rt.Store
	}
	return &Service{
		rt: rt, deps: deps, opts: opts, key: service.NewKey[user]("peerchat"),
		users: map[int]*user{}, nicks: map[string]*user{}, channels: map[string]*channel{},
	}
}

// Name implements service.Protocol.
func (so *Service) Name() string { return "peerchat" }

// IdleTimeout backs up the ping timeout, which sends its own ERROR line.
func (so *Service) IdleTimeout() time.Duration { return so.opts.PingTimeout + time.Minute }

// local is the connection goroutine's state: the inbound cipher.
type local struct{ in *peerchat.Cipher }

type inbound struct {
	text  string
	flood bool
}

// Open implements service.Protocol.
func (so *Service) Open(_ context.Context, s *service.Session) {
	s.LocalState = &local{}
	so.nextUser++
	now := so.rt.Now()
	u := service.State(s, so.key)
	*u = user{
		s: s, id: so.nextUser, host: hostOf(s.Peer), gameID: -1, keys: newKeyStore(),
		channels: map[*channel]bool{}, connected: now, lastRecv: now, lastPing: now,
	}
	so.users[u.id] = u
}

func hostOf(a netip.Addr) string {
	if !a.IsValid() {
		return "0.0.0.0"
	}
	return a.Unmap().String()
}

// Read implements service.Protocol: one line, decrypted once CRYPT ran.
func (so *Service) Read(s *service.Session, r *bufio.Reader) (any, error) {
	l, _ := s.LocalState.(*local)
	var buf []byte
	var one [1]byte
	for {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if l != nil && l.in != nil {
			one[0] = b
			l.in.Crypt(one[:])
			b = one[0]
		}
		if b == '\n' {
			return inbound{text: string(buf)}, nil
		}
		buf = append(buf, b)
		if (len(buf) > maxPartialLine && r.Buffered() == 0) || len(buf) > maxLine {
			return inbound{flood: true}, nil
		}
	}
}

// Handle implements service.Protocol.
func (so *Service) Handle(ctx context.Context, s *service.Session, msg any) (service.Outcome, error) {
	u := service.State(s, so.key)
	in, ok := msg.(inbound)
	if !ok || u.closing {
		return service.Keep, nil
	}
	u.lastRecv = so.rt.Now()
	if in.flood {
		so.drop(u, "Excess flood")
		return service.Keep, nil
	}
	so.command(ctx, u, peerchat.Clean(in.text))
	return service.Keep, nil
}

// Close implements service.Protocol.
func (so *Service) Close(s *service.Session) {
	u := service.State(s, so.key)
	reason := "Client Exited"
	if u.closing {
		reason = u.reason
	}
	so.cleanup(u, reason)
}

// drop is upstream Peer::Delete: an ERROR line, the QUIT broadcast and the
// end of the connection.
func (so *Service) drop(u *user, reason string) {
	so.disconnect(u, reason, reason)
}

// disconnect is drop with the reason to log; a user's own QUIT text and an
// operator's KILL text are message text and are not logged.
func (so *Service) disconnect(u *user, reason, logged string) {
	if u.closing {
		return
	}
	so.send(u, "ERROR: Closing Link: "+prefix+" ("+reason+")\r\n")
	u.closing = true
	u.reason = reason
	so.cleanup(u, reason)
	u.s.Close()
	u.s.Log.Info("peerchat disconnect", "reason", logged)
}

func (so *Service) cleanup(u *user, reason string) {
	if u.done {
		return
	}
	u.done = true
	u.closing = true
	so.toVisible(u, "QUIT", reason, false, u.origin())
	for _, c := range u.sortedChannels() {
		so.removeMember(c, u)
	}
	if u.nick != "" && so.nicks[peerchat.ToLower(u.nick)] == u {
		delete(so.nicks, peerchat.ToLower(u.nick))
	}
	delete(so.users, u.id)
}

// Run does housekeeping until ctx ends: pings, flood decay, timeouts,
// expiry and reloading usermodes and chanprops from storage.
func (so *Service) Run(ctx context.Context) error {
	so.refresh(ctx)
	tick := time.NewTicker(so.opts.Tick)
	defer tick.Stop()
	lastRefresh := time.Now()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		if time.Since(lastRefresh) >= so.opts.RefreshInterval {
			lastRefresh = time.Now()
			so.refresh(ctx)
		}
		so.rt.Mu.Lock()
		so.housekeeping()
		so.rt.Mu.Unlock()
	}
}

// refresh reloads persistent usermodes and chanprops.
func (so *Service) refresh(ctx context.Context) {
	modes, err := so.deps.Store.PeerchatUsermodes(ctx, so.rt.Now())
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			so.rt.Log.Warn("peerchat usermodes not loaded", "err", err)
		}
		return
	}
	props, err := so.deps.Store.PeerchatChanprops(ctx)
	if err != nil {
		so.rt.Log.Warn("peerchat chanprops not loaded", "err", err)
		return
	}
	so.rt.Mu.Lock()
	defer so.rt.Mu.Unlock()
	so.usermodes = so.usermodes[:0]
	for _, m := range modes {
		so.usermodes = append(so.usermodes, fromStored(m))
	}
	so.chanprops = props
}

func (so *Service) housekeeping() {
	now := so.rt.Now()
	ids := make([]int, 0, len(so.users))
	for id := range so.users {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		u := so.users[id]
		if u == nil || u.closing {
			continue
		}
		if now.Sub(u.lastPing) > so.opts.PingInterval {
			u.lastPing = now
			so.send(u, "PING  :"+randomString(8)+"\r\n")
		}
		if u.oper&operFloodExempt == 0 && u.flood >= maxFloodWeight {
			so.drop(u, "Excess flood")
			continue
		}
		u.flood = max(u.flood-floodDecayPerTick, 0)
		switch {
		case !u.registered && now.Sub(u.connected) > so.opts.RegistrationTimeout:
			so.drop(u, "Registration Timeout")
		case now.Sub(u.lastRecv) > so.opts.PingTimeout:
			so.drop(u, "Ping Timeout")
		}
	}
	so.expireTemporary(now)
	for _, c := range so.sortedChannels() {
		if len(c.members) == 0 && !c.emptySince.IsZero() && now.Sub(c.emptySince) > so.opts.ChannelExpiry {
			so.deleteChannel(c)
		}
	}
}

func (so *Service) sortedChannels() []*channel {
	out := make([]*channel, 0, len(so.channels))
	for _, c := range so.channels {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

func itoa(n int) string { return strconv.Itoa(n) }

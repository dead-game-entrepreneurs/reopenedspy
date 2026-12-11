// Package fesl is EA's FESL login service for one title (Battlefield 2142 and
// other EA games that paired FESL with GameSpy): accounts and personas,
// entitlements, object inventory and GameSpy pre-authentication tickets. The
// listener is wrapped in SSL by the caller. docs/services/fesl.md describes it.
package fesl

import (
	"bufio"
	"context"
	"fmt"
	"time"

	wire "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/fesl"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
)

// DefaultPingInterval is upstream's FESL_PING_TIME; clients idle for twice
// as long are disconnected.
const DefaultPingInterval = 120 * time.Second

// Options are one title's FESL settings (upstream OPENSPY_FESL_* variables).
type Options struct {
	// Name is the listener name in logs, default "fesl".
	Name string
	// GameID is the catalog game whose entitlements apply (BF2142: 1324).
	GameID int
	// Sent in the Hello reply.
	DomainPartition, SubDomain string
	MessagingHost              string
	MessagingPort              int
	TheaterHost                string
	TheaterPort                int
	// TermsOfService is GetTos's text.
	TermsOfService string
	// Features and Inventory are granted to every account, before stored ones.
	Features  []Feature
	Inventory []Item
	// Crypter seals saved logins (encryptedInfo); nil refuses them.
	Crypter *wire.StringCrypter
	// PingInterval defaults to DefaultPingInterval.
	PingInterval time.Duration
	// InventoryZone is %Z in inventory dates, default "UTC" (upstream used
	// localtime on UTC hosts); other dates use gmtime's "GMT".
	InventoryZone string
}

// Service is one title's FESL service; it implements service.Protocol.
type Service struct {
	rt       *service.Runtime
	deps     Deps
	opts     Options
	gamename string
	peers    map[*service.Session]*peer
	start    time.Time
}

type peer struct {
	s          *service.Session
	seq        uint32
	loggedIn   bool
	sessionKey string
	user       User
	account    Profile
	persona    Profile
	encrypted  string
	profiles   []Profile
	// Upstream answers GetSubAccounts and NuGetPersonas once personas are fetched.
	gotProfiles, pendingSub, pendingPersonas bool
	lookupTID                                int
	lastPing                                 time.Time
}

// New creates the service.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	if opts.Name == "" {
		opts.Name = "fesl"
	}
	if opts.PingInterval <= 0 {
		opts.PingInterval = DefaultPingInterval
	}
	if opts.InventoryZone == "" {
		opts.InventoryZone = "UTC"
	}
	f := &Service{rt: rt, deps: deps, opts: opts, peers: map[*service.Session]*peer{}, start: rt.Now()}
	if g, ok := rt.Catalog.ByID(opts.GameID); ok {
		f.gamename = g.Name
	}
	return f
}

func (f *Service) Name() string { return f.opts.Name }

// IdleTimeout is upstream's activity timeout, twice the ping interval.
func (f *Service) IdleTimeout() time.Duration { return 2 * f.opts.PingInterval }

func (f *Service) Open(_ context.Context, s *service.Session) {
	f.peers[s] = &peer{s: s, seq: 1, lookupTID: -1, lastPing: f.rt.Now()}
}

func (f *Service) Read(_ *service.Session, r *bufio.Reader) (any, error) {
	return wire.Read(r)
}

func (f *Service) Close(s *service.Session) {
	if p := f.peers[s]; p != nil && p.loggedIn {
		s.Log.Info("fesl user left", "user_id", p.user.ID)
	}
	delete(f.peers, s)
}

func (f *Service) Handle(ctx context.Context, s *service.Session, msg any) (service.Outcome, error) {
	pkt := msg.(wire.Packet)
	p := f.peers[s]
	if p == nil {
		return service.Close, nil
	}
	fields := wire.Parse(pkt.Body)
	txn := fields.Value("TXN")
	h, ok := handlers[command{pkt.Type, txn}]
	if !ok {
		s.Log.Info("fesl unknown command", "type", wire.TypeName(pkt.Type), "txn", txn)
		return service.Keep, nil
	}
	s.Log.Debug("fesl command", "type", wire.TypeName(pkt.Type), "txn", txn)
	return h(f, ctx, p, fields), nil
}

// send frames a reply with the next sequence number, or force when >= 0.
func (f *Service) send(p *peer, typ uint32, body string, force int) {
	id := uint32(force)
	if force < 0 {
		id = p.seq
		p.seq++
	}
	p.s.Send(wire.Encode(typ, wire.ReplyFlag|id, body))
}

// Run sends keep-alive pings until ctx ends.
func (f *Service) Run(ctx context.Context) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			f.rt.Mu.Lock()
			f.ping()
			f.rt.Mu.Unlock()
		}
	}
}

// Ping sends due keep-alives now; the caller holds Runtime.Mu (tests).
func (f *Service) Ping() { f.ping() }

func (f *Service) ping() {
	now := f.rt.Now()
	for _, p := range f.peers {
		if now.Sub(p.lastPing) > f.opts.PingInterval {
			p.lastPing = now
			var b wire.Builder
			b.Add("TXN", "Ping").Add("TID", int(now.Sub(f.start)/time.Second))
			f.send(p, wire.TypeFsys, b.String(), 1)
		}
	}
}

// Report counts sessions with a persona logged in, under the title's gamename.
func (f *Service) Report(r *stats.Report) {
	if f.gamename == "" {
		return
	}
	for _, p := range f.peers {
		if p.loggedIn && p.persona.ID != 0 {
			r.Online(f.gamename, fmt.Sprintf("pid:%d", p.persona.ID))
		}
	}
}

// Countries is upstream's country table, sorted by name.
func Countries() []Country { return countries }

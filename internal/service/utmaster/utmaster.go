// Package utmaster is the Unreal Tournament 2003/2004 master server: game
// servers register over TCP with heartbeats, game clients fetch the server
// list, MOTD and community news. docs/services/utmaster.md describes it.
package utmaster

import (
	"bufio"
	"context"
	"net/netip"
	"sort"
	"strconv"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/unreal"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
)

// DefaultPort is the master server's TCP port.
const DefaultPort = 28902

// Listing is a registered server as the QR registry stored it upstream: the
// server key, address (game port) and custom keys.
type Listing struct {
	// Key is upstream's QR server key, "<gamename>:<id>:".
	Key      string
	ID       int
	Gamename string
	GameID   int
	Addr     netip.AddrPort
	// Keys are the custkeys hash: hostname, mapname, gametype, numplayers,
	// the server's rules and the filter keys. Callers must not modify it.
	Keys     map[string]string
	Mutators []string
}

// Publisher mirrors registered servers elsewhere (the GameSpy QR registry
// upstream). It is called with utmaster's Runtime.Mu held and must not call
// back into this service.
type Publisher interface {
	ServerUpdated(l Listing, created bool)
	ServerRemoved(l Listing)
}

// Deps are the service's optional collaborators.
type Deps struct {
	// Publisher is optional; nil keeps the list private to utmaster.
	Publisher Publisher
}

type mapping struct {
	Client
	gamename string
}

// Service is the master server's state; it is guarded by its Runtime.Mu.
type Service struct {
	rt      *service.Runtime
	deps    Deps
	opts    Options
	clients map[string]*mapping
	servers map[netip.AddrPort]*record
	nextID  int
}

// New creates the service. Mappings whose game is missing from the catalog
// are dropped with a warning.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	opts = opts.withDefaults()
	s := &Service{rt: rt, deps: deps, opts: opts, clients: map[string]*mapping{},
		servers: map[netip.AddrPort]*record{}}
	for _, c := range opts.Clients {
		g, ok := rt.Catalog.ByID(c.GameID)
		if !ok {
			rt.Log.Warn("utmaster client mapping has an unknown game", "client", c.Name, "game_id", c.GameID)
			continue
		}
		if opts.MOTD != "" {
			c.MOTD = opts.MOTD
		}
		if opts.CommunityMOTD != "" {
			c.CommunityMOTD = opts.CommunityMOTD
		}
		s.clients[c.Name] = &mapping{Client: c, gamename: g.Name}
	}
	return s
}

// Protocol returns the TCP protocol for the master port.
func (s *Service) Protocol() service.Protocol { return protocol{s} }

type protocol struct{ s *Service }

func (p protocol) Name() string               { return "utmaster" }
func (p protocol) IdleTimeout() time.Duration { return p.s.opts.IdleTimeout }
func (p protocol) Open(_ context.Context, ss *service.Session) {
	ss.Send(new(unreal.Writer).String(p.s.opts.Challenge).Frame())
}

func (p protocol) Read(_ *service.Session, r *bufio.Reader) (any, error) {
	body, err := unreal.ReadFrame(r, unreal.MaxFrame)
	if err != nil {
		return nil, err
	}
	if len(body) == 0 {
		return nil, service.ErrSkip
	}
	return body, nil
}

func (p protocol) Handle(ctx context.Context, ss *service.Session, msg any) (service.Outcome, error) {
	return p.s.handle(ss, msg.([]byte))
}

func (p protocol) Close(ss *service.Session) { p.s.closed(ss) }

// Run drops servers whose last heartbeat is older than Options.Expiry.
func (s *Service) Run(ctx context.Context) error {
	t := time.NewTicker(s.opts.SweepInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			s.rt.Mu.Lock()
			s.expire(s.rt.Now())
			s.rt.Mu.Unlock()
		}
	}
}

// Report lists every registered server as a lobby: counts and settings only.
func (s *Service) Report(r *stats.Report) {
	for _, rec := range s.sorted() {
		version, _ := strconv.Atoi(rec.keys["ServerVersion"])
		r.Lobby(rec.gamename, stats.Lobby{
			ID:         "ut" + strconv.Itoa(rec.id),
			State:      lobbyState(rec.numPlayers),
			Players:    rec.numPlayers,
			MaxPlayers: stats.Int(rec.maxPlayers),
			GameType:   stats.Text(unreal.Latin1(rec.gameGroup)),
			Map:        stats.Text(unreal.Latin1(rec.level)),
			Attributes: map[string]any{
				"bot_level":      unreal.Latin1(rec.botLevel),
				"password":       rec.keys["GamePassword"] == "True",
				"game_stats":     rec.keys["GameStats"] == "True",
				"dedicated":      rec.keys["ServerMode"] != "non-dedicated",
				"server_version": version,
				"mutators":       len(rec.mutators),
			},
		})
	}
}

func lobbyState(players int) string {
	if players > 0 {
		return stats.Playing
	}
	return stats.Waiting
}

func (s *Service) sorted() []*record {
	out := make([]*record, 0, len(s.servers))
	for _, rec := range s.servers {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

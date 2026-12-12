// Package sb is the server-browsing service: SB version 1 on TCP 28900
// (text, gsmsalg validation, enctype 0, 1 and 2) and version 2 on TCP 28910
// (binary, enctypex), listing the servers and groups QR registered and
// pushing changes to listening clients. docs/services/sb.md.
package sb

import (
	"net/netip"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
)

// Messenger forwards a server browser's message to a game server (QR's
// SendClientMessage), called with the master Runtime.Mu held.
type Messenger interface {
	SendClientMessage(from, to netip.AddrPort, data []byte) bool
}

// WaitingCounter reports how many players wait in a lobby group (the
// group's numwaiting key, which upstream never filled).
type WaitingCounter interface {
	Waiting(gameID, groupID int) (int, bool)
}

// Deps are the service's optional collaborators.
type Deps struct {
	// Messages forwards send-message requests; nil drops them.
	Messages Messenger
	// Waiting, when set, fills numwaiting in group lists.
	Waiting WaitingCounter
}

// Options are the service's settings.
type Options struct {
	// Keepalive is how often an idle version 2 client is pinged (15 s,
	// SB_PING_TIME).
	Keepalive time.Duration
	// IdleTimeout closes a connection that sent nothing for this long
	// (30 s).
	IdleTimeout time.Duration
	// PushKeys sends the source game's catalog keys after the first list;
	// upstream never did (its key table was empty).
	PushKeys bool
	// PreferNatNeg lists servers reporting natneg=1 for NAT negotiation even
	// when the prober reached them (docs/services/sb.md#reachability).
	PreferNatNeg bool
}

// Service is the server-browsing service, sharing the master runtime and
// its registry with QR.
type Service struct {
	rt   *service.Runtime
	reg  *registry.Registry
	deps Deps
	opts Options
	v2   map[*service.Session]*v2State
}

// New creates the service and subscribes it to registry events.
func New(rt *service.Runtime, reg *registry.Registry, deps Deps, opts Options) *Service {
	if opts.Keepalive <= 0 {
		opts.Keepalive = 15 * time.Second
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = 30 * time.Second
	}
	s := &Service{rt: rt, reg: reg, deps: deps, opts: opts, v2: map[*service.Session]*v2State{}}
	reg.Subscribe(s.push)
	return s
}

// V1 is the version 1 protocol (TCP 28900).
func (s *Service) V1() service.Protocol { return &v1{svc: s} }

// V2 is the version 2 protocol (TCP 28910).
func (s *Service) V2() service.Protocol { return &v2{svc: s} }

// listBacklog bounds an SB connection's unsent bytes: one list reply for a
// popular game can exceed the framework's default.
const listBacklog = 8 << 20

// BacklogLimit implements service.BacklogLimiter.
func (p *v1) BacklogLimit() int { return listBacklog }

// BacklogLimit implements service.BacklogLimiter.
func (p *v2) BacklogLimit() int { return listBacklog }

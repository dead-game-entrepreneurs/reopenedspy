// Package natneg pairs two clients by cookie, probes their NATs and tells each
// where to reach the other, directly or via the relay (docs/services/natneg.md).
package natneg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"time"

	nn "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/natneg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/relay"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
)

// Defaults for Options.
const (
	DefaultDeadbeatTimeout = 10 * time.Second
	DefaultRetryInterval   = 2 * time.Second
	DefaultTickInterval    = time.Second
	DefaultMaxSessions     = 4096
	DefaultAdaptiveMemory  = 10 * time.Minute
)

// natifyCookie is the cookie of NAT detection requests (NatifyHandler).
const natifyCookie = 777

// maxResends bounds ERT and CONNECT resends (MAX_RESENDS).
const maxResends = 3

// Relay leases relay ports for a pair (relay.Relay); it is called with
// Runtime.Mu held, so the relay must share this service's runtime.
type Relay interface {
	Lease(p relay.Pair) ([2]netip.AddrPort, error)
}

// Deps are the services natneg calls.
type Deps struct {
	// Relay is required in relay and adaptive modes.
	Relay Relay
}

// Options are natneg's settings; zero values take the defaults.
type Options struct {
	// PortProbe, IPProbe and IPPortProbe are the ERT probe sockets, nil when
	// unset; the caller serves them with HandleUDP too (docs/services/natneg.md).
	PortProbe, IPProbe, IPPortProbe *net.UDPConn
	// SkipERT sends no reachability probes (upstream SKIP_ERT).
	SkipERT bool
	// DeadbeatTimeout ends a session whose partner never arrived (10 s).
	DeadbeatTimeout time.Duration
	// RetryInterval spaces ERT and CONNECT resends (2 s).
	RetryInterval time.Duration
	// TickInterval is Run's period (1 s).
	TickInterval time.Duration
	// MaxSessions bounds sessions in progress (4096).
	MaxSessions int
	// Mode picks direct, relayed or adaptive endpoints (default relay).
	Mode relay.Mode
	// AdaptiveMemory is how long adaptive mode remembers a pair's attempt
	// or reported failure (10 min).
	AdaptiveMemory time.Duration
}

type role int

const (
	roleMain role = iota
	rolePortProbe
	roleIPProbe
	roleIPPortProbe
)

func (r role) String() string {
	return [...]string{"main", "port-probe", "ip-probe", "ipport-probe"}[r]
}

// driver is one socket natneg receives and sends on.
type driver struct {
	conn *net.UDPConn
	role role
}

func (d *driver) String() string {
	switch {
	case d == nil:
		return "unset"
	case d.conn == nil:
		return d.role.String()
	}
	return d.conn.LocalAddr().String()
}

type outbound struct {
	drv *driver
	to  netip.AddrPort
	p   nn.Packet
}

// Service is the natneg service. Its state is guarded by Runtime.Mu.
type Service struct {
	rt       *service.Runtime
	log      *slog.Logger
	relay    Relay
	opts     Options
	probes   [4]*driver
	mains    map[*net.UDPConn]*driver
	sessions map[uint32]*session
	pending  []outbound
	adaptive adaptiveMemory
}

// New creates the service; it refuses relay and adaptive modes without a relay.
func New(rt *service.Runtime, deps Deps, opts Options) (*Service, error) {
	if opts.Mode == "" {
		opts.Mode = relay.ModeRelay
	}
	if _, err := relay.ParseMode(string(opts.Mode)); err != nil {
		return nil, err
	}
	if opts.Mode != relay.ModeDirect && deps.Relay == nil {
		return nil, fmt.Errorf("natneg: %s mode needs a relay", opts.Mode)
	}
	if opts.DeadbeatTimeout <= 0 {
		opts.DeadbeatTimeout = DefaultDeadbeatTimeout
	}
	if opts.RetryInterval <= 0 {
		opts.RetryInterval = DefaultRetryInterval
	}
	if opts.TickInterval <= 0 {
		opts.TickInterval = DefaultTickInterval
	}
	if opts.MaxSessions <= 0 {
		opts.MaxSessions = DefaultMaxSessions
	}
	if opts.AdaptiveMemory <= 0 {
		opts.AdaptiveMemory = DefaultAdaptiveMemory
	}
	s := &Service{rt: rt, log: rt.Log.With("service", "natneg"), relay: deps.Relay, opts: opts,
		mains: map[*net.UDPConn]*driver{}, sessions: map[uint32]*session{}, adaptive: newAdaptiveMemory()}
	for r, conn := range map[role]*net.UDPConn{rolePortProbe: opts.PortProbe, roleIPProbe: opts.IPProbe,
		roleIPPortProbe: opts.IPPortProbe} {
		if conn != nil {
			s.probes[r] = &driver{conn: conn, role: r}
		}
	}
	s.log.Info("natneg connectivity", "mode", string(opts.Mode), "skip_ert", opts.SkipERT,
		"port_probe", s.probes[rolePortProbe].String(), "ip_probe", s.probes[roleIPProbe].String(),
		"ipport_probe", s.probes[roleIPPortProbe].String())
	if opts.Mode == relay.ModeDirect {
		s.log.Info("relay off; players are introduced directly, as on OpenSpy")
	}
	return s, nil
}

func (s *Service) driverFor(conn *net.UDPConn) *driver {
	for _, p := range s.probes {
		if p != nil && p.conn == conn {
			return p
		}
	}
	d := s.mains[conn]
	if d == nil {
		d = &driver{conn: conn, role: roleMain}
		s.mains[conn] = d
	}
	return d
}

func (s *Service) send(drv *driver, to netip.AddrPort, p nn.Packet) {
	if drv == nil {
		return
	}
	s.pending = append(s.pending, outbound{drv, to, p})
	s.log.Debug("natneg packet sent", "type", p.Type.String(), "ip", to.Addr().String(), "port", int(to.Port()),
		"cookie", p.Cookie, "driver", drv.String())
}

func (s *Service) take() []outbound {
	out := s.pending
	s.pending = nil
	return out
}

func deliver(out []outbound) {
	for _, o := range out {
		if o.drv.conn != nil {
			o.drv.conn.WriteToUDPAddrPort(o.p.Marshal(), o.to)
		}
	}
}

var errNotIPv4 = errors.New("natneg: not an IPv4 sender")

// HandleUDP handles one datagram on the main socket or a probe socket.
func (s *Service) HandleUDP(ctx context.Context, d service.Datagram) error {
	if !d.From.Addr().Is4() {
		return errNotIPv4
	}
	p, err := nn.Parse(d.Data)
	if err != nil {
		return err
	}
	s.handle(s.driverFor(d.Conn), d.From, p)
	deliver(s.take())
	return nil
}

func (s *Service) handle(drv *driver, from netip.AddrPort, p nn.Packet) {
	s.log.Debug("natneg packet received", "type", p.Type.String(), "ip", from.Addr().String(),
		"port", int(from.Port()), "cookie", p.Cookie, "version", int(p.Version), "driver", drv.String())
	switch p.Type {
	case nn.Init:
		s.handleInit(drv, from, p)
	case nn.ConnectAck:
		s.handleConnectAck(from, p)
	case nn.ERTAck:
		s.handleERTAck(drv, from, p)
	case nn.NatifyReq:
		s.handleNatify(from, p)
	case nn.AddressCheck:
		s.send(drv, from, nn.Packet{Version: p.Version, Type: nn.AddressReply, Cookie: p.Cookie,
			Init: nn.InitBody{Local: from}})
	case nn.Report:
		s.handleReport(drv, from, p)
	case nn.Preinit:
		s.send(drv, from, nn.Packet{Version: p.Version, Type: nn.PreinitAck, Cookie: p.Cookie,
			Preinit: nn.PreinitBody{ClientIndex: p.Preinit.ClientIndex, State: nn.PreinitReady,
				ClientID: p.Preinit.ClientID}})
	}
}

func (s *Service) handleNatify(from netip.AddrPort, p nn.Packet) {
	if p.Cookie != natifyCookie {
		s.log.Debug("natneg natify ignored", "ip", from.Addr().String(), "cookie", p.Cookie)
		return
	}
	var r role
	var gamePort uint8
	switch p.Init.PortType {
	case nn.PortGame, nn.PortNN1:
		r, gamePort = rolePortProbe, 1
	case nn.PortNN2:
		r = roleIPProbe
	case nn.PortNN3:
		r, gamePort = roleIPPortProbe, 1
	default:
		return
	}
	s.log.Info("natneg natify", "ip", from.Addr().String(), "port", int(from.Port()),
		"port_type", int(p.Init.PortType), "probe", r.String(), "probe_set", s.probes[r] != nil)
	s.send(s.probes[r], from, nn.Packet{Type: nn.ERTTest, Cookie: natifyCookie,
		Init: nn.InitBody{UseGamePort: gamePort, Local: zeroAddr}})
}

func (s *Service) handleReport(drv *driver, from netip.AddrPort, p nn.Packet) {
	r := p.Report
	s.log.Info("natneg report", "ip", from.Addr().String(), "port", int(from.Port()), "cookie", p.Cookie,
		"client_index", int(r.ClientIndex), "game", r.Game(), "port_type", int(r.PortType),
		"result", int(r.NegResult), "nat_type", r.NATType.String(), "mapping", r.MappingScheme.String())
	ack := p
	ack.Type = nn.ReportAck
	s.send(drv, from, ack)
	s.adaptive.report(s.rt.Now(), p.Cookie, r.NegResult)
}

// Run resends probes and CONNECTs and expires sessions every TickInterval
// until ctx ends.
func (s *Service) Run(ctx context.Context) error {
	t := time.NewTicker(s.opts.TickInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			s.rt.Mu.Lock()
			s.tick(s.rt.Now())
			out := s.take()
			s.rt.Mu.Unlock()
			deliver(out)
		}
	}
}

// Report counts the clients of sessions in progress whose INIT named a
// game. Runtime.Mu held.
func (s *Service) Report(r *stats.Report) {
	for _, sess := range s.sessions {
		if sess.gamename == "" {
			continue
		}
		for i := range sess.clients {
			if sess.clients[i].gotClient {
				r.Online(sess.gamename, fmt.Sprintf("%s:%d", pairID(sess.cookie), i))
			}
		}
	}
}

// Sessions counts sessions in progress. Runtime.Mu held.
func (s *Service) Sessions() int { return len(s.sessions) }

func pairID(cookie uint32) string { return fmt.Sprintf("natneg:%d", cookie) }

// MatchReported tells adaptive mode that the player at ip reported a finished
// (or dropped) game of game: every pair it was recently introduced to directly
// connected, so its next negotiation stays direct instead of counting as a
// retry. It takes the runtime lock; callers must not hold it.
func (s *Service) MatchReported(ip netip.Addr, game string) {
	if s.opts.Mode != relay.ModeAdaptive || !ip.IsValid() {
		return
	}
	s.rt.Mu.Lock()
	defer s.rt.Mu.Unlock()
	for _, key := range s.adaptive.played(s.rt.Now(), ip.Unmap(), game) {
		s.log.Info("natneg pair connected", "ip", ip.String(), "game", game, "pair", key[0].String()+","+key[1].String())
	}
}

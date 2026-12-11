// Package relay forwards a negotiated pair's game traffic through a UDP port
// pool, so players behind any NAT can connect (docs/services/relay.md).
package relay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
)

// Mode is the operator's connectivity choice.
type Mode string

const (
	// ModeRelay relays every negotiated pair (the default).
	ModeRelay Mode = "relay"
	// ModeAdaptive hands out direct endpoints unless a documented failure
	// signal says the pair needs the relay.
	ModeAdaptive Mode = "adaptive"
	// ModeDirect turns the relay off: an operator override for LAN testing.
	ModeDirect Mode = "direct"
)

// ParseMode validates a mode name; empty is ModeRelay.
func ParseMode(s string) (Mode, error) {
	switch m := Mode(s); m {
	case "":
		return ModeRelay, nil
	case ModeRelay, ModeAdaptive, ModeDirect:
		return m, nil
	}
	return "", fmt.Errorf("relay mode must be relay, adaptive or direct, not %q", s)
}

// Limits.
const (
	// MaxPorts bounds a pool; each pair holds two ports.
	MaxPorts = 2048
	// MaxDatagram is the largest datagram forwarded.
	MaxDatagram = 2048
	// HoldPackets and HoldTime bound datagrams held until the recipient has
	// sent to the relay (its NAT then admits replies).
	HoldPackets = 8
	HoldTime    = 5 * time.Second
	// ReuseDelay keeps a released port out of use, for stray packets.
	ReuseDelay = 5 * time.Second
	// PacketRate is the per-peer limit, in packets per second.
	PacketRate = 1000
)

// Defaults for Config.
const (
	DefaultIdleTimeout    = 60 * time.Second
	DefaultConfirmTimeout = 30 * time.Second
)

// ErrCapacity reports a pool without two free ports.
var ErrCapacity = errors.New("relay: no free relay ports")

// Config is the relay pool.
type Config struct {
	// Bind is the sockets' address; Address is advertised to clients.
	Bind, Address netip.Addr
	// First and Last bound the pool (inclusive).
	First, Last int
	// IdleTimeout ends a lease without traffic for this long (default 60 s).
	IdleTimeout time.Duration
	// ConfirmTimeout ends a lease neither peer has used (default 30 s).
	ConfirmTimeout time.Duration
}

// Validate checks the pool and advertised address.
func (c Config) Validate() error {
	switch {
	case !c.Address.Is4() || c.Address.IsUnspecified() || c.Address.IsMulticast():
		return fmt.Errorf("relay address %s is not a unicast IPv4 address", c.Address)
	case !c.Bind.Is4():
		return fmt.Errorf("relay bind address %s is not IPv4", c.Bind)
	case c.First < 1024 || c.Last > 65535 || c.First >= c.Last || c.Last-c.First+1 > MaxPorts:
		return fmt.Errorf("relay pool %d-%d must be 2 to %d unprivileged ports", c.First, c.Last, MaxPorts)
	}
	return nil
}

// Pair is one negotiated pair to relay.
type Pair struct {
	// ID names the pair in logs and stats keys (natneg: "natneg:<cookie>").
	ID string
	// Game is the gamename, for stats; may be empty.
	Game string
	// Peers[i] are the public addresses peer i may send from.
	Peers [2][]netip.Addr
}

type held struct {
	data []byte
	at   time.Time
}

// lease is one pair's two ports. ports[i] stands for peer i and is given to
// the other peer, so a datagram on ports[i] comes from peer 1-i.
type lease struct {
	n       uint64
	pair    Pair
	ports   [2]int
	paths   [2]netip.AddrPort
	held    [2][]held
	tokens  [2]float64
	refill  [2]time.Time
	created time.Time
	active  time.Time
	packets uint64
	dropped uint64
	proved  bool
}

type send struct {
	conn *net.UDPConn
	data []byte
	to   netip.AddrPort
}

// Relay is the relay pool. Its state is guarded by Runtime.Mu.
type Relay struct {
	rt      *service.Runtime
	cfg     Config
	log     *slog.Logger
	conns   map[int]*net.UDPConn
	byPort  map[int]*lease
	leases  map[uint64]*lease
	reuse   map[int]time.Time
	next    uint64
	pending []send
	bound   bool
}

// New creates a relay over a validated config; Listen binds its pool.
func New(rt *service.Runtime, cfg Config) *Relay {
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultIdleTimeout
	}
	if cfg.ConfirmTimeout <= 0 {
		cfg.ConfirmTimeout = DefaultConfirmTimeout
	}
	return &Relay{rt: rt, cfg: cfg, log: rt.Log.With("service", "relay"), conns: map[int]*net.UDPConn{},
		byPort: map[int]*lease{}, leases: map[uint64]*lease{}, reuse: map[int]time.Time{}}
}

// Listen binds every pool port.
func (r *Relay) Listen() error {
	if r.bound {
		return nil
	}
	for port := r.cfg.First; port <= r.cfg.Last; port++ {
		conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(r.cfg.Bind, uint16(port))))
		if err != nil {
			r.closeConns()
			return fmt.Errorf("relay port %d: %w", port, err)
		}
		r.conns[port] = conn
	}
	r.bound = true
	return nil
}

func (r *Relay) closeConns() {
	for port, conn := range r.conns {
		conn.Close()
		delete(r.conns, port)
	}
}

// Run binds the pool if needed and forwards until ctx ends, sweeping leases
// every second. It closes the sockets and forgets every lease on return.
func (r *Relay) Run(ctx context.Context) error {
	if err := r.Listen(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	for port, conn := range r.conns {
		wg.Go(func() { r.receive(ctx, port, conn) })
	}
	r.log.Info("relay listening", "address", r.cfg.Address.String(), "first_port", r.cfg.First,
		"last_port", r.cfg.Last)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-t.C:
			r.Tick()
		}
	}
	for _, conn := range r.conns {
		conn.Close()
	}
	wg.Wait()
	r.rt.Mu.Lock()
	r.leases, r.byPort = map[uint64]*lease{}, map[int]*lease{}
	r.rt.Mu.Unlock()
	return nil
}

// Lease reserves two ports for p and returns their advertised endpoints:
// endpoints[i] stands for peer i and goes to the other peer. Runtime.Mu held.
func (r *Relay) Lease(p Pair) ([2]netip.AddrPort, error) {
	now := r.rt.Now()
	var ports [2]int
	found := 0
	for port := r.cfg.First; port <= r.cfg.Last && found < 2; port++ {
		if r.byPort[port] != nil || now.Before(r.reuse[port]) {
			continue
		}
		ports[found] = port
		found++
	}
	if found < 2 {
		r.log.Warn("relay capacity exhausted", "pair", p.ID, "first_port", r.cfg.First, "last_port", r.cfg.Last)
		return [2]netip.AddrPort{}, fmt.Errorf("%w (%d-%d)", ErrCapacity, r.cfg.First, r.cfg.Last)
	}
	r.next++
	l := &lease{n: r.next, pair: p, ports: ports, created: now, active: now,
		tokens: [2]float64{PacketRate, PacketRate}, refill: [2]time.Time{now, now}}
	for _, port := range ports {
		delete(r.reuse, port)
		r.byPort[port] = l
	}
	r.leases[l.n] = l
	r.log.Info("relay lease opened", "pair", p.ID, "game", p.Game, "relay_ports", ports[:],
		"peer0", addrList(p.Peers[0]), "peer1", addrList(p.Peers[1]), "leases", len(r.leases))
	return [2]netip.AddrPort{r.endpoint(ports[0]), r.endpoint(ports[1])}, nil
}

func addrList(addrs []netip.Addr) []string {
	out := make([]string, len(addrs))
	for i, a := range addrs {
		out[i] = a.String()
	}
	return out
}

func (r *Relay) endpoint(port int) netip.AddrPort {
	return netip.AddrPortFrom(r.cfg.Address, uint16(port))
}

// Leases counts open leases. Runtime.Mu held.
func (r *Relay) Leases() int { return len(r.leases) }

// Report counts each relayed peer of a known game as online, keyed by the
// pair's ID and index. Runtime.Mu held.
func (r *Relay) Report(rep *stats.Report) {
	for _, l := range r.leases {
		if l.pair.Game == "" {
			continue
		}
		for i := range 2 {
			rep.Online(l.pair.Game, l.pair.ID+":"+strconv.Itoa(i))
		}
	}
}

func (r *Relay) release(l *lease, reason string) {
	delete(r.leases, l.n)
	for _, port := range l.ports {
		delete(r.byPort, port)
		r.reuse[port] = r.rt.Now().Add(ReuseDelay)
	}
	r.log.Info("relay lease released", "pair", l.pair.ID, "relay_ports", l.ports[:], "reason", reason,
		"packets", l.packets, "dropped", l.dropped, "leases", len(r.leases))
}

func (r *Relay) receive(ctx context.Context, port int, conn *net.UDPConn) {
	buf := make([]byte, MaxDatagram+1)
	for {
		n, src, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		src = netip.AddrPortFrom(src.Addr().Unmap(), src.Port())
		data := append([]byte(nil), buf[:n]...)
		r.rt.Mu.Lock()
		r.handle(port, src, data)
		out := r.pending
		r.pending = nil
		r.rt.Mu.Unlock()
		r.deliver(out)
	}
}

func (r *Relay) deliver(out []send) {
	for _, s := range out {
		if _, err := s.conn.WriteToUDPAddrPort(s.data, s.to); err != nil {
			r.log.Debug("relay send failed", "to", s.to.String(), "reason", err.Error())
		}
	}
}

func (r *Relay) drop(port int, src netip.AddrPort, reason string) {
	r.log.Debug("relay packet dropped", "relay_port", port, "ip", src.Addr().String(), "port", int(src.Port()),
		"reason", reason)
}

// handle forwards one datagram that arrived on port from src.
func (r *Relay) handle(port int, src netip.AddrPort, data []byte) {
	if len(data) > MaxDatagram {
		r.drop(port, src, "too-large")
		return
	}
	l := r.byPort[port]
	if l == nil {
		r.drop(port, src, "no-lease")
		return
	}
	dest := 0
	if l.ports[1] == port {
		dest = 1
	}
	sender := 1 - dest
	if !slices.Contains(l.pair.Peers[sender], src.Addr()) {
		l.dropped++
		r.drop(port, src, "unknown-source")
		return
	}
	now := r.rt.Now()
	if !l.allow(sender, now) {
		l.dropped++
		r.drop(port, src, "rate-limit")
		return
	}
	if l.paths[sender] != src {
		r.log.Debug("relay path learned", "pair", l.pair.ID, "peer", sender, "relay_port", port,
			"ip", src.Addr().String(), "port", int(src.Port()))
		l.paths[sender] = src
		if !l.proved && l.paths[dest].IsValid() {
			l.proved = true
			r.log.Info("relay lease confirmed", "pair", l.pair.ID, "relay_ports", l.ports[:],
				"peer0", l.paths[0].String(), "peer1", l.paths[1].String())
		}
	}
	l.active = now
	l.packets++
	// The sender's NAT now admits datagrams from port: release what waited.
	for _, h := range l.held[sender] {
		r.queue(port, h.data, src)
	}
	l.held[sender] = nil
	// Peer dest expects the sender's traffic from the port standing for the sender.
	from := l.ports[sender]
	if to := l.paths[dest]; to.IsValid() {
		r.queue(from, data, to)
		return
	}
	if len(l.held[dest]) >= HoldPackets {
		l.held[dest] = l.held[dest][1:]
		l.dropped++
	}
	l.held[dest] = append(l.held[dest], held{data, now})
	r.log.Debug("relay packet held", "pair", l.pair.ID, "peer", dest)
}

func (l *lease) allow(i int, now time.Time) bool {
	l.tokens[i] = min(PacketRate, l.tokens[i]+now.Sub(l.refill[i]).Seconds()*PacketRate)
	l.refill[i] = now
	if l.tokens[i] < 1 {
		return false
	}
	l.tokens[i]--
	return true
}

func (r *Relay) queue(from int, data []byte, to netip.AddrPort) {
	if conn := r.conns[from]; conn != nil {
		r.pending = append(r.pending, send{conn, data, to})
	}
}

// Tick drops held datagrams older than HoldTime, ends unused leases after
// ConfirmTimeout and idle ones after IdleTimeout. Run calls it every second.
func (r *Relay) Tick() {
	r.rt.Mu.Lock()
	defer r.rt.Mu.Unlock()
	now := r.rt.Now()
	for _, l := range r.leases {
		for i := range 2 {
			kept := l.held[i][:0]
			for _, h := range l.held[i] {
				if now.Sub(h.at) < HoldTime {
					kept = append(kept, h)
				} else {
					l.dropped++
				}
			}
			l.held[i] = kept
		}
		used := l.paths[0].IsValid() || l.paths[1].IsValid()
		switch {
		case !used && now.Sub(l.created) >= r.cfg.ConfirmTimeout:
			r.release(l, "unused")
		case used && now.Sub(l.active) >= r.cfg.IdleTimeout:
			r.release(l, "idle")
		}
	}
	for port, until := range r.reuse {
		if !now.Before(until) {
			delete(r.reuse, port)
		}
	}
}

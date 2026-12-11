// Package nattest simulates home and carrier-grade NATs on loopback: a NAT owns
// a public 127.0.0.N address and admits what its filtering allows.
package nattest

import (
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Mapping is how a NAT picks the public port for outbound traffic.
type Mapping int

const (
	// EndpointIndependent reuses one public port for every destination
	// (most home routers; RFC 6888 requires it of carrier-grade NAT).
	EndpointIndependent Mapping = iota
	// Symmetric opens a new public port for each destination.
	Symmetric
)

// Filtering is which inbound packets a mapping admits.
type Filtering int

const (
	// Open admits anyone (full cone).
	Open Filtering = iota
	// AddressDependent admits hosts the mapping has sent to.
	AddressDependent
	// PortDependent admits exact endpoints the mapping has sent to.
	PortDependent
)

// NAT is one translator with a public loopback address. Several consoles
// may share one NAT, as behind one carrier-grade NAT address.
type NAT struct {
	t         testing.TB
	Public    netip.Addr
	mapping   Mapping
	filtering Filtering
}

// New creates a NAT on public (a 127.0.0.0/8 address other than the server's).
func New(t testing.TB, public string, mapping Mapping, filtering Filtering) *NAT {
	return &NAT{t: t, Public: netip.MustParseAddr(public), mapping: mapping, filtering: filtering}
}

// Packet is a datagram a console received.
type Packet struct {
	From netip.AddrPort
	Data []byte
}

// Console is one game socket behind a NAT.
type Console struct {
	nat    *NAT
	mu     sync.Mutex
	shared *binding
	byDest map[netip.AddrPort]*binding
	inbox  chan Packet
}

// binding is one public port and the endpoints it has sent to.
type binding struct {
	conn *net.UDPConn
	sent map[netip.AddrPort]bool
	mu   sync.Mutex
}

// Console opens a game socket behind n.
func (n *NAT) Console() *Console {
	c := &Console{nat: n, byDest: map[netip.AddrPort]*binding{}, inbox: make(chan Packet, 64)}
	n.t.Cleanup(c.close)
	return c
}

func (c *Console) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.shared != nil {
		c.shared.conn.Close()
	}
	for _, b := range c.byDest {
		b.conn.Close()
	}
}

func (c *Console) bind(to netip.AddrPort) *binding {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.nat.mapping == EndpointIndependent && c.shared != nil {
		return c.shared
	}
	if b := c.byDest[to]; b != nil {
		return b
	}
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(c.nat.Public, 0)))
	require.NoError(c.nat.t, err)
	b := &binding{conn: conn, sent: map[netip.AddrPort]bool{}}
	if c.nat.mapping == EndpointIndependent {
		c.shared = b
	} else {
		c.byDest[to] = b
	}
	go c.receive(b)
	return b
}

func (c *Console) receive(b *binding) {
	buf := make([]byte, 4096)
	for {
		n, from, err := b.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		if !c.admits(b, from) {
			continue
		}
		select {
		case c.inbox <- Packet{From: from, Data: append([]byte(nil), buf[:n]...)}:
		default:
		}
	}
}

func (c *Console) admits(b *binding, from netip.AddrPort) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch c.nat.filtering {
	case PortDependent:
		return b.sent[from]
	case AddressDependent:
		for ep := range b.sent {
			if ep.Addr() == from.Addr() {
				return true
			}
		}
		return false
	}
	return true
}

// Send sends data to to through the NAT and returns the public endpoint used.
func (c *Console) Send(to netip.AddrPort, data []byte) netip.AddrPort {
	b := c.bind(to)
	b.mu.Lock()
	b.sent[to] = true
	b.mu.Unlock()
	_, err := b.conn.WriteToUDPAddrPort(data, to)
	require.NoError(c.nat.t, err)
	return b.conn.LocalAddr().(*net.UDPAddr).AddrPort()
}

// ErrTimeout reports that nothing arrived in time.
var ErrTimeout = errors.New("nattest: nothing received")

// Receive waits up to d for the next admitted packet.
func (c *Console) Receive(d time.Duration) (Packet, error) {
	select {
	case p := <-c.inbox:
		return p, nil
	case <-time.After(d):
		return Packet{}, ErrTimeout
	}
}

// ReceiveFrom waits up to d for a packet from from, discarding others.
func (c *Console) ReceiveFrom(from netip.AddrPort, d time.Duration) ([]byte, error) {
	deadline := time.Now().Add(d)
	for {
		p, err := c.Receive(time.Until(deadline))
		if err != nil {
			return nil, err
		}
		if p.From == from {
			return p.Data, nil
		}
	}
}

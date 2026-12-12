package natneg_test

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	nn "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/natneg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/natneg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/relay"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/nattest"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

const wait = 3 * time.Second

type server struct {
	rt    *service.Runtime
	svc   *natneg.Service
	main  netip.AddrPort
	main2 netip.AddrPort
	relay relay.Config
	conns map[string]*net.UDPConn
}

type config struct {
	mode       relay.Mode
	relayPorts int
	probes     bool
	secondMain bool
	// sharedIPProbe takes natneg2 on the IP probe socket, as production does.
	sharedIPProbe bool
	skipERT       bool
	edit          func(*natneg.Options)
}

func addrOf(c *net.UDPConn) netip.AddrPort { return c.LocalAddr().(*net.UDPAddr).AddrPort() }

func listen(t *testing.T, ip string) *net.UDPConn {
	c, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(ip), 0)))
	require.NoError(t, err)
	return c
}

// serve serves conn with the service's handler until the test ends.
func (s *server) serve(t *testing.T, conn *net.UDPConn) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.rt.ServeUDP(ctx, conn, "natneg", nil, s.svc.HandleUDP)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

// start runs natneg on 127.0.0.1 (and 127.0.0.9 with secondMain), with probe
// sockets on 127.0.0.1 (other port) and 127.0.0.9 when probes is set.
func start(t *testing.T, cfg config) *server {
	s := &server{rt: servicetest.Runtime(t, "natneg", nil), conns: map[string]*net.UDPConn{}}
	opts := natneg.Options{Mode: cfg.mode, SkipERT: cfg.skipERT, DeadbeatTimeout: 2 * time.Second,
		RetryInterval: 100 * time.Millisecond, TickInterval: 20 * time.Millisecond}
	var deps natneg.Deps
	if cfg.mode != relay.ModeDirect {
		ports := cfg.relayPorts
		if ports == 0 {
			ports = 8
		}
		var r *relay.Relay
		r, s.relay = nattest.Relay(t, s.rt, ports, nil)
		deps.Relay = r
	}
	if cfg.probes {
		opts.PortProbe, opts.IPProbe, opts.IPPortProbe = listen(t, "127.0.0.1"), listen(t, "127.0.0.9"),
			listen(t, "127.0.0.9")
	}
	if cfg.edit != nil {
		cfg.edit(&opts)
	}
	svc, err := natneg.New(s.rt, deps, opts)
	require.NoError(t, err)
	s.svc = svc
	main := listen(t, "127.0.0.1")
	s.main = addrOf(main)
	s.serve(t, main)
	if cfg.sharedIPProbe {
		s.main2 = addrOf(opts.IPProbe)
	} else if cfg.secondMain {
		main2 := listen(t, "127.0.0.9")
		s.main2 = addrOf(main2)
		s.serve(t, main2)
	}
	for _, c := range []*net.UDPConn{opts.PortProbe, opts.IPProbe, opts.IPPortProbe} {
		if c != nil {
			s.serve(t, c)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return s
}

// client is a negotiating game behind a simulated NAT, using one socket
// for negotiation and play (use_gameport 0), as the SDK does without a game socket.
type client struct {
	t      *testing.T
	c      *nattest.Console
	index  uint8
	cookie uint32
}

func newClient(t *testing.T, nat *nattest.NAT, index uint8, cookie uint32) *client {
	return &client{t: t, c: nat.Console(), index: index, cookie: cookie}
}

func (c *client) send(to netip.AddrPort, p nn.Packet) {
	p.Cookie = c.cookie
	c.c.Send(to, p.Marshal())
}

func (c *client) init(to netip.AddrPort, version, portType uint8) {
	c.send(to, nn.Packet{Version: version, Type: nn.Init, Init: nn.InitBody{PortType: portType,
		ClientIndex: c.index, Local: netip.MustParseAddrPort("192.0.2.10:6500"), Gamename: "gmtest"}})
}

// await returns the next natneg packet of type typ, acknowledging ERT tests
// to their sender as the SDK does.
func (c *client) await(typ nn.Type) (nn.Packet, netip.AddrPort) {
	c.t.Helper()
	deadline := time.Now().Add(wait)
	for {
		pkt, err := c.c.Receive(time.Until(deadline))
		require.NoError(c.t, err, "waiting for %s", typ)
		p, err := nn.Parse(pkt.Data)
		if err != nil {
			continue
		}
		if p.Type == nn.ERTTest {
			ack := p
			ack.Type = nn.ERTAck
			c.c.Send(pkt.From, ack.Marshal())
		}
		if p.Type == typ {
			return p, pkt.From
		}
	}
}

// negotiate runs both clients' INITs (NN1 to main, NN2 to main2 or main),
// waits for CONNECT and acknowledges it.
func negotiate(t *testing.T, s *server, a, b *client) (nn.Packet, nn.Packet) {
	t.Helper()
	nn2 := s.main
	if s.main2.IsValid() {
		nn2 = s.main2
	}
	for _, c := range []*client{a, b} {
		c.init(s.main, 2, nn.PortNN1)
		c.init(nn2, 2, nn.PortNN2)
	}
	ca, from := a.await(nn.Connect)
	a.send(from, nn.Packet{Version: 2, Type: nn.ConnectAck, Init: nn.InitBody{ClientIndex: a.index}})
	cb, from := b.await(nn.Connect)
	b.send(from, nn.Packet{Version: 2, Type: nn.ConnectAck, Init: nn.InitBody{ClientIndex: b.index}})
	require.Equal(t, nn.FinishedNoError, ca.Connect.Finished)
	require.Equal(t, nn.FinishedNoError, cb.Connect.Finished)
	return ca, cb
}

// pings has each client ping the endpoint its CONNECT named, as the SDK's
// CONNECT_PING exchange does, and reports whether both heard the other.
func pings(a, b *client, ca, cb nn.Packet) bool {
	toA, toB := ca.Connect.Remote, cb.Connect.Remote
	gotA, gotB := false, false
	for range 8 {
		a.send(toA, nn.Packet{Version: 2, Type: nn.ConnectPing, Connect: ca.Connect})
		b.send(toB, nn.Packet{Version: 2, Type: nn.ConnectPing, Connect: cb.Connect})
		deadline := time.Now().Add(150 * time.Millisecond)
		for !(gotA && gotB) && time.Now().Before(deadline) {
			if !gotA {
				if p, err := a.c.Receive(10 * time.Millisecond); err == nil && p.From == toA {
					gotA = true
				}
			}
			if !gotB {
				if p, err := b.c.Receive(10 * time.Millisecond); err == nil && p.From == toB {
					gotB = true
				}
			}
		}
		if gotA && gotB {
			return true
		}
	}
	return false
}

// negotiateTogether is negotiate with both clients reading at once, so each
// answers its ERT probes while the other waits (as two consoles do).
func negotiateTogether(t *testing.T, s *server, a, b *client) (nn.Packet, nn.Packet) {
	t.Helper()
	for _, c := range []*client{a, b} {
		c.init(s.main, 2, nn.PortNN1)
		c.init(s.main2, 2, nn.PortNN2)
	}
	type result struct {
		p    nn.Packet
		from netip.AddrPort
		err  error
	}
	read := func(c *client, out chan<- result) {
		deadline := time.Now().Add(wait)
		for {
			pkt, err := c.c.Receive(time.Until(deadline))
			if err != nil {
				out <- result{err: err}
				return
			}
			p, err := nn.Parse(pkt.Data)
			if err != nil {
				continue
			}
			if p.Type == nn.ERTTest {
				ack := p
				ack.Type = nn.ERTAck
				c.c.Send(pkt.From, ack.Marshal())
			}
			if p.Type == nn.Connect {
				out <- result{p: p, from: pkt.From}
				return
			}
		}
	}
	ra, rb := make(chan result, 1), make(chan result, 1)
	go read(a, ra)
	go read(b, rb)
	var got [2]nn.Packet
	for i, ch := range []chan result{ra, rb} {
		r := <-ch
		require.NoError(t, r.err)
		c := []*client{a, b}[i]
		c.send(r.from, nn.Packet{Version: 2, Type: nn.ConnectAck, Init: nn.InitBody{ClientIndex: c.index}})
		require.Equal(t, nn.FinishedNoError, r.p.Connect.Finished)
		got[i] = r.p
	}
	return got[0], got[1]
}

// pingsToSource models the SDK client (Black Hawk Down 0x28f98): a
// CONNECT_PING from any source becomes the peer endpoint the next pings go to.
func pingsToSource(a, b *client, ca, cb nn.Packet) bool {
	to := map[*client]netip.AddrPort{a: ca.Connect.Remote, b: cb.Connect.Remote}
	got := map[*client]bool{}
	for range 8 {
		for _, c := range []*client{a, b} {
			c.send(to[c], nn.Packet{Version: 2, Type: nn.ConnectPing, Connect: nn.ConnectBody{Remote: to[c]}})
		}
		deadline := time.Now().Add(150 * time.Millisecond)
		for !(got[a] && got[b]) && time.Now().Before(deadline) {
			for _, c := range []*client{a, b} {
				pkt, err := c.c.Receive(10 * time.Millisecond)
				if err != nil {
					continue
				}
				if p, err := nn.Parse(pkt.Data); err == nil && p.Type == nn.ConnectPing && p.Cookie == c.cookie {
					to[c], got[c] = pkt.From, true
				}
			}
		}
		if got[a] && got[b] {
			return true
		}
	}
	return false
}

func (s *server) isRelay(ap netip.AddrPort) bool {
	return ap.Addr() == s.relay.Address && int(ap.Port()) >= s.relay.First && int(ap.Port()) <= s.relay.Last
}

func (s *server) sessions() int {
	s.rt.Mu.Lock()
	defer s.rt.Mu.Unlock()
	return s.svc.Sessions()
}

func TestNewRefusesRelayModeWithoutRelay(t *testing.T) {
	_, err := natneg.New(servicetest.Runtime(t, "natneg", nil), natneg.Deps{}, natneg.Options{})
	require.Error(t, err, "relay is the default mode")
	_, err = natneg.New(servicetest.Runtime(t, "natneg", nil), natneg.Deps{}, natneg.Options{Mode: "auto"})
	require.Error(t, err)
	_, err = natneg.New(servicetest.Runtime(t, "natneg", nil), natneg.Deps{}, natneg.Options{Mode: relay.ModeDirect})
	require.NoError(t, err)
}

// TestRelaySymmetricPair: two symmetric, port-restricted NATs cannot reach
// each other directly; forced relay hands each a relay endpoint that works.
func TestRelaySymmetricPair(t *testing.T) {
	s := start(t, config{mode: relay.ModeRelay})
	a := newClient(t, nattest.New(t, "127.0.0.2", nattest.Symmetric, nattest.PortDependent), 0, 41)
	b := newClient(t, nattest.New(t, "127.0.0.3", nattest.Symmetric, nattest.PortDependent), 1, 41)
	ca, cb := negotiate(t, s, a, b)
	require.True(t, s.isRelay(ca.Connect.Remote), ca.Connect.Remote.String())
	require.True(t, s.isRelay(cb.Connect.Remote), cb.Connect.Remote.String())
	require.NotEqual(t, ca.Connect.Remote, cb.Connect.Remote, "each peer has its own relay port")
	require.True(t, pings(a, b, ca, cb))
	require.Eventually(t, func() bool { return s.sessions() == 0 }, wait, 10*time.Millisecond,
		"both CONNECT_ACKs end the session; the lease outlives it")
	require.True(t, pings(a, b, ca, cb))
}

// TestRelaySharedCarrierAddress: two players behind one carrier-grade NAT
// address. Upstream would exchange their private addresses (same public IP).
func TestRelaySharedCarrierAddress(t *testing.T) {
	for name, mapping := range map[string]nattest.Mapping{"endpoint-independent": nattest.EndpointIndependent,
		"symmetric": nattest.Symmetric} {
		t.Run(name, func(t *testing.T) {
			s := start(t, config{mode: relay.ModeRelay})
			cgn := nattest.New(t, "127.0.0.4", mapping, nattest.PortDependent)
			a, b := newClient(t, cgn, 0, 42), newClient(t, cgn, 1, 42)
			ca, cb := negotiate(t, s, a, b)
			require.True(t, s.isRelay(ca.Connect.Remote))
			require.True(t, pings(a, b, ca, cb))
		})
	}
}

func TestRelayCapacityRefusesThePair(t *testing.T) {
	s := start(t, config{mode: relay.ModeRelay, relayPorts: 2})
	natA := nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open)
	natB := nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.Open)
	negotiate(t, s, newClient(t, natA, 0, 1), newClient(t, natB, 1, 1))

	a, b := newClient(t, natA, 0, 2), newClient(t, natB, 1, 2)
	for _, c := range []*client{a, b} {
		c.init(s.main, 2, nn.PortNN1)
		c.init(s.main, 2, nn.PortNN2)
	}
	ca, _ := a.await(nn.Connect)
	assert.Equal(t, nn.FinishedDeadbeat, ca.Connect.Finished, "refused rather than sent direct")
}

func TestDirectWorksForOpenNATs(t *testing.T) {
	s := start(t, config{mode: relay.ModeDirect, skipERT: true})
	a := newClient(t, nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open), 0, 43)
	b := newClient(t, nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.Open), 1, 43)
	ca, cb := negotiate(t, s, a, b)
	assert.Equal(t, netip.MustParseAddr("127.0.0.3"), ca.Connect.Remote.Addr(), "the peer's NN1 source")
	assert.Equal(t, netip.MustParseAddr("127.0.0.2"), cb.Connect.Remote.Addr())
	require.True(t, pings(a, b, ca, cb))
}

func TestDirectBlockedForSymmetricPair(t *testing.T) {
	s := start(t, config{mode: relay.ModeDirect, skipERT: true})
	a := newClient(t, nattest.New(t, "127.0.0.2", nattest.Symmetric, nattest.PortDependent), 0, 44)
	b := newClient(t, nattest.New(t, "127.0.0.3", nattest.Symmetric, nattest.PortDependent), 1, 44)
	ca, cb := negotiate(t, s, a, b)
	require.False(t, pings(a, b, ca, cb))
}

// TestAdaptiveRelaysARetry: adaptive mode hands a pair direct endpoints
// first and the relay when the same two addresses negotiate again.
func TestAdaptiveRelaysARetry(t *testing.T) {
	s := start(t, config{mode: relay.ModeAdaptive, skipERT: true})
	natA := nattest.New(t, "127.0.0.2", nattest.Symmetric, nattest.PortDependent)
	natB := nattest.New(t, "127.0.0.3", nattest.Symmetric, nattest.PortDependent)
	a, b := newClient(t, natA, 0, 45), newClient(t, natB, 1, 45)
	ca, cb := negotiate(t, s, a, b)
	require.False(t, s.isRelay(ca.Connect.Remote))
	require.False(t, pings(a, b, ca, cb), "blocked direct attempt")

	a, b = newClient(t, natA, 0, 46), newClient(t, natB, 1, 46)
	ca, cb = negotiate(t, s, a, b)
	require.True(t, s.isRelay(ca.Connect.Remote))
	require.True(t, s.isRelay(cb.Connect.Remote))
	require.True(t, pings(a, b, ca, cb))
}

// TestAdaptiveDesyncStaysDirect: a pair introduced directly that then reports
// a game connected, so its next negotiation (after a desync, say) is not a retry.
func TestAdaptiveDesyncStaysDirect(t *testing.T) {
	s := start(t, config{mode: relay.ModeAdaptive, skipERT: true})
	natA := nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open)
	natB := nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.Open)
	a, b := newClient(t, natA, 0, 70), newClient(t, natB, 1, 70)
	ca, _ := negotiate(t, s, a, b)
	require.False(t, s.isRelay(ca.Connect.Remote))

	s.svc.MatchReported(netip.MustParseAddr("127.0.0.3"), "othergame")
	a, b = newClient(t, natA, 0, 71), newClient(t, natB, 1, 71)
	ca, _ = negotiate(t, s, a, b)
	require.True(t, s.isRelay(ca.Connect.Remote), "another game's report proves nothing: a retry")

	s.svc.MatchReported(netip.MustParseAddr("127.0.0.3"), "gmtest") // one player's report is enough
	for cookie := uint32(72); cookie < 74; cookie++ {
		a, b = newClient(t, natA, 0, cookie), newClient(t, natB, 1, cookie)
		ca, cb := negotiate(t, s, a, b)
		require.False(t, s.isRelay(ca.Connect.Remote), "the pair connected directly: stays direct")
		require.False(t, s.isRelay(cb.Connect.Remote))
	}
}

// TestAdaptiveRelaysSymmetricMapping: with NN1 and NN2 on two server
// addresses, a NAT mapping per destination shows two ports and is relayed.
func TestAdaptiveRelaysSymmetricMapping(t *testing.T) {
	s := start(t, config{mode: relay.ModeAdaptive, skipERT: true, secondMain: true})
	a := newClient(t, nattest.New(t, "127.0.0.2", nattest.Symmetric, nattest.PortDependent), 0, 47)
	b := newClient(t, nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.PortDependent), 1, 47)
	ca, cb := negotiate(t, s, a, b)
	require.True(t, s.isRelay(ca.Connect.Remote))
	require.True(t, pings(a, b, ca, cb))

	c := newClient(t, nattest.New(t, "127.0.0.5", nattest.EndpointIndependent, nattest.Open), 0, 48)
	d := newClient(t, nattest.New(t, "127.0.0.6", nattest.EndpointIndependent, nattest.Open), 1, 48)
	cc, cd := negotiate(t, s, c, d)
	require.False(t, s.isRelay(cc.Connect.Remote), "no signal: direct")
	require.True(t, pings(c, d, cc, cd))
}

// TestAdaptivePredictsFromFiltering: with every probe and natneg2 on the
// second address, a symmetric NAT goes direct to a peer admitting new ports of
// a contacted address, and is relayed to a port-restricted one.
func TestAdaptivePredictsFromFiltering(t *testing.T) {
	s := start(t, config{mode: relay.ModeAdaptive, probes: true, secondMain: true})
	a := newClient(t, nattest.New(t, "127.0.0.2", nattest.Symmetric, nattest.PortDependent), 0, 60)
	b := newClient(t, nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.AddressDependent), 1, 60)
	ca, cb := negotiateTogether(t, s, a, b)
	require.False(t, s.isRelay(ca.Connect.Remote), "predicted to work: direct")
	require.False(t, pings(a, b, ca, cb), "the symmetric side's pings come from a new port")
	require.True(t, pingsToSource(a, b, ca, cb), "and connect once each answers the ping's source")

	c := newClient(t, nattest.New(t, "127.0.0.5", nattest.Symmetric, nattest.PortDependent), 0, 61)
	d := newClient(t, nattest.New(t, "127.0.0.6", nattest.EndpointIndependent, nattest.PortDependent), 1, 61)
	cc, cd := negotiateTogether(t, s, c, d)
	require.True(t, s.isRelay(cc.Connect.Remote), "predicted to fail: relayed in the first CONNECT")
	require.True(t, pings(c, d, cc, cd))
}

// TestAdaptiveSharedIPProbe: with natneg2 on the IP probe socket (production),
// a port-restricted client answers that probe from a contacted endpoint, which
// must not read as open filtering.
func TestAdaptiveSharedIPProbe(t *testing.T) {
	s := start(t, config{mode: relay.ModeAdaptive, probes: true, sharedIPProbe: true})
	c := newClient(t, nattest.New(t, "127.0.0.5", nattest.Symmetric, nattest.PortDependent), 0, 62)
	d := newClient(t, nattest.New(t, "127.0.0.6", nattest.EndpointIndependent, nattest.PortDependent), 1, 62)
	cc, cd := negotiateTogether(t, s, c, d)
	require.True(t, s.isRelay(cc.Connect.Remote), "predicted to fail: relayed in the first CONNECT")
	require.True(t, pings(c, d, cc, cd))
}

// TestERTProbes: a full-cone client answers the unsolicited probes from the
// other address (got_your_data 1); a port-restricted one never sees them.
func TestERTProbes(t *testing.T) {
	s := start(t, config{mode: relay.ModeDirect, probes: true})
	a := newClient(t, nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open), 0, 49)
	b := newClient(t, nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.PortDependent), 1, 49)
	ca, cb := negotiate(t, s, a, b)
	assert.Equal(t, uint8(1), ca.Connect.GotYourData)
	assert.Equal(t, uint8(0), cb.Connect.GotYourData)
}

func TestERTUnsetProbesTimeOut(t *testing.T) {
	s := start(t, config{mode: relay.ModeDirect})
	a := newClient(t, nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open), 0, 50)
	b := newClient(t, nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.Open), 1, 50)
	ca, _ := negotiate(t, s, a, b)
	assert.Equal(t, uint8(0), ca.Connect.GotYourData, "CONNECT follows once the unanswered probes give up")
}

func TestDeadbeat(t *testing.T) {
	s := start(t, config{mode: relay.ModeRelay})
	a := newClient(t, nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open), 0, 51)
	a.init(s.main, 3, nn.PortNN1)
	p, _ := a.await(nn.Connect)
	assert.Equal(t, nn.FinishedDeadbeat, p.Connect.Finished)
	assert.Equal(t, netip.MustParseAddrPort("0.0.0.0:0"), p.Connect.Remote)
	assert.Equal(t, uint32(51), p.Cookie)
	assert.Equal(t, uint8(3), p.Version)
}

// TestReplies covers the packets answered straight from the receiving
// socket: INIT_ACK, ADDRESS_REPLY, REPORT_ACK, PREINIT_ACK and natify probes.
func TestReplies(t *testing.T) {
	s := start(t, config{mode: relay.ModeDirect, probes: true, skipERT: true})
	nat := nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open)
	c := newClient(t, nat, 1, 0x01020304)

	c.send(s.main, nn.Packet{Version: 3, Type: nn.Init, Init: nn.InitBody{PortType: nn.PortNN2, ClientIndex: 1,
		UseGamePort: 5, Local: netip.MustParseAddrPort("192.0.2.10:6500")}})
	ack, from := c.await(nn.InitAck)
	assert.Equal(t, s.main, from)
	assert.Equal(t, nn.InitBody{PortType: nn.PortNN2, UseGamePort: 1, Local: netip.MustParseAddrPort("0.0.0.0:0")},
		ack.Init, "upstream's INIT_ACK drops the client index and local address")
	assert.Equal(t, uint32(0x01020304), ack.Cookie)

	public := c.c.Send(s.main, nn.Packet{Version: 3, Type: nn.AddressCheck, Cookie: 9}.Marshal())
	reply, _ := c.await(nn.AddressReply)
	assert.Equal(t, public, reply.Init.Local)
	assert.Equal(t, uint32(9), reply.Cookie)

	var r nn.ReportBody
	r.NegResult, r.NATType = 1, nn.FullCone
	copy(r.Gamename[:], "gmtest")
	c.send(s.main, nn.Packet{Version: 3, Type: nn.Report, Report: r})
	rack, _ := c.await(nn.ReportAck)
	assert.Equal(t, r, rack.Report)

	c.send(s.main, nn.Packet{Version: 4, Type: nn.Preinit, Preinit: nn.PreinitBody{ClientIndex: 1,
		ClientID: [4]byte{1, 2, 3, 4}}})
	pre, _ := c.await(nn.PreinitAck)
	assert.Equal(t, nn.PreinitBody{ClientIndex: 1, State: nn.PreinitReady, ClientID: [4]byte{1, 2, 3, 4}}, pre.Preinit)

	natify := newClient(t, nat, 0, 777)
	natify.send(s.main, nn.Packet{Version: 3, Type: nn.NatifyReq, Init: nn.InitBody{PortType: nn.PortNN3}})
	ert, from := natify.await(nn.ERTTest)
	assert.Equal(t, netip.MustParseAddr("127.0.0.9"), from.Addr(), "from the other-IP other-port probe")
	assert.Equal(t, uint8(1), ert.Init.UseGamePort)
}

func TestReportCountsNegotiatingClients(t *testing.T) {
	s := start(t, config{mode: relay.ModeDirect})
	a := newClient(t, nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open), 0, 52)
	a.init(s.main, 2, nn.PortNN1)
	a.await(nn.InitAck)
	rep := stats.NewReport()
	s.rt.Mu.Lock()
	s.svc.Report(rep)
	s.rt.Mu.Unlock()
	assert.Equal(t, 1, rep.Title("gmtest", "Test", "PC").PlayersOnline)
}

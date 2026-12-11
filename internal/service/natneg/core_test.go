package natneg

// Ports of natneg-helper's Handlers tests (NatNegCore_test.go,
// IHandler_test.go), driven with a fake clock and fake sockets.

import (
	"log/slog"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	nn "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/natneg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/relay"
)

type harness struct {
	t   *testing.T
	s   *Service
	now time.Time
	// answerERTs answers every probe; port probes are always answered, as upstream's test does.
	answerERTs bool
	mains      [3]*driver
	erts       map[role]int
	connects   []outbound
	deadbeats  int
	initAcks   int
	other      []outbound
}

func newHarness(t *testing.T, deadbeat time.Duration, skipERT bool) *harness {
	h := &harness{t: t, now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), erts: map[role]int{}}
	rt := service.NewRuntime("natneg", nil, nil, slog.New(slog.DiscardHandler))
	rt.Now = func() time.Time { return h.now }
	s, err := New(rt, Deps{}, Options{Mode: relay.ModeDirect, SkipERT: skipERT, DeadbeatTimeout: deadbeat})
	require.NoError(t, err)
	for _, r := range []role{rolePortProbe, roleIPProbe, roleIPPortProbe} {
		s.probes[r] = &driver{role: r}
	}
	for i := range h.mains {
		h.mains[i] = &driver{role: roleMain}
	}
	h.s = s
	return h
}

func (h *harness) drain() {
	for len(h.s.pending) > 0 {
		for _, o := range h.s.take() {
			switch o.p.Type {
			case nn.ERTTest:
				h.erts[o.drv.role]++
				if h.answerERTs || o.drv.role == rolePortProbe {
					ack := o.p
					ack.Type = nn.ERTAck
					h.s.handle(o.drv, o.to, ack)
				}
			case nn.Connect:
				if o.p.Connect.Finished == nn.FinishedDeadbeat {
					h.deadbeats++
				} else {
					h.connects = append(h.connects, o)
				}
			case nn.InitAck:
				h.initAcks++
			default:
				h.other = append(h.other, o)
			}
		}
	}
}

func (h *harness) init(cookie uint32, version, index, portType, gamePort uint8, from string, drv int, private string) {
	h.s.handle(h.mains[drv], netip.MustParseAddrPort(from), nn.Packet{Version: version, Type: nn.Init,
		Cookie: cookie, Init: nn.InitBody{PortType: portType, ClientIndex: index, UseGamePort: gamePort,
			Local: netip.MustParseAddrPort(private), Gamename: "gmtest"}})
	h.drain()
}

func (h *harness) tick() {
	h.now = h.now.Add(time.Second)
	h.s.tick(h.now)
	h.drain()
}

// tickUntil ticks up to n times until done reports true.
func (h *harness) tickUntil(n int, done func() bool) {
	for i := 0; i < n && !done(); i++ {
		h.tick()
	}
}

func (h *harness) gone(cookie uint32) func() bool {
	return func() bool { return h.s.sessions[cookie] == nil }
}

// connectsTo returns the remote endpoints CONNECTs to ip carried.
func (h *harness) connectsTo(ip string) []netip.AddrPort {
	var out []netip.AddrPort
	for _, c := range h.connects {
		if c.to.Addr() == netip.MustParseAddr(ip) {
			out = append(out, c.p.Connect.Remote)
		}
	}
	return out
}

const (
	pubA = "198.51.100.10"
	pubB = "203.0.113.20"
)

func TestInitGotPeersOpenNATAll(t *testing.T) {
	h := newHarness(t, 15*time.Second, false)
	h.answerERTs = true
	h.init(111, 2, 0, nn.PortGame, 1, pubA+":7777", 0, "192.0.2.1:7777")
	h.init(111, 2, 0, nn.PortNN1, 1, pubA+":12312", 0, "192.0.2.1:7777")
	h.init(111, 2, 0, nn.PortNN2, 1, pubA+":7778", 1, "192.0.2.1:7777")
	h.init(111, 2, 1, nn.PortGame, 1, pubB+":7777", 0, "192.0.2.1:7777")
	h.init(111, 2, 1, nn.PortNN1, 1, pubB+":22312", 0, "192.0.2.1:7777")
	h.init(111, 2, 1, nn.PortNN2, 1, pubB+":7778", 1, "192.0.2.1:7777")
	h.tick()

	assert.NotZero(t, h.erts[rolePortProbe])
	assert.NotZero(t, h.erts[roleIPProbe])
	assert.NotZero(t, h.erts[roleIPPortProbe])
	require.NotEmpty(t, h.connects)
	assert.Contains(t, h.connectsTo(pubA), netip.MustParseAddrPort(pubB+":7777"), "the peer's game-port INIT source")
	assert.Contains(t, h.connectsTo(pubB), netip.MustParseAddrPort(pubA+":7777"))
	assert.Zero(t, h.deadbeats)
	assert.Equal(t, 6, h.initAcks)
}

func restrictedConeWithFullCone(h *harness, sameIP bool) {
	b := pubB
	if sameIP {
		b = pubA
	}
	h.answerERTs = true
	h.init(111, 3, 0, nn.PortGame, 1, pubA+":7777", 0, "192.0.2.1:7777")
	h.init(111, 3, 0, nn.PortNN1, 1, pubA+":12312", 0, "192.0.2.1:7777")
	h.init(111, 3, 0, nn.PortNN2, 1, pubA+":7778", 1, "192.0.2.1:7777")
	h.init(111, 3, 0, nn.PortNN3, 1, pubA+":7778", 2, "192.0.2.1:7777")
	h.answerERTs = false
	h.init(111, 3, 1, nn.PortNN1, 0, b+":5777", 0, "192.0.2.2:5555")
	h.init(111, 3, 1, nn.PortNN2, 0, b+":52312", 0, "192.0.2.2:5555")
	h.init(111, 3, 1, nn.PortNN3, 0, b+":5778", 1, "192.0.2.2:5555")
}

func TestInitRestrictedConeWithFullConeNoAcksExpectDelete(t *testing.T) {
	h := newHarness(t, 15*time.Second, false)
	restrictedConeWithFullCone(h, false)
	h.tick()
	assert.Empty(t, h.connects, "client 1 still waits for its IP probes")
	assert.NotZero(t, h.erts[rolePortProbe])
	assert.NotZero(t, h.erts[roleIPProbe])
	assert.NotZero(t, h.erts[roleIPPortProbe])

	// An ERT ack on a main socket counts as the port probe.
	h.s.handle(h.mains[1], netip.MustParseAddrPort(pubB+":5778"), nn.Packet{Version: 3, Type: nn.ERTAck, Cookie: 111})
	h.tickUntil(120, h.gone(111))

	require.NotEmpty(t, h.connects)
	assert.Contains(t, h.connectsTo(pubA), netip.MustParseAddrPort(pubB+":5777"), "client 1's NN1 source")
	assert.Contains(t, h.connectsTo(pubB), netip.MustParseAddrPort(pubA+":7777"))
	assert.Zero(t, h.deadbeats)
	assert.Nil(t, h.s.sessions[111], "deleted after the unacknowledged CONNECT resends")
}

func TestInitRestrictedConeWithFullConeExpectNoERT(t *testing.T) {
	h := newHarness(t, 15*time.Second, true)
	restrictedConeWithFullCone(h, false)
	assert.Empty(t, h.erts)
	assert.NotEmpty(t, h.connects, "SKIP_ERT connects as soon as every INIT arrived")
	h.tickUntil(120, h.gone(111))
	assert.Zero(t, h.deadbeats)
	assert.Nil(t, h.s.sessions[111])
}

func TestInitSameIPExchangesPrivateAddresses(t *testing.T) {
	h := newHarness(t, 15*time.Second, false)
	restrictedConeWithFullCone(h, true)
	h.tickUntil(120, h.gone(111))
	require.NotEmpty(t, h.connects)
	for _, c := range h.connects {
		if c.to.Port() == 5777 || c.to.Port() == 52312 || c.to.Port() == 5778 {
			assert.Equal(t, netip.MustParseAddrPort("192.0.2.1:7777"), c.p.Connect.Remote)
		} else {
			assert.Equal(t, netip.MustParseAddrPort("192.0.2.2:5555"), c.p.Connect.Remote)
		}
	}
	assert.Zero(t, h.deadbeats)
	assert.Nil(t, h.s.sessions[111])
}

func TestDeadbeat(t *testing.T) {
	h := newHarness(t, 2*time.Second, false)
	h.init(111, 0, 0, nn.PortGame, 1, "127.0.0.1:7777", 0, "192.0.2.1:7777")
	h.tickUntil(60, func() bool { return h.deadbeats > 0 })
	assert.NotZero(t, h.deadbeats)
	assert.Nil(t, h.s.sessions[111])
}

func TestNatifyRequest(t *testing.T) {
	h := newHarness(t, 2*time.Second, false)
	h.s.handle(h.mains[0], netip.MustParseAddrPort("127.0.0.1:7777"), nn.Packet{Version: 3, Type: nn.NatifyReq,
		Cookie: natifyCookie})
	out := h.s.take()
	require.Len(t, out, 1)
	assert.Equal(t, rolePortProbe, out[0].drv.role)
	assert.Equal(t, nn.ERTTest, out[0].p.Type)
	assert.Equal(t, uint8(0), out[0].p.Version, "upstream sends natify probes as version 0")
	assert.Equal(t, uint8(1), out[0].p.Init.UseGamePort)

	h.s.handle(h.mains[0], netip.MustParseAddrPort("127.0.0.1:7777"), nn.Packet{Version: 3, Type: nn.NatifyReq,
		Cookie: 778})
	assert.Empty(t, h.s.take(), "only the natify cookie is answered")
}

func TestReport(t *testing.T) {
	h := newHarness(t, 2*time.Second, false)
	var r nn.ReportBody
	copy(r.Gamename[:], "gamename")
	h.s.handle(h.mains[0], netip.MustParseAddrPort("127.0.0.1:7777"), nn.Packet{Version: 4, Type: nn.Report,
		Cookie: 5, Report: r})
	out := h.s.take()
	require.Len(t, out, 1)
	assert.Equal(t, nn.ReportAck, out[0].p.Type)
	assert.Equal(t, "gamename", out[0].p.Report.Game())
}

func TestInitExpectConnectWithRetryVerifyDeleteAfterAck(t *testing.T) {
	h := newHarness(t, 15*time.Second, false)
	const cookie = 123321
	for i, pt := range []uint8{nn.PortGame, nn.PortNN1, nn.PortNN2} {
		h.init(cookie, 2, 0, pt, 1, pubA+":6500", i, "192.0.2.1:7777")
	}
	for i, pt := range []uint8{nn.PortGame, nn.PortNN1, nn.PortNN2} {
		h.init(cookie, 2, 1, pt, 1, pubB+":6500", i, "192.0.2.1:7777")
	}
	h.tickUntil(15, func() bool { return len(h.connects) > 0 })
	require.NotEmpty(t, h.connects)
	assert.Equal(t, netip.MustParseAddrPort(pubB+":6500"), h.connectsTo(pubA)[0])
	assert.Equal(t, netip.MustParseAddrPort(pubA+":6500"), h.connectsTo(pubB)[0])

	first := len(h.connects)
	h.tickUntil(10, func() bool { return len(h.connects) > first })
	require.Greater(t, len(h.connects), first, "CONNECT resent without an ack")

	h.s.handle(h.mains[1], netip.MustParseAddrPort(pubB+":6500"), nn.Packet{Type: nn.ConnectAck, Cookie: cookie})
	h.s.handle(h.mains[1], netip.MustParseAddrPort(pubA+":6500"), nn.Packet{Type: nn.ConnectAck, Cookie: cookie})
	assert.Nil(t, h.s.sessions[cookie], "both acks end the session")
	assert.Equal(t, 6, h.initAcks)
}

func TestInitExpectDeadbeat(t *testing.T) {
	h := newHarness(t, 2*time.Second, false)
	for i, pt := range []uint8{nn.PortGame, nn.PortNN1, nn.PortNN2} {
		h.init(9, 2, 1, pt, 1, pubA+":6500", i, "192.0.2.1:7777")
	}
	h.tickUntil(10, func() bool { return h.deadbeats > 0 })
	assert.Equal(t, 3, h.deadbeats, "one per INIT source")
}

// TestOneSidedAckEnds: upstream kept a session whose other client never
// acknowledged; it now ends once that client's resends are exhausted.
func TestOneSidedAckEnds(t *testing.T) {
	h := newHarness(t, 15*time.Second, true)
	h.init(7, 2, 0, nn.PortNN1, 0, pubA+":6500", 0, "192.0.2.1:7777")
	h.init(7, 2, 0, nn.PortNN2, 0, pubA+":6500", 1, "192.0.2.1:7777")
	h.init(7, 2, 1, nn.PortNN1, 0, pubB+":6500", 0, "192.0.2.1:7777")
	h.init(7, 2, 1, nn.PortNN2, 0, pubB+":6500", 1, "192.0.2.1:7777")
	require.NotEmpty(t, h.connects)
	h.s.handle(h.mains[0], netip.MustParseAddrPort(pubA+":6500"), nn.Packet{Type: nn.ConnectAck, Cookie: 7})
	h.tickUntil(60, h.gone(7))
	assert.Nil(t, h.s.sessions[7])
}

func TestInitClientIndexOutOfRange(t *testing.T) {
	h := newHarness(t, 2*time.Second, false)
	h.init(1, 2, 2, nn.PortNN1, 0, pubA+":6500", 0, "192.0.2.1:7777")
	assert.Equal(t, 1, h.initAcks, "acknowledged like upstream")
	assert.Empty(t, h.s.sessions, "but not paired")
}

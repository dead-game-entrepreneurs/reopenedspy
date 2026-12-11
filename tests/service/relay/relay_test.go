package relay_test

import (
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/relay"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/nattest"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

const wait = 2 * time.Second

// clock is a fake time source shared by the relay's goroutines.
type clock struct{ ns atomic.Int64 }

func newClock() *clock {
	c := &clock{}
	c.ns.Store(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano())
	return c
}
func (c *clock) Now() time.Time          { return time.Unix(0, c.ns.Load()) }
func (c *clock) Advance(d time.Duration) { c.ns.Add(int64(d)) }

func setup(t *testing.T, ports int, edit func(*relay.Config)) (*service.Runtime, *relay.Relay, *clock) {
	rt := servicetest.Runtime(t, "natneg", nil)
	clk := newClock()
	rt.Now = clk.Now
	r, _ := nattest.Relay(t, rt, ports, edit)
	return rt, r, clk
}

func lease(t *testing.T, rt *service.Runtime, r *relay.Relay, game string, a, b *nattest.NAT) ([2]netip.AddrPort, error) {
	t.Helper()
	rt.Mu.Lock()
	defer rt.Mu.Unlock()
	return r.Lease(relay.Pair{ID: "natneg:1", Game: game,
		Peers: [2][]netip.Addr{{a.Public}, {b.Public}}})
}

func TestConfigValidate(t *testing.T) {
	ok := relay.Config{Bind: netip.MustParseAddr("0.0.0.0"), Address: netip.MustParseAddr("192.0.2.10"),
		First: 23000, Last: 23199}
	require.NoError(t, ok.Validate())
	for name, c := range map[string]relay.Config{
		"wildcard address": {Bind: ok.Bind, Address: netip.MustParseAddr("0.0.0.0"), First: 23000, Last: 30701},
		"ipv6 address":     {Bind: ok.Bind, Address: netip.MustParseAddr("2001:db8::1"), First: 23000, Last: 30701},
		"privileged":       {Bind: ok.Bind, Address: ok.Address, First: 1000, Last: 1001},
		"one port":         {Bind: ok.Bind, Address: ok.Address, First: 23000, Last: 23000},
		"too many":         {Bind: ok.Bind, Address: ok.Address, First: 30000, Last: 30000 + relay.MaxPorts},
	} {
		require.Error(t, c.Validate(), name)
	}
}

func TestParseMode(t *testing.T) {
	for _, m := range []string{"relay", "adaptive", "direct"} {
		got, err := relay.ParseMode(m)
		require.NoError(t, err)
		require.EqualValues(t, m, got)
	}
	got, err := relay.ParseMode("")
	require.NoError(t, err)
	require.Equal(t, relay.ModeRelay, got, "relay is the default")
	_, err = relay.ParseMode("auto")
	require.Error(t, err)
}

// exchange has a and b send to their relay endpoints until each has the
// other's datagram, which must come from the endpoint it was given.
func exchange(t *testing.T, a, b *nattest.Console, toA, toB netip.AddrPort) {
	t.Helper()
	b.Send(toB, []byte("open"))
	a.Send(toA, []byte("from-a"))
	expect(t, b, toB, "from-a")
	b.Send(toB, []byte("from-b"))
	expect(t, a, toA, "from-b")
}

// expect waits for want from from, skipping other datagrams (held ones).
func expect(t *testing.T, c *nattest.Console, from netip.AddrPort, want string) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		got, err := c.ReceiveFrom(from, time.Until(deadline))
		require.NoError(t, err, "waiting for %q", want)
		if string(got) == want {
			return
		}
	}
}

// TestSymmetricPair: both NATs open a new port per destination and admit only
// endpoints they sent to; each peer reaches the other through its own port.
func TestSymmetricPair(t *testing.T) {
	rt, r, _ := setup(t, 4, nil)
	natA := nattest.New(t, "127.0.0.2", nattest.Symmetric, nattest.PortDependent)
	natB := nattest.New(t, "127.0.0.3", nattest.Symmetric, nattest.PortDependent)
	eps, err := lease(t, rt, r, "gmtest", natA, natB)
	require.NoError(t, err)
	require.NotEqual(t, eps[0], eps[1])
	a, b := natA.Console(), natB.Console()
	// eps[i] stands for peer i, so peer 0 (a) is told eps[1].
	exchange(t, a, b, eps[1], eps[0])
}

// TestHeldUntilRecipientSends: a datagram for a peer that has not yet sent
// to the relay waits, and goes out once that peer's NAT is open.
func TestHeldUntilRecipientSends(t *testing.T) {
	rt, r, _ := setup(t, 2, nil)
	natA := nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.PortDependent)
	natB := nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.PortDependent)
	eps, err := lease(t, rt, r, "", natA, natB)
	require.NoError(t, err)
	a, b := natA.Console(), natB.Console()
	a.Send(eps[1], []byte("early"))
	time.Sleep(50 * time.Millisecond)
	b.Send(eps[0], []byte("hello"))
	expect(t, b, eps[0], "early")
	expect(t, a, eps[1], "hello")
}

// TestSharedCarrierAddress: both peers behind one carrier-grade NAT address,
// even one that maps per destination, are told apart by relay port.
func TestSharedCarrierAddress(t *testing.T) {
	for name, mapping := range map[string]nattest.Mapping{"endpoint-independent": nattest.EndpointIndependent,
		"symmetric": nattest.Symmetric} {
		t.Run(name, func(t *testing.T) {
			rt, r, _ := setup(t, 2, nil)
			cgn := nattest.New(t, "127.0.0.4", mapping, nattest.PortDependent)
			eps, err := lease(t, rt, r, "", cgn, cgn)
			require.NoError(t, err)
			exchange(t, cgn.Console(), cgn.Console(), eps[1], eps[0])
		})
	}
}

func TestUnknownSourceDropped(t *testing.T) {
	rt, r, _ := setup(t, 2, nil)
	natA := nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open)
	natB := nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.Open)
	stranger := nattest.New(t, "127.0.0.5", nattest.EndpointIndependent, nattest.Open).Console()
	eps, err := lease(t, rt, r, "", natA, natB)
	require.NoError(t, err)
	b := natB.Console()
	b.Send(eps[0], []byte("open"))
	stranger.Send(eps[1], []byte("inject"))
	_, err = b.Receive(300 * time.Millisecond)
	require.ErrorIs(t, err, nattest.ErrTimeout)
	_, err = stranger.Receive(100 * time.Millisecond)
	require.ErrorIs(t, err, nattest.ErrTimeout)
}

func TestCapacity(t *testing.T) {
	rt, r, _ := setup(t, 3, nil)
	nat := nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open)
	_, err := lease(t, rt, r, "", nat, nat)
	require.NoError(t, err)
	_, err = lease(t, rt, r, "", nat, nat)
	require.ErrorIs(t, err, relay.ErrCapacity, "a pair needs two ports")
}

// TestLeaseExpiry: an unused lease ends after ConfirmTimeout and a used one
// after IdleTimeout; freed ports return to the pool after ReuseDelay.
func TestLeaseExpiry(t *testing.T) {
	rt, r, clk := setup(t, 2, func(c *relay.Config) {
		c.IdleTimeout, c.ConfirmTimeout = 20*time.Second, 10*time.Second
	})
	natA := nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.PortDependent)
	natB := nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.PortDependent)
	count := func() int {
		rt.Mu.Lock()
		defer rt.Mu.Unlock()
		return r.Leases()
	}

	_, err := lease(t, rt, r, "", natA, natB)
	require.NoError(t, err)
	clk.Advance(9 * time.Second)
	r.Tick()
	require.Equal(t, 1, count())
	clk.Advance(time.Second)
	r.Tick()
	require.Equal(t, 0, count(), "unused lease released")
	_, err = lease(t, rt, r, "", natA, natB)
	require.ErrorIs(t, err, relay.ErrCapacity, "released ports wait out the reuse delay")
	clk.Advance(relay.ReuseDelay)
	r.Tick()

	eps, err := lease(t, rt, r, "", natA, natB)
	require.NoError(t, err)
	a, b := natA.Console(), natB.Console()
	exchange(t, a, b, eps[1], eps[0])
	clk.Advance(19 * time.Second)
	r.Tick()
	require.Equal(t, 1, count())
	exchange(t, a, b, eps[1], eps[0])
	clk.Advance(19 * time.Second)
	r.Tick()
	require.Equal(t, 1, count(), "traffic keeps the lease")
	clk.Advance(time.Second)
	r.Tick()
	require.Equal(t, 0, count(), "idle lease released")

	b.Send(eps[0], []byte("late"))
	a.Send(eps[1], []byte("late"))
	_, err = b.Receive(300 * time.Millisecond)
	require.ErrorIs(t, err, nattest.ErrTimeout, "nothing forwarded after expiry")
}

func TestReport(t *testing.T) {
	rt, r, _ := setup(t, 4, nil)
	nat := nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open)
	_, err := lease(t, rt, r, "gmtest", nat, nat)
	require.NoError(t, err)
	rep := stats.NewReport()
	rt.Mu.Lock()
	r.Report(rep)
	rt.Mu.Unlock()
	assert.Equal(t, 2, rep.Title("gmtest", "Test", "PC").PlayersOnline)
}

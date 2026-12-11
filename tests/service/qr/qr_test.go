package qr_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gsmsalg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/qr"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

const secret = "HA6zkS" // gmtest

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type fixture struct {
	rt     *service.Runtime
	reg    *registry.Registry
	qr     *qr.Service
	addr   *net.UDPAddr
	clock  *clock
	events []registry.Event
}

type countries map[string]string

func (c countries) Country(ip netip.Addr) string { return c[ip.String()] }

func start(t *testing.T, deps qr.Deps, opts qr.Options) *fixture {
	t.Helper()
	f := &fixture{rt: servicetest.Runtime(t, "master", nil), clock: &clock{now: time.Unix(1_800_000_000, 0)}}
	f.rt.Now = f.clock.Now
	f.reg = registry.New(f.rt)
	f.qr = qr.New(f.rt, f.reg, deps, opts)
	f.reg.Subscribe(func(ev registry.Event) { f.events = append(f.events, ev) })
	conn := servicetest.ServeUDP(t, f.rt, "qr", f.qr.Handle)
	f.addr = conn.LocalAddr().(*net.UDPAddr)
	return f
}

func (f *fixture) locked(fn func()) {
	f.rt.Mu.Lock()
	defer f.rt.Mu.Unlock()
	fn()
}

func game(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

func send(t *testing.T, c *net.UDPConn, to *net.UDPAddr, b []byte) {
	t.Helper()
	_, err := c.WriteToUDP(b, to)
	require.NoError(t, err)
}

func recv(t *testing.T, c *net.UDPConn) []byte {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 2048)
	n, _, err := c.ReadFromUDP(buf)
	require.NoError(t, err)
	return buf[:n]
}

func silent(t *testing.T, c *net.UDPConn) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	buf := make([]byte, 2048)
	n, _, err := c.ReadFromUDP(buf)
	assert.Error(t, err, "unexpected datagram %q", buf[:n])
}

var key = []byte{0x11, 0x22, 0x33, 0x44}

func pkt(typ byte, body ...[]byte) []byte {
	out := append([]byte{typ}, key...)
	for _, b := range body {
		out = append(out, b...)
	}
	return out
}

func nts(s ...string) []byte {
	var b []byte
	for _, x := range s {
		b = append(append(b, x...), 0)
	}
	return b
}

func heartbeatBody(statechanged string, extra ...string) []byte {
	kv := []string{"localport", "6500", "gamename", "gmtest", "hostname", "alpha", "numplayers", "2",
		"maxplayers", "8", "mapname", "dm1", "gametype", "ctf", "gamemode", "openplaying",
		"statechanged", statechanged}
	kv = append(kv, extra...)
	body := nts(kv...)
	body = append(body, 0)
	body = append(body, 0, 2)
	body = append(body, nts("player_", "score_", "")...)
	body = append(body, nts("bob", "10", "eve", "")...)
	body = append(body, 0, 0)
	return body
}

// register runs a QR2 heartbeat and challenge exchange.
func register(t *testing.T, f *fixture, g *net.UDPConn) string {
	t.Helper()
	send(t, g, f.addr, pkt(0x03, heartbeatBody("3")))
	reply := recv(t, g)
	require.Equal(t, append([]byte{0xfe, 0xfd, 0x01}, key...), reply[:7])
	challenge := string(bytes.TrimSuffix(reply[7:], []byte{0}))
	require.Len(t, challenge, 20)
	port := g.LocalAddr().(*net.UDPAddr).Port
	assert.Equal(t, fmt.Sprintf("7F000001%04X", port), challenge[8:])
	send(t, g, f.addr, pkt(0x01, nts(gsmsalg.Response(challenge, secret, 0))))
	assert.Equal(t, append([]byte{0xfe, 0xfd, 0x0a}, key...), recv(t, g))
	return challenge
}

func TestQR2Registration(t *testing.T) {
	f := start(t, qr.Deps{Country: countries{"127.0.0.1": "ZZ"}}, qr.Options{})
	g := game(t)
	gaddr := netip.MustParseAddrPort(g.LocalAddr().String())

	send(t, g, f.addr, pkt(0x09, nts("gmtest")))
	assert.Equal(t, []byte{0xfe, 0xfd, 0x09, 0, 0, 0, 0}, recv(t, g))
	send(t, g, f.addr, pkt(0x09, nts("unavailable")))
	assert.Equal(t, []byte{0xfe, 0xfd, 0x09, 0, 0, 0, 1}, recv(t, g))

	register(t, f, g)
	f.locked(func() {
		srv := f.reg.ByAddr(gaddr)
		require.NotNil(t, srv)
		assert.False(t, srv.Deleted)
		assert.Equal(t, "gmtest:1:", srv.Key)
		assert.Equal(t, "alpha", srv.Keys["hostname"])
		assert.Equal(t, "ZZ", srv.Country)
		require.Len(t, srv.Players, 2)
		assert.Equal(t, map[string]string{"player_": "bob", "score_": "10"}, srv.Players[0])
		require.Len(t, f.events, 1)
		assert.Equal(t, registry.NewServer, f.events[0].Kind)

		r := stats.NewReport()
		f.qr.Report(r)
		title := r.Title("gmtest", "TEST", "pc")
		require.Len(t, title.Lobbies, 1)
		l := title.Lobbies[0]
		assert.Equal(t, stats.Playing, l.State)
		assert.Equal(t, 2, l.Players)
		assert.Equal(t, 8, *l.MaxPlayers)
		assert.Equal(t, "dm1", *l.Map)
		assert.Equal(t, "ctf", *l.GameType)
	})

	// A later heartbeat replaces the keys and rows and is an update.
	send(t, g, f.addr, pkt(0x03, nts("gamename", "gmtest", "hostname", "beta", "statechanged", "1", ""), []byte{0, 0}))
	silent(t, g)
	f.locked(func() {
		srv := f.reg.ByAddr(gaddr)
		assert.Equal(t, "beta", srv.Keys["hostname"])
		assert.NotContains(t, srv.Keys, "mapname")
		assert.Empty(t, srv.Players)
		assert.Equal(t, registry.UpdateServer, f.events[len(f.events)-1].Kind)
	})

	send(t, g, f.addr, pkt(0x08))
	ka := recv(t, g)
	require.Len(t, ka, 11)
	assert.Equal(t, uint32(1_800_000_000), binary.LittleEndian.Uint32(ka[7:]))

	// statechanged 2: the server exits.
	send(t, g, f.addr, pkt(0x03, nts("statechanged", "2", ""), []byte{0, 0}))
	silent(t, g)
	f.locked(func() {
		assert.True(t, f.reg.ByAddr(gaddr).Deleted)
		assert.Equal(t, registry.DeleteServer, f.events[len(f.events)-1].Kind)
	})
}

func TestQR2Errors(t *testing.T) {
	f := start(t, qr.Deps{}, qr.Options{})
	g := game(t)
	send(t, g, f.addr, pkt(0x03, nts("hostname", "x", ""), []byte{0, 0}))
	assert.Equal(t, append(append([]byte{0xfe, 0xfd, 0x04}, key...), append([]byte{1}, nts("No gamename supplied")...)...), recv(t, g))
	send(t, g, f.addr, pkt(0x03, nts("gamename", "nosuchgame", ""), []byte{0, 0}))
	assert.Contains(t, string(recv(t, g)), "No such gamename")
	send(t, g, f.addr, pkt(0x01, nts("whatever")))
	assert.Contains(t, string(recv(t, g)), "Server not registered")

	send(t, g, f.addr, pkt(0x03, heartbeatBody("3")))
	recv(t, g)
	send(t, g, f.addr, pkt(0x01, nts("wrong")))
	assert.Contains(t, string(recv(t, g)), "Invalid challenge response")
	f.locked(func() { assert.Empty(t, f.events, "an unvalidated server is not announced") })
	send(t, g, f.addr, []byte{0x08, 1, 2})
	silent(t, g)
}

func TestQR2ExpiryAndPurge(t *testing.T) {
	f := start(t, qr.Deps{}, qr.Options{})
	g := game(t)
	register(t, f, g)
	gaddr := netip.MustParseAddrPort(g.LocalAddr().String())
	f.clock.Add(419 * time.Second)
	f.locked(func() {
		f.qr.Expire()
		assert.False(t, f.reg.ByAddr(gaddr).Deleted)
	})
	f.clock.Add(time.Second)
	f.locked(func() {
		f.qr.Expire()
		assert.True(t, f.reg.ByAddr(gaddr).Deleted)
		assert.Equal(t, registry.DeleteServer, f.events[len(f.events)-1].Kind)
		f.qr.Purge()
		assert.NotNil(t, f.reg.ByAddr(gaddr))
	})
	// A heartbeat after expiry registers again under the same ID.
	send(t, g, f.addr, pkt(0x03, heartbeatBody("1")))
	recv(t, g)
	f.locked(func() { assert.Equal(t, 1, f.reg.ByAddr(gaddr).ID) })
	f.clock.Add(600 * time.Second)
	f.locked(func() {
		f.qr.Purge()
		assert.Nil(t, f.reg.ByAddr(gaddr))
		assert.Zero(t, f.reg.Len())
	})
}

func TestClientMessages(t *testing.T) {
	f := start(t, qr.Deps{}, qr.Options{MessageResend: time.Millisecond})
	g := game(t)
	register(t, f, g)
	gaddr := netip.MustParseAddrPort(g.LocalAddr().String())
	from := netip.MustParseAddrPort("203.0.113.5:1234")

	require.True(t, f.qr.ClientMessage(from, gaddr, []byte("natneg")))
	msg := recv(t, g)
	require.Equal(t, append([]byte{0xfe, 0xfd, 0x06}, key...), msg[:7])
	assert.Equal(t, "natneg", string(msg[11:]))
	send(t, g, f.addr, pkt(0x07, msg[7:11]))
	silent(t, g)
	f.locked(func() { assert.Zero(t, f.qr.PendingMessages()) })

	// Unacknowledged messages are resent three times, then dropped.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.qr.Run(ctx)
	require.True(t, f.qr.ClientMessage(from, gaddr, []byte("again")))
	first := recv(t, g)
	for range 3 {
		f.clock.Add(time.Second)
		assert.Equal(t, first, recv(t, g))
	}
	assert.Eventually(t, func() bool {
		f.rt.Mu.Lock()
		defer f.rt.Mu.Unlock()
		return f.qr.PendingMessages() == 0
	}, 3*time.Second, 50*time.Millisecond)
	assert.False(t, f.qr.ClientMessage(from, netip.MustParseAddrPort("192.0.2.9:1"), []byte("x")))
}

func TestProber(t *testing.T) {
	f := start(t, qr.Deps{}, qr.Options{})
	probeConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.qr.ServeProber(ctx, probeConn, nil)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	time.Sleep(50 * time.Millisecond) // ServeProber installs its socket

	g := game(t)
	register(t, f, g)
	g.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 64)
	n, from, err := g.ReadFromUDP(buf)
	require.NoError(t, err)
	assert.Equal(t, []byte{0xfe, 0xfd, 0, 0, 0, 0, 0, 0xff, 0, 0, 0}, buf[:n])
	assert.Equal(t, probeConn.LocalAddr().String(), from.String())
	send(t, g, from, []byte{0, 0, 0, 0, 0, 0, 'x'})
	gaddr := netip.MustParseAddrPort(g.LocalAddr().String())
	assert.Eventually(t, func() bool {
		f.rt.Mu.Lock()
		defer f.rt.Mu.Unlock()
		srv := f.reg.ByAddr(gaddr)
		return srv.AllowUnsolicitedUDP && srv.ICMPAddress == gaddr.String()
	}, 3*time.Second, 20*time.Millisecond)
}

func TestQR1Registration(t *testing.T) {
	f := start(t, qr.Deps{}, qr.Options{})
	hb, query := game(t), game(t)
	qport := query.LocalAddr().(*net.UDPAddr).Port
	qaddr := netip.MustParseAddrPort(query.LocalAddr().String())

	send(t, hb, f.addr, []byte(fmt.Sprintf(`\heartbeat\%d\gamename\gmtest`, qport)))
	secure := string(recv(t, query))
	require.True(t, strings.HasPrefix(secure, `\secure\`), secure)
	challenge := strings.TrimPrefix(secure, `\secure\`)
	require.Len(t, challenge, 8)
	assert.Equal(t, secure, string(recv(t, hb)), "sent to both ports")

	send(t, query, f.addr, []byte(`\validate\`+gsmsalg.Response(challenge, secret, 0)+`\final\`))
	assert.Equal(t, `\status\`, string(recv(t, query)))
	f.locked(func() {
		srv := f.reg.ByAddr(qaddr)
		require.NotNil(t, srv)
		assert.False(t, srv.Deleted)
		assert.Empty(t, f.events, "QR1 announces at the first status reply")
	})

	// Validating again gets no reply.
	send(t, query, f.addr, []byte(`\validate\`+gsmsalg.Response(challenge, secret, 0)))
	silent(t, query)

	send(t, query, f.addr, []byte(`\gamename\gmtest\hostname\beta\numplayers\1\player_0\bob\ping_0\40\final\\queryid\1.1`))
	silent(t, query)
	f.locked(func() {
		srv := f.reg.ByAddr(qaddr)
		assert.Equal(t, "beta", srv.Keys["hostname"])
		assert.NotContains(t, srv.Keys, "queryid")
		require.Len(t, srv.Players, 1)
		assert.Equal(t, map[string]string{"player": "bob", "ping": "40"}, srv.Players[0])
		require.Len(t, f.events, 1)
		assert.Equal(t, registry.NewServer, f.events[0].Kind)
	})

	send(t, query, f.addr, []byte(`\echo\abc`))
	assert.Equal(t, `\echo\abc`, string(recv(t, query)))

	// A heartbeat from a listed server asks for its status again.
	send(t, hb, f.addr, []byte(fmt.Sprintf(`\heartbeat\%d\gamename\gmtest`, qport)))
	assert.Equal(t, `\status\`, string(recv(t, query)))
	assert.Equal(t, `\status\`, string(recv(t, hb)))

	// Unknown games get no \error\ reply.
	other := game(t)
	send(t, other, f.addr, []byte(`\heartbeat\0\gamename\nosuchgame`))
	silent(t, other)
}

// A game that heartbeats again before answering the challenge (Black Hawk
// Down did, in production) gets the same challenge, and its late answer
// registers the server instead of drawing "Invalid challenge response".
func TestQR2RepeatedHeartbeatKeepsChallenge(t *testing.T) {
	f := start(t, qr.Deps{}, qr.Options{})
	g := game(t)
	send(t, g, f.addr, pkt(0x03, heartbeatBody("3")))
	first := recv(t, g)
	require.Equal(t, append([]byte{0xfe, 0xfd, 0x01}, key...), first[:7])
	send(t, g, f.addr, pkt(0x03, heartbeatBody("3")))
	second := recv(t, g)
	require.Equal(t, first, second, "the unanswered challenge is resent")
	challenge := string(bytes.TrimSuffix(first[7:], []byte{0}))
	send(t, g, f.addr, pkt(0x01, nts(gsmsalg.Response(challenge, secret, 0))))
	assert.Equal(t, append([]byte{0xfe, 0xfd, 0x0a}, key...), recv(t, g))

	// Once registered, an exit and a new registration get a fresh challenge.
	send(t, g, f.addr, pkt(0x03, nts("statechanged", "2", ""), []byte{0, 0}))
	send(t, g, f.addr, pkt(0x03, heartbeatBody("3")))
	third := recv(t, g)
	require.NotEqual(t, first, third)
}

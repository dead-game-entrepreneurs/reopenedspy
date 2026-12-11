package utmaster_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/ut2003"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/ut2004"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/unreal"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/utmaster"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

const challenge = "111111111"

type master struct {
	rt   *service.Runtime
	svc  *utmaster.Service
	addr string
}

func start(t *testing.T, deps utmaster.Deps, opts utmaster.Options) *master {
	t.Helper()
	rt := servicetest.Runtime(t, "utmaster", nil)
	if opts.Clients == nil {
		opts.Clients = append(ut2004.Clients(), ut2003.Clients()...)
	}
	svc := utmaster.New(rt, deps, opts)
	return &master{rt: rt, svc: svc, addr: servicetest.ServeTCP(t, rt, svc.Protocol())}
}

// lobbies reads the stats report for one gamename under the runtime lock.
func (m *master) lobbies(gamename string) []stats.Lobby {
	m.rt.Mu.Lock()
	defer m.rt.Mu.Unlock()
	r := stats.NewReport()
	m.svc.Report(r)
	return r.Title(gamename, "", "").Lobbies
}

func (m *master) waitServers(t *testing.T, gamename string, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return len(m.lobbies(gamename)) == n }, 3*time.Second, 5*time.Millisecond)
}

type peer struct {
	t *testing.T
	c net.Conn
	r *bufio.Reader
}

func (m *master) dial(t *testing.T) *peer {
	t.Helper()
	c := servicetest.Dial(t, "tcp", m.addr)
	p := &peer{t: t, c: c, r: bufio.NewReader(c)}
	assert.Equal(t, []byte{0x0b, 0, 0, 0, 0x0a, '1', '1', '1', '1', '1', '1', '1', '1', '1', 0}, p.raw(15),
		"challenge frame")
	return p
}

func (p *peer) raw(n int) []byte {
	p.t.Helper()
	b := make([]byte, n)
	_, err := io.ReadFull(p.r, b)
	require.NoError(p.t, err)
	return b
}

func (p *peer) send(w *unreal.Writer) {
	p.t.Helper()
	_, err := p.c.Write(w.Frame())
	require.NoError(p.t, err)
}

func (p *peer) recv() *unreal.Reader {
	p.t.Helper()
	body, err := unreal.ReadFrame(p.r, 1<<20)
	require.NoError(p.t, err)
	return unreal.NewReader(body)
}

func (p *peer) closed() {
	p.t.Helper()
	_, err := p.r.ReadByte()
	require.True(p.t, errors.Is(err, io.EOF), "connection closed, got %v", err)
}

func hello(name string, version uint32, server bool, statsID uint32) *unreal.Writer {
	w := new(unreal.Writer).String(unreal.CDKeyHash("SYNTHETIC-KEY")).
		String(unreal.CDKeyResponse("SYNTHETIC-KEY", challenge)).String(name).Uint32(version)
	if version >= 3000 || !server {
		w.Byte(4)
	} else {
		w.Uint32(0).Byte(0)
	}
	w.String("int")
	if version >= 3000 {
		if server {
			w.Uint32(statsID).Byte(0)
		} else {
			w.Uint32(0x0400).Uint32(0x10de).Uint32(2400).Byte(1)
		}
	}
	return w
}

// approved logs a game client in and leaves it ready for a request.
func (m *master) client(t *testing.T, name string, version uint32) *peer {
	p := m.dial(t)
	p.send(hello(name, version, false, 0))
	r := p.recv()
	assert.Equal(t, "APPROVED", r.String(false))
	if version >= 3000 {
		assert.Equal(t, uint32(3), r.Uint32())
		p.send(new(unreal.Writer).Raw(make([]byte, 34)))
		assert.Equal(t, "VERIFIED", p.recv().String(false))
	}
	assert.Zero(t, r.Remaining())
	return p
}

// server logs a game server in, answers the detected-ports message and
// returns it ready for heartbeats.
func (m *master) server(t *testing.T, name string, version, statsID uint32) *peer {
	p := m.dial(t)
	p.send(hello(name, version, true, statsID))
	r := p.recv()
	assert.Equal(t, "APPROVED", r.String(false))
	assert.Zero(t, r.Remaining())
	p.send(new(unreal.Writer).Uint32(0).Uint32(1))
	ports := p.recv()
	assert.Equal(t, byte(1), ports.Byte())
	if version >= 3000 {
		assert.Equal(t, []uint32{120, 7778, 7777, 7787}, []uint32{ports.Uint32(), ports.Uint32(), ports.Uint32(), ports.Uint32()})
	} else {
		assert.Equal(t, byte(0), ports.Byte())
		assert.Equal(t, uint32(7777), ports.Uint32())
	}
	assert.Zero(t, ports.Remaining())
	return p
}

type heartbeat struct {
	port                   uint32
	hostname, level, group string
	players, maxPlayers    uint32
	bot                    string
	rules                  [][2]string
	playerEntries          int
}

func (h heartbeat) frame(version uint32) *unreal.Writer {
	w := new(unreal.Writer).Byte(1).CompactInt(1).String("192.0.2.10").Uint32(0).String("192.0.2.1").
		Uint32(h.port).Uint32(0).String(h.hostname).String(h.level).String(h.group).
		Uint32(h.players).Uint32(h.maxPlayers).Uint32(0)
	if version >= 3000 {
		w.Uint32(0).String(h.bot)
	}
	w.CompactInt(len(h.rules))
	for _, kv := range h.rules {
		w.String(kv[0]).String(kv[1])
	}
	w.CompactInt(h.playerEntries)
	for i := range h.playerEntries {
		w.Uint32(uint32(i)).String("Synthetic").Uint32(50).Uint32(10).Uint32(0)
	}
	return w
}

type listed struct {
	ip                     [4]byte
	port, queryPort        uint16
	hostname, level, group string
	players, maxPlayers    byte
	flags                  uint32
	bot                    string
}

func (p *peer) list(version uint32, filters ...[3]string) []listed {
	p.t.Helper()
	w := new(unreal.Writer).Byte(0).Byte(byte(len(filters)))
	for _, f := range filters {
		w.String(f[0]).String(f[1]).Byte(f[2][0] - '0')
	}
	p.send(w)
	head := p.recv()
	n := head.Uint32()
	assert.Equal(p.t, byte(1), head.Byte())
	var out []listed
	for range n {
		r := p.recv()
		var l listed
		copy(l.ip[:], []byte{r.Byte(), r.Byte(), r.Byte(), r.Byte()})
		l.port, l.queryPort = r.Uint16(), r.Uint16()
		l.hostname, l.level, l.group = r.String(false), r.String(false), r.String(false)
		l.players, l.maxPlayers = r.Byte(), r.Byte()
		if version >= 3000 {
			l.flags = r.Uint32()
			l.bot = r.String(false)
		} else if version != 2226 {
			l.flags = uint32(r.Byte())
		}
		assert.Zero(p.t, r.Remaining())
		out = append(out, l)
	}
	p.closed()
	return out
}

func TestUT2004ServerRegistersAndIsListed(t *testing.T) {
	m := start(t, utmaster.Deps{}, utmaster.Options{})
	srv := m.server(t, "UT2K4SERVER", 3369, 0)

	srv.send(new(unreal.Writer).Byte(4).Uint32(0))
	matchID := srv.recv()
	assert.Equal(t, byte(3), matchID.Byte())
	assert.Equal(t, uint32(1234), matchID.Uint32(), "default stats ID")
	pkgs := srv.recv()
	assert.Equal(t, byte(4), pkgs.Byte())
	require.Equal(t, 930, pkgs.CompactInt())
	assert.Equal(t, "E7AD533941110F9BCE29158574338918", pkgs.String(false))
	assert.Equal(t, "c2a5ecdb629c3cdabf453895d80e639c", pkgs.String(false))
	assert.Equal(t, uint32(48), pkgs.Uint32())

	srv.send(heartbeat{port: 7777, hostname: "Synthetic \x1b\x01\x02\x03Server", level: "DM-Rankin",
		group: "xDeathMatch", players: 2, maxPlayers: 16, bot: "Skilled", playerEntries: 2,
		rules: [][2]string{{"GamePassword", "True"}, {"GameStats", "True"}, {"ServerMode", "non-dedicated"},
			{"mutator", "MutInstaGib"}, {"mutator", "MutUTClassic"}}}.frame(3369))
	m.waitServers(t, "ut2004", 1)

	got := m.client(t, "UT2K4CLIENT", 3369).list(3369)
	require.Len(t, got, 1)
	assert.Equal(t, listed{ip: [4]byte{127, 0, 0, 1}, port: 7777, queryPort: 7778, hostname: "Synthetic Server",
		level: "DM-Rankin", group: "xDeathMatch", players: 2, maxPlayers: 16,
		flags: 1<<0 | 1<<1 | 1<<2 | 1<<3 | 1<<4 | 1<<5 | 1<<6, bot: "Skilled"}, got[0])

	// A newer packages version gets only the match ID; disconnecting removes the server.
	srv.send(new(unreal.Writer).Byte(4).Uint32(48))
	assert.Equal(t, byte(3), srv.recv().Byte())
	srv.c.Close()
	m.waitServers(t, "ut2004", 0)
	assert.Empty(t, m.client(t, "UT2K4CLIENT", 3369).list(3369))
}

func TestStatsIDFromServer(t *testing.T) {
	m := start(t, utmaster.Deps{}, utmaster.Options{})
	srv := m.server(t, "UT2K4SERVER", 3369, 42)
	srv.send(new(unreal.Writer).Byte(4).Uint32(48))
	r := srv.recv()
	assert.Equal(t, []any{byte(3), uint32(42)}, []any{r.Byte(), r.Uint32()})

	// 0xFFFFFFFF suppresses the match-ID message; a heartbeat then proves nothing else was sent.
	quiet := m.server(t, "UT2K4SERVER", 3369, 0xffffffff)
	quiet.send(new(unreal.Writer).Byte(4).Uint32(48))
	quiet.send(heartbeat{port: 7800, maxPlayers: 8}.frame(3369))
	m.waitServers(t, "ut2004", 1)
	quiet.c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	_, err := quiet.r.ReadByte()
	var ne net.Error
	require.ErrorAs(t, err, &ne)
	assert.True(t, ne.Timeout())
}

func TestUT2003(t *testing.T) {
	m := start(t, utmaster.Deps{}, utmaster.Options{})
	srv := m.server(t, "SERVER", 2225, 0)
	srv.send(new(unreal.Writer).Byte(4).Uint32(0))
	assert.Equal(t, byte(3), srv.recv().Byte())
	srv.send(heartbeat{port: 7790, hostname: "Old", level: "DM-Antalus", group: "xDeathMatch", players: 1,
		maxPlayers: 10, rules: [][2]string{{"GamePassword", "True"}, {"mutator", "MutInstaGib"}}}.frame(2225))
	m.waitServers(t, "ut2", 1)

	got := m.client(t, "CLIENT", 2225).list(2225)
	require.Len(t, got, 1)
	assert.Equal(t, uint32(1<<6|1<<4|1<<2), got[0].flags, "password, latest build, instagib")
	assert.Equal(t, "DM-Antalus", got[0].level)
	assert.Empty(t, m.client(t, "UT2K4CLIENT", 3369).list(3369), "lists are per game")

	c := m.client(t, "CLIENT", 2225)
	c.send(new(unreal.Writer).Byte(1))
	r := c.recv()
	assert.Equal(t, ut2003.DefaultMOTD, r.String(false))
	assert.Zero(t, r.Remaining(), "UT2003 MOTD has no status")
	c.closed()
}

func TestMOTD(t *testing.T) {
	m := start(t, utmaster.Deps{}, utmaster.Options{})
	c := m.client(t, "UT2K4CLIENT", 3369)
	c.send(new(unreal.Writer).Byte(1))
	r := c.recv()
	assert.Equal(t, ut2004.DefaultMOTD, r.String(false))
	assert.Equal(t, uint32(0), r.Uint32())
	c.closed()

	o := start(t, utmaster.Deps{}, utmaster.Options{MOTD: "Operator news"})
	c = o.client(t, "UT2K4CLIENT", 3369)
	c.send(new(unreal.Writer).Byte(1))
	assert.Equal(t, "Operator news", c.recv().String(false))
}

func TestCommunityData(t *testing.T) {
	m := start(t, utmaster.Deps{}, utmaster.Options{CommunityMOTD: "Community"})
	c := m.client(t, "UT2K4CLIENT", 3369)
	c.send(new(unreal.Writer).Byte(3).Uint32(0))
	r := c.recv()
	assert.Equal(t, byte(0), r.Byte())
	assert.Equal(t, "Community", r.String(false))
	r = c.recv()
	for i, want := range []string{"QoL Patches", "", "http://github.com/aldehir/ut2004-patches"} {
		assert.Equal(t, byte(1), r.Byte())
		assert.Equal(t, uint32(i), r.Uint32())
		assert.Equal(t, uint32(1), r.Uint32())
		if s := r.String(false); want != "" {
			assert.Equal(t, want, s)
		}
	}
	assert.Zero(t, r.Remaining())
	assert.Equal(t, []byte{2}, []byte{c.recv().Byte()})
	c.closed()

	c = m.client(t, "UT2K4CLIENT", 3369)
	c.send(new(unreal.Writer).Byte(3).Uint32(1))
	c.recv()
	end := c.recv()
	assert.Equal(t, byte(2), end.Byte(), "up-to-date client gets no entries")
	c.closed()
}

func TestRejections(t *testing.T) {
	m := start(t, utmaster.Deps{}, utmaster.Options{})
	p := m.dial(t)
	p.send(hello("NOTAGAME", 3369, false, 0))
	r := p.recv()
	assert.Equal(t, "DENIED", r.String(false))
	assert.Zero(t, r.Remaining())
	p.closed()

	c := m.client(t, "UT2K4CLIENT", 3369)
	c.send(new(unreal.Writer).Byte(2))
	c.closed()

	s := m.server(t, "UT2K4SERVER", 3369, 0)
	s.send(new(unreal.Writer).Byte(0))
	s.closed()
}

func TestFilters(t *testing.T) {
	m := start(t, utmaster.Deps{}, utmaster.Options{})
	a := m.server(t, "UT2K4SERVER", 3369, 0)
	a.send(heartbeat{port: 7777, hostname: "A", group: "xDeathMatch", maxPlayers: 16,
		rules: [][2]string{{"MinPlayers", "4"}}}.frame(3369))
	b := m.server(t, "UT2K4SERVER", 3369, 0)
	b.send(heartbeat{port: 7787, hostname: "B", group: "xCTFGame", players: 5, maxPlayers: 5,
		rules: [][2]string{{"mutator", "MutInstaGib"}}}.frame(3369))
	m.waitServers(t, "ut2004", 2)

	names := func(filters ...[3]string) []string {
		var out []string
		for _, l := range m.client(t, "UT2K4CLIENT", 3369).list(3369, filters...) {
			out = append(out, l.hostname)
		}
		return out
	}
	assert.Equal(t, []string{"A", "B"}, names())
	assert.Equal(t, []string{"B"}, names([3]string{"gametype", "xctfgame", "0"}), "case-insensitive equals")
	assert.Equal(t, []string{"A"}, names([3]string{"gametype", "xCTFGame", "1"}))
	assert.Equal(t, []string{"B"}, names([3]string{"currentplayers", "0", "4"}))
	assert.Equal(t, []string{"A"}, names([3]string{"freespace", "0", "4"}))
	assert.Equal(t, []string{"B"}, names([3]string{"nobots", "true", "0"}), "A has MinPlayers")
	assert.Equal(t, []string{"A", "B"}, names([3]string{"password", "false", "0"}))
	assert.Equal(t, []string{"A", "B"}, names([3]string{"unknownkey", "x", "0"}), "missing keys match")
	assert.Equal(t, []string{"A", "B"}, names([3]string{"mutator", "MutInstaGib", "0"}), "no mutator key upstream")
	assert.Equal(t, []string{"B"}, names([3]string{"nomutators", "true", "0"}), "upstream nomutators quirk")
	assert.Empty(t, names([3]string{"gametype", "xCTFGame", "6"}), "QT_Disabled matches nothing")
}

type event struct {
	listing utmaster.Listing
	created bool
	removed bool
}

type recorder struct {
	mu     sync.Mutex
	events []event
}

func (r *recorder) ServerUpdated(l utmaster.Listing, created bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event{listing: l, created: created})
}

func (r *recorder) ServerRemoved(l utmaster.Listing) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event{listing: l, removed: true})
}

func (r *recorder) snapshot() []event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]event(nil), r.events...)
}

func TestPublisherAndReport(t *testing.T) {
	rec := &recorder{}
	m := start(t, utmaster.Deps{Publisher: rec}, utmaster.Options{})
	srv := m.server(t, "UT2K4SERVER", 3369, 0)
	hb := heartbeat{port: 7777, hostname: "Synthetic", level: "DM-Rankin", group: "xDeathMatch", players: 3,
		maxPlayers: 8, bot: "Novice", rules: [][2]string{{"GameStats", "True"}, {"mutator", "MutInstaGib"}}}
	srv.send(hb.frame(3369))
	srv.send(hb.frame(3369))
	require.Eventually(t, func() bool { return len(rec.snapshot()) == 2 }, 3*time.Second, 5*time.Millisecond)

	ev := rec.snapshot()
	assert.True(t, ev[0].created)
	assert.False(t, ev[1].created)
	l := ev[0].listing
	assert.Equal(t, "ut2004:1:", l.Key)
	assert.Equal(t, "ut2004", l.Gamename)
	assert.Equal(t, 837, l.GameID)
	assert.Equal(t, uint16(7777), l.Addr.Port())
	assert.Equal(t, []string{"MutInstaGib"}, l.Mutators)
	for k, v := range map[string]string{"hostname": "Synthetic", "mapname": "DM-Rankin", "gametype": "xDeathMatch",
		"numplayers": "3", "maxplayers": "8", "currentplayers": "3", "freespace": "1", "nomutators": "false",
		"standard": "true", "nobots": "true", "stats": "True", "password": "False", "transloc": "False",
		"category": "Novice", "ServerVersion": "3369", "gamename": "ut2004"} {
		assert.Equal(t, v, l.Keys[k], k)
	}

	lobbies := m.lobbies("ut2004")
	require.Len(t, lobbies, 1)
	lb := lobbies[0]
	assert.Equal(t, "ut1", lb.ID)
	assert.Equal(t, stats.Playing, lb.State)
	assert.Equal(t, 3, lb.Players)
	assert.Equal(t, 8, *lb.MaxPlayers)
	assert.Equal(t, "xDeathMatch", *lb.GameType)
	assert.Equal(t, "DM-Rankin", *lb.Map)
	assert.Equal(t, true, lb.Attributes["game_stats"])
	assert.Equal(t, 3369, lb.Attributes["server_version"])

	srv.c.Close()
	require.Eventually(t, func() bool { return len(rec.snapshot()) == 3 }, 3*time.Second, 5*time.Millisecond)
	assert.True(t, rec.snapshot()[2].removed)
}

func TestExpiry(t *testing.T) {
	var offset atomic.Int64
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := start(t, utmaster.Deps{}, utmaster.Options{SweepInterval: 5 * time.Millisecond, IdleTimeout: time.Minute})
	m.rt.Mu.Lock()
	m.rt.Now = func() time.Time { return base.Add(time.Duration(offset.Load())) }
	m.rt.Mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); m.svc.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	srv := m.server(t, "UT2K4SERVER", 3369, 0)
	srv.send(heartbeat{port: 7777, maxPlayers: 8}.frame(3369))
	m.waitServers(t, "ut2004", 1)
	offset.Store(int64(499 * time.Second))
	time.Sleep(30 * time.Millisecond)
	assert.Len(t, m.lobbies("ut2004"), 1)
	offset.Store(int64(500 * time.Second))
	m.waitServers(t, "ut2004", 0)
}

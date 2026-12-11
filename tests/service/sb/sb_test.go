package sb_test

import (
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/enctypex"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/sb"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

const secret = "HA6zkS" // gmtest

type messages struct {
	from, to netip.AddrPort
	data     []byte
}

func (m *messages) SendClientMessage(from, to netip.AddrPort, data []byte) bool {
	m.from, m.to, m.data = from, to, data
	return true
}

type fixture struct {
	rt   *service.Runtime
	reg  *registry.Registry
	svc  *sb.Service
	msgs *messages
	v1   string
	v2   string
}

func start(t *testing.T, opts sb.Options) *fixture {
	t.Helper()
	f := &fixture{rt: servicetest.Runtime(t, "master", nil), msgs: &messages{}}
	f.reg = registry.New(f.rt)
	f.svc = sb.New(f.rt, f.reg, sb.Deps{Messages: f.msgs}, opts)
	f.v1 = servicetest.ServeTCP(t, f.rt, f.svc.V1())
	f.v2 = servicetest.ServeTCP(t, f.rt, f.svc.V2())
	return f
}

func (f *fixture) game(t *testing.T, name string) *catalog.Game {
	g, ok := f.rt.Catalog.ByName(name)
	require.True(t, ok)
	return g
}

// add registers a listed server directly in the registry.
func (f *fixture) add(t *testing.T, id int, addr string, keys map[string]string, publish bool) *registry.Server {
	t.Helper()
	f.rt.Mu.Lock()
	defer f.rt.Mu.Unlock()
	ap := netip.MustParseAddrPort(addr)
	srv := f.reg.Ensure("gmtest:" + string(rune('0'+id)) + ":")
	srv.ID, srv.Game, srv.Addr, srv.From, srv.Keys = id, f.game(t, "gmtest"), ap, ap, keys
	srv.LastHeartbeat = time.Now()
	f.reg.SetAddr(ap, srv.Key)
	if publish {
		f.reg.Publish(registry.NewServer, srv)
	}
	return srv
}

// client is an SB version 2 client that decrypts what it reads.
type client struct {
	t      *testing.T
	conn   net.Conn
	chal   [8]byte
	cipher enctypex.Cipher
	keyed  bool
}

func dialV2(t *testing.T, addr string) *client {
	c := &client{t: t, conn: servicetest.Dial(t, "tcp", addr)}
	copy(c.chal[:], "ABCDEFGH")
	return c
}

func (c *client) write(b []byte) {
	c.t.Helper()
	msg := binary.BigEndian.AppendUint16(nil, uint16(len(b)+2))
	_, err := c.conn.Write(append(msg, b...))
	require.NoError(c.t, err)
}

func listRequest(forName, fromName string, chal [8]byte, filter, fields string, options uint32, extra ...byte) []byte {
	b := []byte{0, 1, 3, 0, 0, 0, 0}
	b = append(append(b, forName...), 0)
	b = append(append(b, fromName...), 0)
	b = append(b, chal[:]...)
	b = append(append(b, filter...), 0)
	b = append(append(b, fields...), 0)
	b = binary.BigEndian.AppendUint32(b, options)
	return append(b, extra...)
}

func (c *client) raw(n int) []byte {
	c.t.Helper()
	b := make([]byte, n)
	c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err := io.ReadFull(c.conn, b)
	require.NoError(c.t, err)
	return b
}

// read reads n decrypted bytes, taking the crypt header first.
func (c *client) read(n int) []byte {
	c.t.Helper()
	if !c.keyed {
		h := c.raw(1)
		require.Equal(c.t, byte(10^0xEC), h[0])
		cc := c.raw(10)
		require.Equal(c.t, byte(25^0xEA), c.raw(1)[0])
		sc := c.raw(25)
		assert.Zero(c.t, cc[1]&0x80, "gmtest does not use the query challenge")
		key := enctypex.ListKey(c.chal, secret, sc)
		c.cipher.Init(key[:])
		c.keyed = true
	}
	b := c.raw(n)
	c.cipher.Decrypt(b)
	return b
}

func (c *client) byte() byte { return c.read(1)[0] }

func (c *client) str() string {
	var b []byte
	for {
		x := c.byte()
		if x == 0 {
			return string(b)
		}
		b = append(b, x)
	}
}

// message reads one length-prefixed server message.
func (c *client) message() []byte {
	n := binary.BigEndian.Uint16(c.read(2))
	return c.read(int(n) - 2)
}

type listed struct {
	flags byte
	ip    [4]byte
	port  uint16
	extra []byte
	keys  []string
}

// list reads a list response with nfields requested fields.
func (c *client) list(t *testing.T) (header []byte, fields []string, servers []listed) {
	header = c.read(6)
	n := int(c.byte())
	for range n {
		assert.Equal(t, byte(0), c.byte(), "fields are strings")
		fields = append(fields, c.str())
	}
	assert.Equal(t, byte(0), c.byte(), "no popular values")
	for {
		var s listed
		s.flags = c.byte()
		copy(s.ip[:], c.read(4))
		if s.flags == 0 && s.ip == [4]byte{255, 255, 255, 255} {
			return
		}
		if s.flags&16 != 0 {
			s.port = binary.BigEndian.Uint16(c.read(2))
		}
		if s.flags&2 != 0 {
			s.extra = append(s.extra, c.read(4)...)
		}
		if s.flags&32 != 0 {
			s.extra = append(s.extra, c.read(2)...)
		}
		if s.flags&8 != 0 {
			s.extra = append(s.extra, c.read(4)...)
		}
		if s.flags&64 != 0 {
			for range fields {
				require.Equal(t, byte(0xff), c.byte())
				s.keys = append(s.keys, c.str())
			}
		}
		servers = append(servers, s)
	}
}

func TestV2ServerList(t *testing.T) {
	f := start(t, sb.Options{})
	f.add(t, 1, "192.0.2.10:6500", map[string]string{"hostname": "alpha", "numplayers": "3", "natneg": "1"}, false)
	f.add(t, 2, "192.0.2.11:7777", map[string]string{"hostname": "beta", "numplayers": "0",
		"localip0": "198.51.100.7", "localport": "7000"}, false)
	srv3 := f.add(t, 3, "192.0.2.12:6500", map[string]string{"hostname": "gamma", "numplayers": "1"}, false)
	f.rt.Mu.Lock()
	srv3.AllowUnsolicitedUDP = true
	srv3.ICMPAddress = "192.0.2.12:6500"
	f.rt.Mu.Unlock()

	c := dialV2(t, f.v2)
	c.write(listRequest("gmtest", "gmtest", c.chal, "", `\hostname\numplayers`, 0))
	header, fields, servers := c.list(t)
	assert.Equal(t, []byte{127, 0, 0, 1, 0x19, 0x64}, header, "requester IP and query port 6500")
	assert.Equal(t, []string{"hostname", "numplayers"}, fields)
	require.Len(t, servers, 3)
	assert.Equal(t, listed{flags: 64 | 4, ip: [4]byte{192, 0, 2, 10}, keys: []string{"alpha", "3"}}, servers[0])
	assert.Equal(t, listed{flags: 64 | 16 | 2 | 32, ip: [4]byte{192, 0, 2, 11}, port: 7777,
		extra: []byte{198, 51, 100, 7, 0x1b, 0x58}, keys: []string{"beta", "0"}}, servers[1])
	// Directly reachable servers come without keys; the prober's "ip:port"
	// ICMP address reads as 255.255.255.255, as upstream's inet_addr did.
	assert.Equal(t, listed{flags: 1 | 8, ip: [4]byte{192, 0, 2, 12}, extra: []byte{255, 255, 255, 255}}, servers[2])

	// Filtered, limited request on the same connection.
	c.write(listRequest("gmtest", "gmtest", c.chal, "numplayers > 0", `\hostname`, 128, 0, 0, 0, 1))
	_, _, servers = c.list(t)
	require.Len(t, servers, 1)
	assert.Equal(t, []string{"alpha"}, servers[0].keys)
}

// A probed server that supports NAT negotiation is listed for it with
// PreferNatNeg: a probe from the master's network says little (docs/services/sb.md).
func TestV2PreferNatNeg(t *testing.T) {
	for _, prefer := range []bool{false, true} {
		f := start(t, sb.Options{PreferNatNeg: prefer})
		for i, natneg := range []string{"1", "0"} {
			srv := f.add(t, i+1, "192.0.2.2"+strconv.Itoa(i)+":6500", map[string]string{"hostname": "h", "natneg": natneg}, false)
			f.rt.Mu.Lock()
			srv.AllowUnsolicitedUDP = true
			f.rt.Mu.Unlock()
		}
		c := dialV2(t, f.v2)
		c.write(listRequest("gmtest", "gmtest", c.chal, "", `\hostname`, 0))
		_, _, servers := c.list(t)
		require.Len(t, servers, 2)
		if prefer {
			assert.Equal(t, byte(64|4), servers[0].flags, "negotiate, with keys")
		} else {
			assert.Equal(t, byte(1), servers[0].flags, "directly reachable, without keys")
		}
		assert.Equal(t, byte(1), servers[1].flags, "a server without natneg stays direct")
	}
}

func TestV2PushUpdatesAndInfo(t *testing.T) {
	f := start(t, sb.Options{})
	c := dialV2(t, f.v2)
	c.write(listRequest("gmtest", "gmtest", c.chal, "hostname like 'push%'", `\hostname`, 4))
	_, _, servers := c.list(t)
	assert.Empty(t, servers)

	f.add(t, 1, "192.0.2.20:6500", map[string]string{"hostname": "other"}, true)
	srv := f.add(t, 2, "192.0.2.21:6500", map[string]string{"hostname": "push me"}, true)
	msg := c.message()
	// Pushes never knew the game's query port, so the port is always sent.
	assert.Equal(t, append([]byte{2, 64 | 16, 192, 0, 2, 21, 0x19, 0x64}, "push me\x00"...), msg)

	f.rt.Mu.Lock()
	srv.Deleted = true
	f.reg.Publish(registry.DeleteServer, srv)
	f.rt.Mu.Unlock()
	assert.Equal(t, []byte{4, 192, 0, 2, 21, 0x19, 0x64}, c.message())

	f.rt.Mu.Lock()
	srv.Deleted = false
	srv.Country = "ZZ"
	srv.Players = []map[string]string{{"player_": "bob"}, {}, {"player_": "hidden"}}
	srv.Teams = []map[string]string{{"team_t": "red"}}
	f.rt.Mu.Unlock()
	c.write(append([]byte{1, 192, 0, 2, 21}, 0x19, 0x64))
	want := []byte{2, 128 | 16, 192, 0, 2, 21, 0x19, 0x64}
	for _, s := range []string{"backend_id", "gmtest:2:", "country", "ZZ", "hostname", "push me",
		"player_0", "bob", "team_t0", "red"} {
		want = append(append(want, s...), 0)
	}
	assert.Equal(t, append(want, 0), c.message())

	c.write(append([]byte{2, 192, 0, 2, 21, 0x19, 0x64}, "natneg"...))
	assert.Eventually(t, func() bool {
		f.rt.Mu.Lock()
		defer f.rt.Mu.Unlock()
		return string(f.msgs.data) == "natneg"
	}, 2*time.Second, 10*time.Millisecond)
	assert.Equal(t, "192.0.2.21:6500", f.msgs.to.String())
}

func TestV2Groups(t *testing.T) {
	f := start(t, sb.Options{})
	f.add(t, 1, "192.0.2.30:6500", map[string]string{"groupid": "3"}, false)
	c := dialV2(t, f.v2)
	c.write(listRequest("gmtest", "gmtest", c.chal, "", `\hostname\numservers\test`, 32))
	_, fields, groups := c.list(t)
	assert.Equal(t, []string{"hostname", "numservers", "test"}, fields)
	require.GreaterOrEqual(t, len(groups), 4)
	byID := map[uint32][]string{}
	for _, g := range groups {
		assert.Equal(t, byte(64), g.flags)
		byID[binary.BigEndian.Uint32(g.ip[:])] = g.keys
	}
	assert.Equal(t, []string{"Experts", "1", "2"}, byID[3])
	assert.Equal(t, []string{"Newbies", "0", "1"}, byID[2])
	// Groups come in the byte order of "gamename:groupid:".
	assert.Equal(t, uint32(1369), binary.BigEndian.Uint32(groups[0].ip[:]))
}

func TestV2NoServerListAndKeepalive(t *testing.T) {
	f := start(t, sb.Options{Keepalive: 300 * time.Millisecond})
	c := dialV2(t, f.v2)
	c.write(listRequest("gmtest", "gmtest", c.chal, "", "", 2|8, 203, 0, 113, 9))
	assert.Equal(t, []byte{203, 0, 113, 9, 0x19, 0x64}, c.read(6))
	assert.Equal(t, []byte{3, 3}, c.message())
	c.write([]byte{3, 3})
}

func TestV2Errors(t *testing.T) {
	f := start(t, sb.Options{})
	for _, tc := range []struct{ for_, from, want string }{
		{"gmtest", "nosuchgame", "Invalid source gamename"},
		{"nosuchgame", "gmtest", "Invalid target gamename"},
		{"gmtest", "", "No from gamename"},
	} {
		c := dialV2(t, f.v2)
		c.write(listRequest(tc.for_, tc.from, c.chal, "", "", 0))
		c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		got, err := io.ReadAll(c.conn)
		require.NoError(t, err)
		assert.Equal(t, tc.want, string(got))
	}
	c := dialV2(t, f.v2)
	_, err := c.conn.Write([]byte{0xff, 0xff})
	require.NoError(t, err)
	c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	got, _ := io.ReadAll(c.conn)
	assert.Empty(t, got, "oversized messages close the connection")
}

func TestV2PlaintextBeforeGameKnown(t *testing.T) {
	f := start(t, sb.Options{})
	f.add(t, 1, "192.0.2.40:6500", map[string]string{"hostname": "x"}, false)
	c := dialV2(t, f.v2)
	c.write(append([]byte{1, 192, 0, 2, 40}, 0x19, 0x64))
	// Upstream's zeroed cipher state leaves data unchanged.
	b := c.raw(4)
	assert.Equal(t, []byte{2, 128 | 16}, b[2:4])
}

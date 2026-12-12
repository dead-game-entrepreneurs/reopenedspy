package gstats_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	proto "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/gstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

// gmtest is catalog game 0.
const (
	gameName  = "gmtest"
	gameID    = 0
	secretKey = "HA6zkS"
)

type account struct {
	gstats.Profile
	password string
}

// fakeAccounts implements gstats.Accounts over a fixed profile list.
type fakeAccounts struct {
	profiles map[int]account
	tokens   map[string]int
	nextID   int
}

func newAccounts() *fakeAccounts {
	return &fakeAccounts{profiles: map[int]account{
		100: {gstats.Profile{ID: 100, UserID: 10, Nick: "Ana"}, "pass-ana"},
		101: {gstats.Profile{ID: 101, UserID: 11, Nick: "Bo"}, "pass-bo"},
		900: {gstats.Profile{ID: 900, UserID: 90, Nick: "Fallback"}, "x"},
	}, tokens: map[string]int{"token-ana": 100}, nextID: 200}
}

func (f *fakeAccounts) Profile(_ context.Context, id int) (gstats.Profile, error) {
	a, ok := f.profiles[id]
	if !ok {
		return gstats.Profile{}, storage.ErrNotFound
	}
	return a.Profile, nil
}

func (f *fakeAccounts) AuthProfile(_ context.Context, id int, challenge, response string) (gstats.Profile, error) {
	a, ok := f.profiles[id]
	if !ok {
		return gstats.Profile{}, gstats.ErrNoSuchProfile
	}
	if proto.MD5Hex(a.password+challenge) != response {
		return gstats.Profile{}, gstats.ErrBadCredentials
	}
	return a.Profile, nil
}

func (f *fakeAccounts) AuthToken(_ context.Context, token, challenge, response string) (gstats.Profile, error) {
	id, ok := f.tokens[token]
	if !ok || proto.MD5Hex("sig-"+token+challenge) != response {
		return gstats.Profile{}, gstats.ErrBadCredentials
	}
	return f.profiles[id].Profile, nil
}

func (f *fakeAccounts) UserProfile(_ context.Context, userID int, nick string) (gstats.Profile, error) {
	for _, a := range f.profiles {
		if a.UserID == userID && a.Nick == nick {
			return a.Profile, nil
		}
	}
	f.nextID++
	p := gstats.Profile{ID: f.nextID, UserID: userID, Nick: nick}
	f.profiles[p.ID] = account{Profile: p}
	return p, nil
}

type processor chan storage.GameSnapshot

func (p processor) SnapshotCompleted(_ context.Context, s storage.GameSnapshot) { p <- s }

type harness struct {
	rt    *service.Runtime
	svc   *gstats.Service
	store *storage.Memory
	acc   *fakeAccounts
	proc  processor
	addr  string
}

func setup(t *testing.T, opts gstats.Options) *harness {
	h := &harness{store: storage.NewMemory(), acc: newAccounts(), proc: make(processor, 4)}
	h.rt = servicetest.Runtime(t, "gstats", h.store)
	h.svc = gstats.New(h.rt, gstats.Deps{Accounts: h.acc, Store: h.store, Processor: h.proc}, opts)
	h.addr = servicetest.ServeTCP(t, h.rt, h.svc)
	return h
}

type client struct {
	t         *testing.T
	conn      net.Conn
	r         *bufio.Reader
	challenge string
	sesskey   int32
}

func (h *harness) dial(t *testing.T) *client {
	c := &client{t: t, conn: servicetest.Dial(t, "tcp", h.addr)}
	c.r = bufio.NewReader(c.conn)
	m := c.recv()
	require.Equal(t, "lc", m.Command())
	require.Equal(t, "1", m.Value("lc"))
	require.Equal(t, "1", m.Value("id"))
	c.challenge = m.Value("challenge")
	require.Len(t, c.challenge, 10)
	return c
}

func (c *client) send(msg string) {
	_, err := c.conn.Write(proto.Encode([]byte(msg)))
	require.NoError(c.t, err)
}

func (c *client) recv() kv.Message {
	b, err := proto.ReadMessage(c.r, proto.MaxMessage)
	require.NoError(c.t, err)
	return proto.Parse(b)
}

func (c *client) closed() {
	c.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err := c.r.ReadByte()
	require.Error(c.t, err)
}

// login authenticates the game and returns the session key.
func (c *client) login() {
	c.send(`\auth\\gamename\` + gameName + `\response\` + proto.Response(c.challenge, secretKey) + `\port\0\id\1`)
	m := c.recv()
	require.Equal(c.t, "2", m.Value("lc"))
	require.Equal(c.t, "0", m.Value("proof"))
	require.Equal(c.t, "1", m.Value("id"))
	sk, err := strconv.Atoi(m.Value("sesskey"))
	require.NoError(c.t, err)
	require.Positive(c.t, sk)
	c.sesskey = int32(sk)
}

func (c *client) authPID(pid int, password string, lid int) kv.Message {
	c.send(`\authp\\pid\` + strconv.Itoa(pid) + `\resp\` + proto.Proof(password, c.sesskey) + `\lid\` + strconv.Itoa(lid))
	return c.recv()
}

func pair(k, v string) kv.Pair { return kv.Pair{Key: k, Value: v} }

func requireError(t *testing.T, m kv.Message, code string) {
	require.Equal(t, "error", m.Command())
	require.Equal(t, code, m.Value("err"))
	require.Equal(t, "1", m.Value("fatal"))
	require.NotEmpty(t, m.Value("errmsg"))
}

func TestGameAuth(t *testing.T) {
	h := setup(t, gstats.Options{})
	c := h.dial(t)
	c.login()

	bad := h.dial(t)
	bad.send(`\auth\\gamename\` + gameName + `\response\00000000000000000000000000000000\port\0\id\1`)
	m := bad.recv()
	requireError(t, m, "7")
	require.Equal(t, "The server has closed the connection.", m.Value("errmsg"))
	bad.closed()

	unknown := h.dial(t)
	unknown.send(`\auth\\gamename\no-such-game\response\x\id\1`)
	requireError(t, unknown.recv(), "7")
	unknown.closed()

	parse := h.dial(t)
	parse.send(`\auth\\response\x\id\1`)
	requireError(t, parse.recv(), "1")
	parse.closed()
}

func TestProfileAuthentication(t *testing.T) {
	h := setup(t, gstats.Options{})
	c := h.dial(t)
	c.login()

	m := c.authPID(100, "wrong", 1)
	require.Equal(t, "-1", m.Value("pauthr"))
	require.Equal(t, "The password provided was incorrect.", m.Value("errmsg"))
	require.Equal(t, "1", m.Value("lid"))

	m = c.authPID(555, "x", 2)
	require.Equal(t, "-1", m.Value("pauthr"))
	require.Equal(t, "The profile provided was incorrect.", m.Value("errmsg"))

	m = c.authPID(100, "pass-ana", 3)
	require.Equal(t, []kv.Pair{pair("pauthr", "100"), pair("lid", "3")}, m.Pairs)

	c.send(`\authp\\authtoken\token-ana\resp\` + proto.Proof("sig-token-ana", c.sesskey) + `\lid\4`)
	m = c.recv()
	require.Equal(t, "100", m.Value("pauthr"))
	require.Equal(t, "4", m.Value("lid"))

	c.send(`\authp\\lid\5`)
	requireError(t, c.recv(), "1")
	c.closed()
}

func TestPersistData(t *testing.T) {
	h := setup(t, gstats.Options{})
	c := h.dial(t)
	c.login()

	// setpd is ignored until a profile is known; the next reply is getpd's.
	c.send("\\setpd\\\\pid\\100\\ptype\\3\\dindex\\0\\kv\\0\\lid\\7\\length\\1\\data\\x")
	c.send(`\getpd\\pid\100\ptype\3\dindex\0\lid\8`)
	m := c.recv()
	require.Equal(t, []kv.Pair{pair("getpdr", "1"), pair("lid", "8"), pair("pid", "100"), pair("length", "0"), pair("data", "")}, m.Pairs)

	require.Equal(t, "100", c.authPID(100, "pass-ana", 1).Value("pauthr"))
	blob := "bin\\ary\x00\xff"
	c.send(`\setpd\\pid\100\ptype\1\dindex\2\kv\0\lid\9\length\` + strconv.Itoa(len(blob)) + `\data\` + blob)
	m = c.recv()
	require.Equal(t, "1", m.Value("setpdr"))
	require.Equal(t, "9", m.Value("lid"))
	require.Equal(t, "100", m.Value("pid"))
	mod := m.Value("mod")
	require.NotEqual(t, "0", mod)

	c.send(`\getpd\\pid\100\ptype\1\dindex\2\lid\10`)
	m = c.recv()
	require.Equal(t, "1", m.Value("getpdr"))
	require.Equal(t, mod, m.Value("mod"))
	require.Equal(t, strconv.Itoa(len(blob)), m.Value("length"))
	require.Equal(t, blob, m.Value("data"))

	// GetPersistData's own frame: an empty \keys\ still reads the blob.
	c.send(`\getpd\\pid\100\ptype\1\dindex\2\keys\\lid\20`)
	m = c.recv()
	require.Equal(t, "20", m.Value("lid"))
	require.Equal(t, blob, m.Value("data"), "an empty key list reads a blob slot")

	// Modified since a later time: no data.
	c.send(`\getpd\\pid\100\ptype\1\dindex\2\lid\11\mod\` + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
	m = c.recv()
	require.Equal(t, "1", m.Value("getpdr"))
	require.Equal(t, "0", m.Value("length"))
	require.False(t, m.Has("mod"))

	// Keyed values, with a trailing NUL as the SDK sends.
	kvs := "\\rank\\7\\name\\Ana\\rank\\9\x00"
	c.send(`\setpd\\pid\100\ptype\3\dindex\0\kv\1\lid\12\length\` + strconv.Itoa(len(kvs)) + `\data\` + kvs)
	require.Equal(t, "1", c.recv().Value("setpdr"))
	c.send("\\getpd\\\\pid\\100\\ptype\\3\\dindex\\0\\keys\\\x01name\x01rank\x01none\\lid\\13")
	m = c.recv()
	require.Equal(t, "1", m.Value("getpdr"))
	require.NotEmpty(t, m.Value("mod"))
	require.Equal(t, "\x01name\x01Ana\x01rank\x017", m.Value("data"))
	c.send("\\getpd\\\\pid\\100\\ptype\\3\\dindex\\0\\keys\\\\lid\\14")
	require.Equal(t, "\x01name\x01Ana\x01rank\x017", c.recv().Value("data"), "an empty key list reads every key")

	// Keyed values written after the blob in the same slot: an empty key list
	// with mod after the blob reads the blob as unchanged, not the keyed values.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	c.send(`\setpd\\pid\100\ptype\1\dindex\2\kv\1\lid\30\length\` + strconv.Itoa(len(kvs)) + `\data\` + kvs)
	later := c.recv().Value("mod")
	require.Greater(t, later, mod)
	c.send(`\getpd\\pid\100\ptype\1\dindex\2\keys\\lid\31\mod\` + later)
	m = c.recv()
	require.Equal(t, "31", m.Value("lid"))
	require.Equal(t, "0", m.Value("length"), "the blob is unchanged since mod")

	// Read-only types cannot be set; unknown profiles fail the read.
	c.send(`\getpd\\pid\777\ptype\3\dindex\0\lid\15`)
	require.Equal(t, "0", c.recv().Value("getpdr"))
	c.send(`\setpd\\pid\100\ptype\2\dindex\0\kv\0\lid\16\length\1\data\x`)
	requireError(t, c.recv(), "2")
	c.closed()
}

func TestPrivateDataNeedsProof(t *testing.T) {
	h := setup(t, gstats.Options{})
	c := h.dial(t)
	c.login()
	require.Equal(t, "100", c.authPID(100, "pass-ana", 1).Value("pauthr"))
	c.send(`\getpd\\pid\101\ptype\0\dindex\0\lid\2`)
	m := c.recv()
	requireError(t, m, "2")
	require.Equal(t, "The request cannot be processed because user has not logged in. ", m.Value("errmsg"))
	c.closed()
}

func TestCDKeyLogin(t *testing.T) {
	ctx := context.Background()
	h := setup(t, gstats.Options{})
	const key = "SYNTH-KEY-0001"
	require.NoError(t, h.store.AssociateCDKey(ctx, gameID, key, 100))
	hash := storage.CDKeyHash(key)

	c := h.dial(t)
	c.login()
	c.send(`\getpid\\nick\Ana\keyhash\` + hash + `\lid\1`)
	require.Equal(t, []kv.Pair{pair("getpidr", "100"), pair("lid", "1")}, c.recv().Pairs)

	c.send(`\getpid\\nick\Ana\keyhash\00000000000000000000000000000000\lid\2`)
	m := c.recv()
	require.Equal(t, "-1", m.Value("getpidr"))
	require.Equal(t, "The cdkey is invalid. ", m.Value("errmsg"))

	// A new nick on the owner's user gets a new profile.
	c.send(`\authp\\nick\Ana2\keyhash\` + hash + `\resp\` + proto.Proof(key, c.sesskey) + `\lid\3`)
	m = c.recv()
	require.Equal(t, "201", m.Value("pauthr"))

	c.send(`\authp\\nick\Ana\keyhash\` + hash + `\resp\` + proto.Proof("wrong", c.sesskey) + `\lid\4`)
	m = c.recv()
	require.Equal(t, "-1", m.Value("pauthr"))
	require.Equal(t, "The password provided was incorrect.", m.Value("errmsg"))

	c.send(`\getpid\\nick\Ana\lid\5`)
	requireError(t, c.recv(), "1")
}

// A profile made current by getpid is not proved, so snapshots record none.
func TestSnapshotRecordsOnlyAProvedProfile(t *testing.T) {
	ctx := context.Background()
	h := setup(t, gstats.Options{})
	const key = "SYNTH-KEY-0002"
	require.NoError(t, h.store.AssociateCDKey(ctx, gameID, key, 100))
	c := h.dial(t)
	c.login()
	c.send(`\getpid\\nick\Ana\keyhash\` + storage.CDKeyHash(key) + `\lid\1`)
	require.Equal(t, "100", c.recv().Value("getpidr"))
	c.send(`\newgame\\sesskey\1`)
	c.send("\\updgame\\\\sesskey\\1\\done\\1\\gamedata\\\x01pi\x01100")
	require.Zero(t, (<-h.proc).ProfileID, "looked up, not proved")

	require.Equal(t, "100", c.authPID(100, "pass-ana", 2).Value("pauthr"))
	c.send(`\newgame\\sesskey\2`)
	c.send("\\updgame\\\\sesskey\\2\\done\\1\\gamedata\\\x01pi\x01100")
	require.Equal(t, 100, (<-h.proc).ProfileID, "proved with authp")
}

func TestCDKeyFallbackProfile(t *testing.T) {
	h := setup(t, gstats.Options{CDKeyFallbackProfile: 900})
	c := h.dial(t)
	c.login()
	c.send(`\authp\\nick\Nobody\keyhash\00000000000000000000000000000000\resp\x\lid\1`)
	require.Equal(t, "900", c.recv().Value("pauthr"))
}

func TestGameSnapshots(t *testing.T) {
	ctx := context.Background()
	h := setup(t, gstats.Options{})
	c := h.dial(t)
	c.login()
	require.Equal(t, "100", c.authPID(100, "pass-ana", 1).Value("pauthr"))

	// An update before its newgame waits for it.
	c.send("\\updgame\\\\sesskey\\5\\done\\0\\gamedata\\\x01map\x01dm1")
	c.send(`\newgame\\sesskey\5`)
	c.send("\\updgame\\\\sesskey\\5\\done\\1\\gamedata\\\x01score_0\x0112\x01player_0\x01Ana")
	snap := <-h.proc
	require.Equal(t, gameID, snap.GameID)
	require.Equal(t, 100, snap.ProfileID)
	require.Equal(t, proto.SessionChallenge(c.sesskey), snap.Challenge, "the challenge the SDK's GetChallenge gives the game")
	require.Equal(t, "127.0.0.1", net.ParseIP(hostOf(snap.IP)).String())
	require.Len(t, snap.Updates, 2)
	require.Equal(t, map[string]string{"map": "dm1"}, snap.Updates[0].Data)
	require.False(t, snap.Updates[0].Completed)
	require.Equal(t, map[string]string{"score_0": "12", "player_0": "Ana"}, snap.Updates[1].Data)
	require.True(t, snap.Updates[1].Completed)

	stored, err := h.store.GameSnapshot(ctx, snap.ID)
	require.NoError(t, err)
	require.Equal(t, snap.Updates, stored.Updates)
}

// The SDK's frames (Black Hawk Down, gstats.c NewGame/SendGameSnapShot):
// connid is the server's session key for every game, sesskey a per-game counter.
func TestSDKGameSnapshotFrames(t *testing.T) {
	h := setup(t, gstats.Options{})
	c := h.dial(t)
	c.login()
	for i, score := range []string{"7", "9"} {
		sk := strconv.Itoa(1765000000 + i)
		c.send(`\newgame\\connid\123456\sesskey\` + sk)
		c.send("\\updgame\\\\sesskey\\" + sk + "\\done\\1\\gamedata\\\x01gametype\x01CTF\x01pid_0\x01100\x01m16_k_0\x01" + score)
		snap := <-h.proc
		require.Len(t, snap.Updates, 1, "round %d", i)
		require.Equal(t, map[string]string{"gametype": "CTF", "pid_0": "100", "m16_k_0": score}, snap.Updates[0].Data)
	}
}

func hostOf(addr string) string {
	host, _, _ := net.SplitHostPort(addr)
	return host
}

func TestTooManyWaitingUpdates(t *testing.T) {
	h := setup(t, gstats.Options{})
	c := h.dial(t)
	c.login()
	for i := range 11 {
		c.send(`\updgame\\sesskey\` + strconv.Itoa(i) + `\done\0\gamedata\`)
	}
	requireError(t, c.recv(), "3")
	c.closed()
}

func TestReportAndKeepAlive(t *testing.T) {
	h := setup(t, gstats.Options{KeepAlive: 100 * time.Millisecond})
	a := h.dial(t)
	a.login()
	require.Equal(t, "100", a.authPID(100, "pass-ana", 1).Value("pauthr"))
	b := h.dial(t)
	b.login()
	h.dial(t) // not game-authenticated: not counted

	r := stats.NewReport()
	h.rt.Mu.Lock()
	h.svc.Report(r)
	h.rt.Mu.Unlock()
	require.Equal(t, 2, r.Title(gameName, "Test", "pc").PlayersOnline)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.svc.Run(ctx) }()
	require.Equal(t, "ka", a.recv().Command())
	cancel()
	require.True(t, errors.Is(<-done, context.Canceled))
}

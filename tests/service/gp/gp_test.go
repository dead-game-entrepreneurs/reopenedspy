package gp_test

import (
	"bufio"
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gpwire "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

type cdkeys struct{ keys map[int64]string }

func (c *cdkeys) AssociateCDKey(_ context.Context, gameID int, profileID int64, key string) error {
	switch {
	case key == "BAD":
		return gp.ErrCDKeyInvalid
	case c.keys[profileID] != "":
		return gp.ErrCDKeyAlreadySet
	}
	c.keys[profileID] = key
	return nil
}

type env struct {
	t     *testing.T
	addr  string
	acc   *accounts.Service
	store *storage.Memory
	svc   *gp.Service
	keys  *cdkeys
	rt    *service.Runtime
}

func setup(t *testing.T, opts gp.Options, aopts accounts.Options) *env {
	t.Helper()
	store := storage.NewMemory()
	rt := servicetest.Runtime(t, "presence", store)
	acc, err := accounts.New(store, servicetest.Logger(), aopts)
	require.NoError(t, err)
	keys := &cdkeys{keys: map[int64]string{}}
	svc := gp.New(rt, gp.Deps{Accounts: acc, Lists: store, CDKeys: keys}, opts)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go svc.Run(ctx)
	return &env{t: t, addr: servicetest.ServeTCP(t, rt, svc), acc: acc, store: store, svc: svc, keys: keys, rt: rt}
}

func (e *env) register(email, nick, uniquenick string, ns int) storage.Profile {
	_, p, err := e.acc.Register(context.Background(), accounts.Registration{Email: email, Password: "secret1",
		Nick: nick, Uniquenick: uniquenick, NamespaceID: ns})
	require.NoError(e.t, err)
	return p
}

type client struct {
	t         *testing.T
	c         net.Conn
	r         *bufio.Reader
	challenge string
}

func (e *env) dial() *client {
	c := servicetest.Dial(e.t, "tcp", e.addr)
	cl := &client{t: e.t, c: c, r: bufio.NewReader(c)}
	m := cl.read()
	require.Equal(e.t, "lc", m.Command())
	require.Equal(e.t, "1", m.Value("lc"))
	require.Equal(e.t, "1", m.Value("id"))
	cl.challenge = m.Value("challenge")
	require.Len(e.t, cl.challenge, 10)
	return cl
}

func (c *client) send(msg string) {
	c.t.Helper()
	_, err := c.c.Write([]byte(msg + `\final\`))
	require.NoError(c.t, err)
}

func (c *client) read() kv.Message {
	c.t.Helper()
	m, err := gpwire.ReadMessage(c.r)
	require.NoError(c.t, err)
	return m
}

func (c *client) readRaw() string {
	c.t.Helper()
	s, err := c.r.ReadString('\\')
	for err == nil && !strings.HasSuffix(s, `\final\`) {
		var more string
		more, err = c.r.ReadString('\\')
		s += more
	}
	require.NoError(c.t, err)
	return strings.TrimSuffix(s, `\final\`)
}

func (c *client) closed() {
	c.t.Helper()
	c.c.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err := c.r.ReadByte()
	require.Error(c.t, err)
}

// login signs in with nick@email and checks the server's proof.
func (c *client) login(nick, email string, extra string) kv.Message {
	c.t.Helper()
	pw := gpwire.MD5Hex("secret1")
	user := nick + "@" + email
	resp := gpwire.Proof(pw, user, "clientchal", c.challenge)
	c.send(`\login\\challenge\clientchal\user\` + user + `\response\` + resp + `\namespaceid\1\port\6500\id\1` + extra)
	m := c.read()
	require.Equal(c.t, "lc", m.Command(), m)
	require.Equal(c.t, "2", m.Value("lc"))
	require.Equal(c.t, "1", m.Value("sesskey"))
	require.Equal(c.t, gpwire.Proof(pw, user, c.challenge, "clientchal"), m.Value("proof"))
	return m
}

func TestLoginErrors(t *testing.T) {
	e := setup(t, gp.Options{}, accounts.Options{})
	e.register("aria@mail", "aria", "AriaU", 1)
	for _, tc := range []struct {
		user, password string
		code           int
	}{
		{"aria@aria@mail", "wrong", 260},
		{"aria@nobody@mail", "secret1", 259},
		{"ghost@aria@mail", "secret1", 261},
	} {
		c := e.dial()
		resp := gpwire.Proof(gpwire.MD5Hex(tc.password), tc.user, "cc", c.challenge)
		c.send(`\login\\challenge\cc\user\` + tc.user + `\response\` + resp + `\namespaceid\1\id\7`)
		m := c.read()
		require.Equal(t, "error", m.Command())
		require.Equal(t, strconv.Itoa(tc.code), m.Value("err"))
		require.True(t, m.Has("fatal"))
		require.Equal(t, "7", m.Value("id"))
		c.closed()
	}
	c := e.dial()
	c.send(`\login\\user\aria@aria@mail\response\x`)
	require.Equal(t, `\error\\err\1\fatal\\errmsg\Unexpected data was received from the server.`, c.readRaw())
	c = e.dial()
	c.send(`\login\\challenge\cc\response\x\id\2`)
	require.Equal(t, "263", c.read().Value("err"))

	c = e.dial()
	resp := gpwire.Proof(gpwire.MD5Hex("secret1"), "nope", "cc", c.challenge)
	c.send(`\login\\challenge\cc\uniquenick\nope\response\` + resp + `\namespaceid\1\id\3`)
	require.Equal(t, "265", c.read().Value("err"))
}

func TestLoginKinds(t *testing.T) {
	e := setup(t, gp.Options{}, accounts.Options{})
	p := e.register("aria@mail", "aria", "AriaU", 1)
	c := e.dial()
	m := c.login("aria", "aria@mail", "")
	require.Equal(t, strconv.FormatInt(p.ID, 10), m.Value("profileid"))
	require.Equal(t, strconv.FormatInt(p.UserID, 10), m.Value("userid"))
	require.Equal(t, "AriaU", m.Value("uniquenick"))
	lt := m.Value("lt")
	require.Len(t, lt, 24)

	c2 := e.dial()
	pw := gpwire.MD5Hex("secret1")
	c2.send(`\login\\challenge\cc\uniquenick\AriaU\response\` + gpwire.Proof(pw, "AriaU", "cc", c2.challenge) +
		`\namespaceid\1\id\4`)
	m = c2.read()
	require.Equal(t, "2", m.Value("lc"))
	require.Equal(t, gpwire.Proof(pw, "AriaU", c2.challenge, "cc"), m.Value("proof"))

	c3 := e.dial()
	long := gpwire.Proof(gpwire.MD5Hex(lt), lt, "cc", c3.challenge) + "GARBAGE"
	c3.send(`\login\\challenge\cc\lt\` + lt + `\response\` + long + `\id\5`)
	m = c3.read()
	require.Equal(t, "2", m.Value("lc"), "response cut to 32 characters as for UT3")
	require.Equal(t, strconv.FormatInt(p.ID, 10), m.Value("profileid"))

	token, challenge, err := e.acc.GenAuthTicket(context.Background(), p.ID, 0)
	require.NoError(t, err)
	c4 := e.dial()
	c4.send(`\login\\challenge\cc\authtoken\` + token + `\response\` +
		gpwire.Proof(gpwire.MD5Hex(challenge), token, "cc", c4.challenge) + `\id\6`)
	m = c4.read()
	require.Equal(t, "2", m.Value("lc"))
	require.Equal(t, gpwire.Proof(gpwire.MD5Hex(challenge), token, c4.challenge, "cc"), m.Value("proof"))
}

func TestNewUser(t *testing.T) {
	e := setup(t, gp.Options{}, accounts.Options{})
	game := servicetest.Catalog().Games()[0]
	c := e.dial()
	c.send(`\newuser\\email\aria@mail\nick\aria\passwordenc\` + gpwire.EncodePassword("secret1") +
		`\uniquenick\AriaU\namespaceid\1\gamename\` + game.Name + `\cdkey\KEY1\id\2`)
	m := c.read()
	require.Equal(t, "nur", m.Command())
	pid, _ := strconv.ParseInt(m.Value("profileid"), 10, 64)
	require.NotZero(t, pid)
	require.Equal(t, "2", m.Value("id"))
	require.Equal(t, "KEY1", e.keys.keys[pid])
	c.login("aria", "aria@mail", "")

	c2 := e.dial()
	c2.send(`\newuser\\email\aria@mail\nick\x\password\secret1\uniquenick\ariau\namespaceid\1\id\3`)
	m = c2.read()
	require.Equal(t, "516", m.Value("err"))
	require.Equal(t, strconv.FormatInt(pid, 10), m.Value("pid"))
	require.Equal(t, "3", m.Value("id"))
	c2.send(`\newuser\\email\aria@mail\nick\y\password\wrong\namespaceid\1\id\4`)
	require.Equal(t, "514", c2.read().Value("err"))
	c2.send(`\newuser\\email\b@mail\nick\b\password\x\uniquenick\#no\namespaceid\1\id\5`)
	require.Equal(t, "515", c2.read().Value("err"))
	c2.send(`\newuser\\nick\b\password\x`)
	require.Equal(t, "1", c2.read().Value("err"))

	c3 := e.dial()
	c3.send(`\newuser\\email\c@mail\nick\c\password\x\cdkey\K\gamename\nosuchgame\id\6`)
	require.Equal(t, "nur", c3.read().Command())
	require.Equal(t, `\error\\err\0\fatal\\errmsg\There was an unknown error. Cannot register CD Key - Invalid game supplied`,
		c3.readRaw())
	c3.closed()
}

// expectStatus reads a \bm\100 from pid and returns its text.
func expectStatus(t *testing.T, c *client, pid int64) string {
	t.Helper()
	m := c.read()
	require.Equal(t, "bm", m.Command(), m)
	require.Equal(t, "100", m.Value("bm"))
	require.Equal(t, strconv.FormatInt(pid, 10), m.Value("f"))
	return m.Value("msg")
}

func TestBuddies(t *testing.T) {
	e := setup(t, gp.Options{}, accounts.Options{})
	a := e.register("aria@mail", "aria", "", 1)
	b := e.register("brom@mail", "brom", "", 1)
	ca, cb := e.dial(), e.dial()
	ca.login("aria", "aria@mail", "")
	cb.login("brom", "brom@mail", "")
	as, bs := strconv.FormatInt(a.ID, 10), strconv.FormatInt(b.ID, 10)

	ca.send(`\addbuddy\\sesskey\1\newprofileid\` + bs + `\reason\let me in`)
	require.Equal(t, `\bm\2\f\`+as+`\msg\let me in|signed|d41d8cd98f00b204e9800998ecf8427e`, cb.readRaw())
	cb.send(`\authadd\\sesskey\1\fromprofileid\` + as)
	require.Equal(t, `\bm\4\f\`+bs+`\msg\I have authorized your request to add me to your list|signed|d41d8cd98f00b204e9800998ecf8427e`, ca.readRaw())
	require.Equal(t, "|s|0|ss|Offline", expectStatus(t, ca, b.ID))

	ca.send(`\addbuddy\\sesskey\1\newprofileid\` + bs)
	require.Equal(t, "1539", ca.read().Value("err"))

	cb.send(`\status\1\sesskey\1\statstring\Online\locstring\lobby`)
	require.Equal(t, "|s|1|ss|Online|ls|lobby|ip|2130706433|p|"+localPort(cb), expectStatus(t, ca, b.ID))

	ca.send(`\bm\1\sesskey\1\t\` + bs + `\msg\hello there`)
	require.Equal(t, `\bm\1\f\`+as+`\msg\hello there`, cb.readRaw())
	cb.send(`\bm\1\sesskey\1\t\` + as + `\msg\hi`)
	require.Equal(t, "2305", cb.read().Value("err"), "aria is not on brom's list")

	ca.send(`\pinvite\\sesskey\1\profileid\` + bs + `\productid\1234`)
	require.Equal(t, `\bm\101\f\`+as+`\msg\|p|1234|l|`, cb.readRaw())

	cb.c.Close()
	require.Equal(t, "|s|0|ss|Offline", expectStatus(t, ca, b.ID), "disconnect goes offline")
	ca.send(`\bm\1\sesskey\1\t\` + bs + `\msg\while you were out`)
	ca.send(`\bm\102\sesskey\1\t\` + bs + `\msg\ping`)
	require.Equal(t, "2307", ca.read().Value("err"), "pings are not kept")

	cb = e.dial()
	cb.login("brom", "brom@mail", "")
	m := cb.read()
	require.Equal(t, "bm", m.Command())
	require.Equal(t, "1", m.Value("bm"))
	require.Equal(t, as, m.Value("f"))
	require.True(t, m.Has("date"))
	require.Equal(t, "while you were out", m.Value("msg"))

	ca2 := e.dial()
	ca2.login("aria", "aria@mail", "")
	require.Equal(t, `\bdy\1\list\`+bs, ca2.readRaw())
	require.Equal(t, "|s|0|ss|Offline", expectStatus(t, ca2, b.ID))

	cb.send(`\revoke\\sesskey\1\profileid\` + as)
	require.Equal(t, `\bm\6\f\`+bs+`\msg\I have revoked you from my list.|signed|d41d8cd98f00b204e9800998ecf8427e`, ca.readRaw())
	require.Equal(t, `\bm\6\f\`+bs+`\msg\I have revoked you from my list.|signed|d41d8cd98f00b204e9800998ecf8427e`, ca2.readRaw())
	ca.send(`\delbuddy\\sesskey\1\delprofileid\` + bs)
	require.Equal(t, "2817", ca.read().Value("err"))
}

func localPort(c *client) string {
	_, port, _ := net.SplitHostPort(c.c.LocalAddr().String())
	return port
}

func TestPendingRequestsAndBlocks(t *testing.T) {
	e := setup(t, gp.Options{}, accounts.Options{})
	a := e.register("aria@mail", "aria", "", 1)
	b := e.register("brom@mail", "brom", "", 1)
	as, bs := strconv.FormatInt(a.ID, 10), strconv.FormatInt(b.ID, 10)
	ca := e.dial()
	ca.login("aria", "aria@mail", "")
	ca.send(`\addbuddy\\sesskey\1\newprofileid\` + bs + `\reason\offline ask`)
	ca.send(`\addbuddy\\sesskey\1\newprofileid\999999`)
	require.Equal(t, "1538", ca.read().Value("err"))

	cb := e.dial()
	cb.login("brom", "brom@mail", "")
	require.Equal(t, `\bm\2\f\`+as+`\msg\offline ask|signed|d41d8cd98f00b204e9800998ecf8427e`, cb.readRaw(),
		"requests wait for the next login")
	cb.send(`\authadd\\sesskey\1\fromprofileid\` + as)
	ca.readRaw()
	require.Equal(t, "|s|0|ss|Offline", expectStatus(t, ca, b.ID))
	cb.send(`\status\1\sesskey\1\statstring\Here`)
	require.Contains(t, expectStatus(t, ca, b.ID), "|s|1|ss|Here")

	cb.send(`\addblock\\sesskey\1\profileid\` + as)
	require.Equal(t, "|s|0|ss|Offline", expectStatus(t, ca, b.ID), "blocked: brom looks offline")
	cb.send(`\addblock\\sesskey\1\profileid\` + as)
	require.Equal(t, "4609", cb.read().Value("err"))
	cb.send(`\status\2\sesskey\1\statstring\Playing`)
	require.Equal(t, "|s|0|ss|Offline", expectStatus(t, ca, b.ID))
	ca.send(`\bm\1\sesskey\1\t\` + bs + `\msg\dropped`)
	ca.send(`\getprofile\\sesskey\1\profileid\` + as + `\id\1`)
	require.Equal(t, "pi", ca.read().Command(), "the dropped message was handled")
	cb.send(`\removeblock\\sesskey\1\profileid\` + as)
	require.Contains(t, expectStatus(t, ca, b.ID), "|s|2|ss|Playing")
	cb.send(`\delblock\\sesskey\1\profileid\` + as)
	require.Equal(t, "4865", cb.read().Value("err"))

	cb2 := e.dial()
	cb2.send(`\status\1\sesskey\1`)
	cb2.send(`\ka\`)
	cb2.send(`\getprofile\\profileid\1\id\1`)
	cb2.send(`\logout\`)
	cb2.closed()
}

func TestProfileCommands(t *testing.T) {
	e := setup(t, gp.Options{}, accounts.Options{})
	a := e.register("aria@mail", "aria", "", 1)
	e.register("brom@mail", "brom", "", 1)
	ca, cb := e.dial(), e.dial()
	ca.login("aria", "aria@mail", "")
	cb.login("brom", "brom@mail", "")

	ca.send(`\getprofile\\sesskey\1\profileid\` + strconv.FormatInt(a.ID, 10) + `\id\3`)
	require.Equal(t, `\pi\\profileid\`+strconv.FormatInt(a.ID, 10)+`\userid\`+strconv.FormatInt(a.UserID, 10)+
		`\nick\aria\email\aria@mail\sex\0\birthday\0\countrycode\\aim\\videocard1string\\videocard2string\\osstring\\id\3\sig\d41d8cd98f00b204e9800998ecf8427e`,
		ca.readRaw())
	cb.send(`\getprofile\\sesskey\1\profileid\` + strconv.FormatInt(a.ID, 10) + `\id\4`)
	m := cb.read()
	require.False(t, m.Has("email"), "private by default")
	require.False(t, m.Has("sex"))

	ca.send(`\updatepro\\sesskey\1\firstname\Aria\zipcode\12345\birthday\` + strconv.Itoa(gpwire.GPDate(1990, 7, 21)) +
		`\publicmask\` + strconv.Itoa(gpwire.MaskEmail|gpwire.MaskBirthday))
	ca.send(`\updateui\\sesskey\1\cpuspeed\800\vidocard1ram\64`)
	ca.send(`\getprofile\\sesskey\1\profileid\` + strconv.FormatInt(a.ID, 10) + `\id\1`)
	ca.read()
	cb.send(`\getprofile\\sesskey\1\profileid\` + strconv.FormatInt(a.ID, 10) + `\id\5`)
	m = cb.read()
	require.Equal(t, "aria@mail", m.Value("email"))
	require.Equal(t, "Aria", m.Value("firstname"))
	require.Equal(t, strconv.Itoa(gpwire.GPDate(1990, 7, 21)), m.Value("birthday"))
	require.False(t, m.Has("zipcode"), "zipcode still private")
	u, err := e.acc.User(context.Background(), a.UserID)
	require.NoError(t, err)
	require.Equal(t, 800, u.CPUSpeed)
	require.Equal(t, 64, u.VideoCard1RAM)

	cb.send(`\getprofile\\sesskey\1\profileid\999999\id\6`)
	require.Equal(t, "2561", cb.read().Value("err"))

	ca.send(`\updateui\\sesskey\1\email\brom@mail`)
	require.Equal(t, "769", ca.read().Value("err"))

	ca.send(`\registernick\\sesskey\1\uniquenick\AriaU\id\7`)
	require.Equal(t, `\rn\1\id\7`, ca.readRaw())
	cb.send(`\registernick\\sesskey\1\uniquenick\ariau\id\8`)
	m = cb.read()
	require.Equal(t, "4097", m.Value("err"))
	require.Equal(t, "8", m.Value("id"))

	ca.send(`\registercdkey\\sesskey\1\cdkeyenc\` + gpwire.EncodePassword("KEY-1") + `\gameid\1\id\9`)
	require.Equal(t, `\rc\1\id\9`, ca.readRaw())
	require.Equal(t, "KEY-1", e.keys.keys[a.ID])
	ca.send(`\registercdkey\\sesskey\1\cdkey\KEY-2\gameid\1\id\10`)
	require.Equal(t, "4354", ca.read().Value("err"))

	ca.send(`\delprofile\\sesskey\1\id\11`)
	require.Equal(t, "3073", ca.read().Value("err"))
	ca.send(`\newprofile\\sesskey\1\nick\aria2\id\12`)
	m = ca.read()
	require.Equal(t, "npr", m.Command())
	require.Equal(t, "12", m.Value("id"))
	p2 := m.Value("profileid")
	ca.send(`\newprofile\\sesskey\1\nick\aria3\replace\1\oldnick\aria2\id\13`)
	m = ca.read()
	require.Equal(t, p2, m.Value("profileid"), "replace renames oldnick")
	ca.send(`\delprofile\\sesskey\1\id\14`)
	require.Equal(t, `\dpr\1\id\14`, ca.readRaw())
	ca.closed()

	ps, err := e.acc.ProfilesOfUser(context.Background(), a.UserID, -1)
	require.NoError(t, err)
	require.Len(t, ps, 1)
	require.Equal(t, "aria3", ps[0].Nick)
}

func TestKeepAliveRenewalAndReport(t *testing.T) {
	e := setup(t, gp.Options{KeepAlive: 200 * time.Millisecond}, accounts.Options{SessionTTL: 5*time.Minute + time.Second})
	e.register("aria@mail", "aria", "", 1)
	game := servicetest.Catalog().Games()[0]
	c := e.dial()
	m := c.login("aria", "aria@mail", `\gamename\`+game.Name)
	first := m.Value("lt")
	seenKA, renewed := false, ""
	deadline := time.Now().Add(4 * time.Second)
	for (!seenKA || renewed == "") && time.Now().Before(deadline) {
		c.c.SetReadDeadline(deadline)
		m := c.read()
		switch m.Command() {
		case "ka":
			seenKA = true
		case "lt":
			renewed = m.Value("lt")
		}
	}
	require.True(t, seenKA)
	require.NotEmpty(t, renewed)
	require.NotEqual(t, first, renewed)
	_, ok := e.acc.SessionByKey(first)
	require.False(t, ok, "the old ticket is gone")
	_, ok = e.acc.SessionByKey(renewed)
	require.True(t, ok)

	r := stats.NewReport()
	e.rt.Mu.Lock()
	e.svc.Report(r)
	e.rt.Mu.Unlock()
	require.Equal(t, []string{game.Name}, r.Games())
	require.Equal(t, 1, r.Title(game.Name, "", "").PlayersOnline)
}

package peerchat_test

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/peerchat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	pc "github.com/dead-game-entrepreneurs/reopenedspy/internal/service/peerchat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

// fakeAccounts knows profiles by uniquenick; the password is "secret" or
// its MD5 hex.
type fakeAccounts struct{ profiles map[string]pc.Profile }

func (f *fakeAccounts) check(uniquenick, password string) (pc.Profile, error) {
	sum := md5.Sum([]byte("secret"))
	p, ok := f.profiles[strings.ToLower(uniquenick)]
	if !ok || (password != "secret" && password != hex.EncodeToString(sum[:])) {
		return pc.Profile{}, errors.New("invalid credentials")
	}
	return p, nil
}

func (f *fakeAccounts) LoginUniquenick(_ context.Context, uniquenick string, _, _ int, password string) (pc.Profile, error) {
	return f.check(uniquenick, password)
}

func (f *fakeAccounts) LoginEmail(_ context.Context, email, nick string, _ int, password string) (pc.Profile, error) {
	if email != "mailbox" {
		return pc.Profile{}, errors.New("no such user")
	}
	return f.check(nick, password)
}

func (f *fakeAccounts) LoginPreAuth(_ context.Context, token, challenge string) (pc.Profile, error) {
	if token == "tok" && challenge == "chal" {
		return f.profiles["tester"], nil
	}
	return pc.Profile{}, errors.New("bad token")
}

func (f *fakeAccounts) RegisterUniquenick(context.Context, int, int, string) error {
	return errors.New("not supported")
}

type server struct {
	rt    *service.Runtime
	svc   *pc.Service
	store *storage.Memory
	addr  string
}

func start(t *testing.T, opts pc.Options) *server {
	t.Helper()
	return startWith(t, opts, nil)
}

// startWith starts the service with edit applied to its dependencies.
func startWith(t *testing.T, opts pc.Options, edit func(*pc.Deps)) *server {
	t.Helper()
	store := storage.NewMemory()
	rt := servicetest.Runtime(t, "chat", store)
	accounts := &fakeAccounts{profiles: map[string]pc.Profile{
		"admin":  {UserID: 1, ProfileID: 100, Uniquenick: "Admin"},
		"tester": {UserID: 2, ProfileID: 200, Uniquenick: "Tester"},
	}}
	require.NoError(t, store.SetPeerchatOper(context.Background(), 100, (1<<3)|(1<<7)|(1<<9)))
	deps := pc.Deps{Accounts: accounts}
	if edit != nil {
		edit(&deps)
	}
	svc := pc.New(rt, deps, opts)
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
	return &server{rt: rt, svc: svc, store: store, addr: servicetest.ServeTCP(t, rt, svc)}
}

type client struct {
	t       *testing.T
	conn    net.Conn
	r       *bufio.Reader
	in, out *peerchat.Cipher
}

func (s *server) dial(t *testing.T) *client {
	c := servicetest.Dial(t, "tcp", s.addr)
	cl := &client{t: t, conn: c, r: bufio.NewReader(c)}
	// A reply proves the server opened this session, so connection numbers
	// (and member order) follow dial order.
	cl.send("USRIP")
	cl.until(" 302 ")
	return cl
}

func (c *client) send(line string) {
	c.t.Helper()
	b := []byte(line + "\r\n")
	if c.out != nil {
		c.out.Crypt(b)
	}
	c.conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, err := c.conn.Write(b)
	require.NoError(c.t, err)
}

func (c *client) line() string {
	c.t.Helper()
	c.conn.SetDeadline(time.Now().Add(5 * time.Second))
	var buf []byte
	for {
		b, err := c.r.ReadByte()
		require.NoError(c.t, err, "after %q", buf)
		if c.in != nil {
			one := []byte{b}
			c.in.Crypt(one)
			b = one[0]
		}
		if b == '\n' {
			return strings.TrimSuffix(string(buf), "\r")
		}
		buf = append(buf, b)
	}
}

// expect reads lines and requires them to equal want, in order.
func (c *client) expect(want ...string) {
	c.t.Helper()
	for _, w := range want {
		assert.Equal(c.t, w, c.line())
	}
}

// until reads lines up to and including the first one containing substr.
func (c *client) until(substr string) []string {
	c.t.Helper()
	var out []string
	for {
		l := c.line()
		out = append(out, l)
		if strings.Contains(l, substr) {
			return out
		}
	}
}

// sync waits until the server has handled everything c sent.
func (c *client) sync() {
	c.t.Helper()
	c.send("PING :sync")
	c.until("PONG")
}

func (c *client) register(nick string) {
	c.t.Helper()
	c.send("NICK " + nick)
	c.send("USER " + strings.ToLower(nick) + " 127.0.0.1 s :realname")
	c.until(" 377 ")
}

func TestRegistration(t *testing.T) {
	s := start(t, pc.Options{})
	c := s.dial(t)
	c.send("USRIP")
	c.expect(":s 302  :=+@127.0.0.1")
	c.send("JOIN #room")
	c.expect(":s 421 * JOIN :Unknown Command")
	c.send("NICK")
	c.expect(":s 461 * NICK :Not enough parameters")
	c.send("NICK #bad")
	c.expect(":s 432 * #bad :Erroneous nickname")
	c.send("NICK Alice")
	c.send("USER alice 127.0.0.1 peerchat.example :realname")
	c.expect(
		":s 001 Alice :Welcome to the Matrix Alice",
		":s 002 Alice :Your host is Matrix, running version 1.0",
		":s 003 Alice :This server was created Fri Oct 19 1979 at 21:50:00 PDT",
		":s 004 Alice s 1.0 iq biklmnopqustvhe",
		":s 375 Alice :- (M) Message of the day - ",
		":s 372 Alice :- Welcome to GameSpy",
		":s 376 Alice :End of MOTD command",
		":s 377 Alice :Your backend ID is 1",
	)
	c.send("PING :abc")
	c.expect(":s PONG s :abc")
	c.send("bogus x")
	c.expect(":s 421 Alice BOGUS :Unknown Command")
	c.send("CDKEY whatever")
	c.expect(":s 706 Alice 1 Success")
	c.send("USRIP Alice")
	c.expect(":s 302 Alice :Alice=+alice@127.0.0.1")

	d := s.dial(t)
	d.send("NICK alice")
	d.expect(":s 433 * alice :Nickname is already in use")
	d.register("Bob")
	d.send("USRIP Alice")
	d.expect(":s 302 Bob :Alice=+alice@*")
	d.send("LUSERS")
	d.expect(":s 421 Bob LUSERS :Unknown Command")

	c.send("QUIT :gone home")
	c.expect("ERROR: Closing Link: s (gone home)")
}

func TestCrypt(t *testing.T) {
	s := start(t, pc.Options{})
	c := s.dial(t)
	c.send("CRYPT des 1 gmtest")
	l := c.line()
	f := strings.Fields(l)
	require.Len(t, f, 5, l)
	assert.Equal(t, []string{":s", "705", "*"}, f[:3])
	require.Len(t, f[3], 16)
	require.Len(t, f[4], 16)
	c.out = peerchat.NewCipher([]byte(f[3]), []byte("HA6zkS"))
	c.in = peerchat.NewCipher([]byte(f[4]), []byte("HA6zkS"))
	c.register("Crypto")
	c.send("GETKEY Crypto 7 000 :\\gameid\\username")
	c.expect(":s 700 Crypto Crypto Crypto 7 :\\0\\crypto")

	bad := s.dial(t)
	bad.send("CRYPT des 1 nosuchgame")
	bad.expect("ERROR: Closing Link: s (Invalid gamename)")
}

func TestChannels(t *testing.T) {
	s := start(t, pc.Options{})
	a, b := s.dial(t), s.dial(t)
	a.register("Alice")
	b.register("Bob")

	a.send("JOIN #Room")
	a.expect(":Alice!alice@* JOIN #room", ":s 331 Alice #room :No topic set",
		":s 353 Alice = #room :Alice ", ":s 366 Alice #room :End of /NAMES list.")
	b.send("JOIN #room,#!bad")
	b.expect(":Bob!bob@* JOIN #room", ":s 331 Bob #room :No topic set",
		":s 353 Bob = #room :Alice Bob ", ":s 366 Bob #room :End of /NAMES list.",
		":s 476 Bob #!bad :Bad channel name")
	a.expect(":Bob!bob@* JOIN #room")

	b.send("PRIVMSG #room :hello there")
	a.expect(":Bob!bob@* PRIVMSG #room :hello there")
	b.send("PRIVMSG alice :psst")
	a.expect(":Bob!bob@* PRIVMSG Alice :psst")
	b.send("PRIVMSG #nowhere,nobody :x")
	b.expect(":s 401 Bob #nowhere :No such nick/channel", ":s 401 Bob nobody :No such nick/channel")
	b.send("PRIVMSG #room :\x01VERSION\x01")
	b.send("UTM #room :\x01VERSION\x01")
	a.expect(":Bob!bob@* UTM #room :\x01VERSION\x01")

	b.send("TOPIC #room :new topic")
	b.expect(":s 482 Bob #room :You're not channel operator (Does not meet minimum rank)")
	b.send("MODE #room")
	b.expect(":s 324 Bob #room +")
	assert.Regexp(t, `^:s 329 Bob #room \d+$`, b.line())
	b.send("MODE #room +m")
	b.expect(":s 482 Bob #room :You're not channel operator (Does not meet minimum rank)")
	b.send("KICK #room Alice :bye")
	b.expect(":s 482 Bob #room :You're not channel operator (Does not meet minimum rank)")

	a.send("WHO #room")
	a.expect(":s 352 Alice #room alice * s Alice H :0 realname", ":s 352 Alice #room bob * s Bob H :0 realname",
		":s 315 Alice :End of /WHO list.")
	a.send("WHOIS bob")
	a.expect(":s 311 Alice Bob bob * * :realname", ":s 319 Alice Bob :#room", ":s 318 Alice Bob :End of WHOIS list")
	a.send("LIST")
	a.expect(":s 321 Alice Channel :Users Name", ":s 322 Alice #room 2 :", ":s 323 Alice :End of /LIST")

	b.send("NICK Bobby")
	b.expect(":Bob!bob@* NICK :Bobby")
	a.expect(":Bob!bob@* NICK :Bobby")
	b.send("PART #room :see you")
	b.expect(":Bobby!bob@* PART #room :see you")
	a.expect(":Bobby!bob@* PART #room :see you")
	b.send("PART #room")
	b.expect(":s 403 Bobby #room :You're not on that channel")

	b.send("JOIN #room")
	b.until(" 366 ")
	a.expect(":Bobby!bob@* JOIN #room")
	b.send("QUIT :later")
	b.expect("ERROR: Closing Link: s (later)")
	a.expect(":Bobby!bob@* QUIT :later")
}

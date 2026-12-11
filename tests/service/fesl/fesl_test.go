package fesl_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/bf2142"
	wire "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/fesl"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/sslv3"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/fesl"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/sslv3test"
)

// fakeAccounts is an in-memory accounts service following the behavior
// documented in docs/services/fesl.md.
type fakeAccounts struct {
	mu       sync.Mutex
	users    map[int64]*fesl.User
	pass     map[int64]string
	profiles map[int64]*fesl.Profile
	next     int64
	tickets  []int64
	logins   []fesl.LoginRequest
	fail     error
}

func newAccounts() *fakeAccounts {
	return &fakeAccounts{users: map[int64]*fesl.User{}, pass: map[int64]string{}, profiles: map[int64]*fesl.Profile{}, next: 100}
}

func (a *fakeAccounts) addUser(email, password, account string, personas ...string) (int64, int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.next++
	uid := a.next
	a.users[uid] = &fesl.User{ID: uid, Email: email}
	a.pass[uid] = password
	a.next++
	pid := a.next
	a.profiles[pid] = &fesl.Profile{ID: pid, UserID: uid, Nick: account, UniqueNick: account, NamespaceID: 1,
		CountryCode: "US", ZipCode: 12345, BirthDay: 2, BirthMonth: 3, BirthYear: 1990}
	for _, n := range personas {
		a.next++
		a.profiles[a.next] = &fesl.Profile{ID: a.next, UserID: uid, Nick: n, UniqueNick: n, NamespaceID: 2}
	}
	return uid, pid
}

func (a *fakeAccounts) Login(_ context.Context, req fesl.LoginRequest) (fesl.Login, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logins = append(a.logins, req)
	for _, p := range a.profiles {
		u := a.users[p.UserID]
		if p.NamespaceID != req.NamespaceID || (req.UniqueNick != "" && p.UniqueNick != req.UniqueNick) ||
			(req.Email != "" && u.Email != req.Email) {
			continue
		}
		if a.pass[u.ID] != req.Password {
			return fesl.Login{}, fesl.ErrInvalidCredentials
		}
		return fesl.Login{User: *u, Profile: *p, SessionKey: "0123456789abcdef01234567"}, nil
	}
	return fesl.Login{}, fesl.ErrNoSuchUser
}

func (a *fakeAccounts) Register(_ context.Context, r fesl.Registration) (fesl.User, fesl.Profile, error) {
	a.mu.Lock()
	for _, p := range a.profiles {
		if p.NamespaceID == r.Profile.NamespaceID && p.UniqueNick == r.Profile.UniqueNick {
			a.mu.Unlock()
			return fesl.User{}, fesl.Profile{}, fesl.ErrUniqueNickInUse
		}
	}
	a.mu.Unlock()
	if !strings.Contains(r.Email, "@") {
		return fesl.User{}, fesl.Profile{}, fesl.ErrEmailInvalid
	}
	uid, pid := a.addUser(r.Email, r.Password, r.Profile.UniqueNick)
	return *a.users[uid], *a.profiles[pid], nil
}

func (a *fakeAccounts) Profiles(_ context.Context, userID int64, partner, ns int) ([]fesl.Profile, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []fesl.Profile
	for id := int64(0); id <= a.next; id++ {
		if p := a.profiles[id]; p != nil && p.UserID == userID && p.NamespaceID == ns {
			out = append(out, *p)
		}
	}
	return out, nil
}

func (a *fakeAccounts) CreateProfile(_ context.Context, userID int64, ns int, nick, unique string) (fesl.Profile, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.users[userID] == nil {
		return fesl.Profile{}, fesl.ErrNoSuchUser
	}
	if unique == "" {
		return fesl.Profile{}, fesl.ErrUniqueNickInvalid
	}
	for _, p := range a.profiles {
		if p.NamespaceID == ns && p.UniqueNick == unique {
			return fesl.Profile{}, fesl.ErrUniqueNickInUse
		}
	}
	a.next++
	p := &fesl.Profile{ID: a.next, UserID: userID, Nick: nick, UniqueNick: unique, NamespaceID: ns}
	a.profiles[p.ID] = p
	return *p, nil
}

func (a *fakeAccounts) DeleteProfile(_ context.Context, id int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail != nil {
		return a.fail
	}
	delete(a.profiles, id)
	return nil
}

func (a *fakeAccounts) UpdateEmail(_ context.Context, userID int64, email string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, u := range a.users {
		if u.Email == email && u.ID != userID {
			return fesl.ErrEmailInUse
		}
	}
	a.users[userID].Email = email
	return nil
}

func (a *fakeAccounts) UpdateCountry(_ context.Context, profileID int64, cc string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.profiles[profileID].CountryCode = cc
	return nil
}

func (a *fakeAccounts) AuthTicket(_ context.Context, profileID int64) (string, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.profiles[profileID] == nil {
		return "", "", fesl.ErrNoSuchUser
	}
	a.tickets = append(a.tickets, profileID)
	return fmt.Sprintf("tick+%d=", profileID), "chal/lenge=", nil
}

var now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

type harness struct {
	t     *testing.T
	rt    *service.Runtime
	svc   *fesl.Service
	acct  *fakeAccounts
	store *storage.Memory
	addr  string
}

func setup(t *testing.T, edit func(*fesl.Options)) *harness {
	return setupLogged(t, edit, nil)
}

// setupLogged is setup with the runtime logging to log (when not nil).
func setupLogged(t *testing.T, edit func(*fesl.Options), log *slog.Logger) *harness {
	h := &harness{t: t, acct: newAccounts(), store: storage.NewMemory()}
	h.rt = servicetest.Runtime(t, "fesl-bf2142", h.store)
	if log != nil {
		h.rt.Log = log
	}
	h.rt.Now = func() time.Time { return now }
	opts := bf2142.FESLOptions()
	opts.MessagingHost, opts.MessagingPort = "messaging.test", 13505
	opts.TheaterHost, opts.TheaterPort = "theater.test", 18305
	opts.TermsOfService = "Be nice."
	if edit != nil {
		edit(&opts)
	}
	h.svc = fesl.New(h.rt, fesl.Deps{Accounts: h.acct, Store: h.store}, opts)
	certPEM, keyPEM := sslv3test.KeyPair(t)
	cfg, err := sslv3.NewConfig(certPEM, keyPEM)
	require.NoError(t, err)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.rt.Serve(ctx, sslv3.NewListener(ln, cfg), h.svc, nil)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	h.addr = ln.Addr().String()
	return h
}

type client struct {
	t   *testing.T
	c   *sslv3test.Conn
	r   *bufio.Reader
	seq uint32
}

func (h *harness) dial() *client {
	raw := servicetest.Dial(h.t, "tcp4", h.addr)
	c, err := sslv3test.Dial(raw, sslv3test.Options{})
	require.NoError(h.t, err)
	return &client{t: h.t, c: c, r: bufio.NewReader(c)}
}

func (c *client) send(typ uint32, body string) {
	c.seq++
	_, err := c.c.Write(wire.Encode(typ, 0xC0000000|c.seq, body))
	require.NoError(c.t, err)
}

func (c *client) recv() wire.Packet {
	p, err := wire.Read(c.r)
	require.NoError(c.t, err)
	require.Equal(c.t, byte(0), p.Body[len(p.Body)-1], "bodies end in NUL")
	p.Body = p.Body[:len(p.Body)-1]
	return p
}

func (c *client) expect(typ uint32, id uint32, body string) {
	c.t.Helper()
	p := c.recv()
	require.Equal(c.t, wire.TypeName(typ), wire.TypeName(p.Type))
	require.Equal(c.t, fmt.Sprintf("%#x", 0x80000000|id), fmt.Sprintf("%#x", p.ID))
	require.Equal(c.t, body, string(p.Body))
}

func (c *client) silent() {
	c.c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	_, err := c.r.Peek(1)
	require.Error(c.t, err)
	var ne net.Error
	require.True(c.t, errors.As(err, &ne) && ne.Timeout(), "no reply expected, got %v", err)
	c.c.SetReadDeadline(time.Now().Add(5 * time.Second))
}

func (h *harness) loggedIn() *client {
	h.acct.addUser("alpha@example", "secret", "Alpha", "Soldier1", "Soldier2")
	c := h.dial()
	c.send(wire.TypeFsys, "TXN=Hello\nclientString=bf2142-pc\n")
	c.recv()
	c.recv()
	c.send(wire.TypeAcct, "TXN=Login\nname=Alpha\npassword=secret\n")
	c.recv()
	return c
}

func TestHelloAndMemCheck(t *testing.T) {
	h := setup(t, nil)
	c := h.dial()
	c.send(wire.TypeFsys, "TXN=Hello\nclientString=bf2142-pc\nsku=1\nlocale=en_US\n")
	c.expect(wire.TypeFsys, 1, "TXN=Hello\ndomainPartition.domain=eagames\nmessengerIp=messaging.test\nmessengerPort=13505\n"+
		"domationPartition.subDomain=bf2142\nactivityTimeoutSecs=240\ncurTime=\"Dec-10-26%2012%3A00%3A00%20GMT\"\n"+
		"theaterIp=theater.test\ntheaterPort=18305\n")
	c.expect(wire.TypeFsys, 0, fmt.Sprintf("TXN=MemCheck\nmemcheck.[]=0\ntype=0\nsalt=%d\n", now.Unix()))
	c.send(wire.TypeFsys, "TXN=MemCheck\nresult=\n")
	c.send(wire.TypeFsys, "TXN=Hello\nTID=-1\n")
	p := c.recv()
	require.True(t, strings.HasPrefix(string(p.Body), "TXN=Hello\nTID=-1\n"), "Hello copies any TID")
	require.Equal(t, uint32(0x80000002), p.ID)
}

func TestLoginFlow(t *testing.T) {
	h := setup(t, nil)
	uid, pid := h.acct.addUser("alpha@example", "secret", "Alpha", "Soldier1", "Soldier2")
	c := h.dial()
	c.send(wire.TypeAcct, "TXN=GetSubAccounts\n")
	c.silent() // upstream waits for a login's persona lookup
	c.send(wire.TypeAcct, "TXN=Login\nname=Alpha\npassword=secret\n")
	c.expect(wire.TypeAcct, 1, fmt.Sprintf("TXN=Login\nlkey=0123456789abcdef01234567\ndisplayName=Alpha\nuserId=%d\nprofileId=%d\n"+
		"entitledGameFeatureWrappers.[]=1\nentitledGameFeatureWrappers.0.gameFeatureId=2590\n"+
		"entitledGameFeatureWrappers.0.status=0\nentitledGameFeatureWrappers.0.entitlementExpirationDays=-1\n"+
		"entitledGameFeatureWrappers.0.entitlementExpirationDate=\nentitledGameFeatureWrappers.0.message=\n", uid, pid))
	c.expect(wire.TypeAcct, 2, "TXN=GetSubAccounts\nsubAccounts.[]=2\nsubAccounts.0=\"Soldier1\"\nsubAccounts.1=\"Soldier2\"\n")
	require.Equal(t, fesl.LoginRequest{UniqueNick: "Alpha", Password: "secret", PartnerCode: 20, NamespaceID: 1, App: "FESL"}, h.acct.logins[0])

	c.send(wire.TypeAcct, "TXN=GetSubAccounts\nTID=7\n")
	c.expect(wire.TypeAcct, 3, "TXN=GetSubAccounts\nTID=7\nsubAccounts.[]=2\nsubAccounts.0=\"Soldier1\"\nsubAccounts.1=\"Soldier2\"\n")

	c.send(wire.TypeAcct, "TXN=LoginSubAccount\nname=Nobody\n")
	c.expect(wire.TypeAcct, 4, "TXN=LoginSubAccount\nerrorContainer=[]\nerrorCode=101\n")
	c.send(wire.TypeAcct, "TXN=LoginSubAccount\nname=Soldier2\n")
	c.expect(wire.TypeAcct, 5, fmt.Sprintf("TXN=LoginSubAccount\nlkey=0123456789abcdef01234567\nprofileId=%d\nuserId=%d\n", pid+2, uid))

	c.send(wire.TypeAcct, "TXN=GameSpyPreAuth\n")
	c.expect(wire.TypeAcct, 6, fmt.Sprintf("TXN=GameSpyPreAuth\nchallenge=chal%%2Flenge%%3D\nticket=tick%%2B%d%%3D\n", pid+2))
	require.Equal(t, []int64{pid + 2}, h.acct.tickets)

	h.rt.Mu.Lock()
	r := stats.NewReport()
	h.svc.Report(r)
	h.rt.Mu.Unlock()
	require.Equal(t, []string{"stella"}, r.Games())
	require.Equal(t, 1, r.Title("stella", "Battlefield 2142", "pc").PlayersOnline)
}

func TestLoginErrors(t *testing.T) {
	h := setup(t, nil)
	h.acct.addUser("alpha@example", "secret", "Alpha")
	c := h.dial()
	c.send(wire.TypeAcct, "TXN=Login\nTID=3\nname=Alpha\npassword=wrong\n")
	c.expect(wire.TypeAcct, 1, "TXN=Login\nTID=3\nerrorContainer=[]\nerrorCode=122\n")
	c.send(wire.TypeAcct, "TXN=Login\nname=Nobody\npassword=x\n")
	c.expect(wire.TypeAcct, 2, "TXN=Login\nerrorContainer=[]\nerrorCode=101\n")
	c.send(wire.TypeAcct, "TXN=Login\nencryptedInfo=abc\n")
	c.expect(wire.TypeAcct, 3, "TXN=Login\nerrorContainer=[]\nerrorCode=101\n")
	c.send(wire.TypeAcct, "TXN=GameSpyPreAuth\n")
	c.expect(wire.TypeAcct, 4, "TXN=GameSpyPreAuth\nerrorContainer=[]\nerrorCode=122\n")
}

func TestEncryptedLogin(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	crypter, err := wire.NewStringCrypter(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	require.NoError(t, err)
	h := setup(t, func(o *fesl.Options) { o.Crypter = crypter })
	h.acct.addUser("alpha@example", "secret", "Alpha")
	c := h.dial()
	c.send(wire.TypeAcct, "TXN=Login\nname=Alpha\npassword=secret\nreturnEncryptedInfo=1\n")
	f := wire.Parse(c.recv().Body)
	sealed := wire.URLDecode(f.Value("encryptedLoginInfo"))
	text, err := crypter.Decrypt(sealed)
	require.NoError(t, err)
	require.Equal(t, `\name\Alpha\password\secret`, text)
}

func TestEncryptedLoginReplay(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	crypter, err := wire.NewStringCrypter(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	require.NoError(t, err)
	h := setup(t, func(o *fesl.Options) { o.Crypter = crypter })
	uid, pid := h.acct.addUser("alpha@example", "secret", "Alpha")
	sealed, err := crypter.Encrypt(`\name\Alpha\password\secret`)
	require.NoError(t, err)
	c := h.dial()
	c.send(wire.TypeAcct, "TXN=Login\nTID=9\nencryptedInfo="+wire.URLEncode(sealed)+"\n")
	p := c.recv()
	require.Contains(t, string(p.Body), fmt.Sprintf("TXN=Login\nTID=9\nlkey=0123456789abcdef01234567\ndisplayName=Alpha\nuserId=%d\nprofileId=%d\nencryptedLoginInfo=%s\n", uid, pid, wire.URLEncode(sealed)))
}

func TestPersonaManagement(t *testing.T) {
	h := setup(t, nil)
	c := h.loggedIn()
	c.send(wire.TypeAcct, "TXN=AddSubAccount\nname=Soldier3\n")
	c.expect(wire.TypeAcct, 3, "TXN=AddSubAccount\nerrorContainer=[]\nerrorCode=182\n")
	c.send(wire.TypeAcct, "TXN=AddSubAccount\nname=Soldier1\n")
	c.expect(wire.TypeAcct, 4, "TXN=AddSubAccount\nerrorContainer=[]\nerrorCode=160\n")
	c.send(wire.TypeAcct, "TXN=AddSubAccount\nname=\n")
	c.expect(wire.TypeAcct, 5, "TXN=AddSubAccount\nerrorContainer=[]\nerrorCode=21\n"+
		"errorContainer.0.fieldName=Account.ScreenName\nerrorContainer.0.fieldError=The account name was invalid. Please change and try again.\n")
	c.send(wire.TypeAcct, "TXN=GetSubAccounts\n")
	c.expect(wire.TypeAcct, 6, "TXN=GetSubAccounts\nsubAccounts.[]=3\nsubAccounts.0=\"Soldier1\"\nsubAccounts.1=\"Soldier2\"\nsubAccounts.2=\"Soldier3\"\n")
	c.send(wire.TypeAcct, "TXN=DisableSubAccount\nname=Soldier1\n")
	c.expect(wire.TypeAcct, 7, "TXN=DisableSubAccount\n")
	c.send(wire.TypeAcct, "TXN=DisableSubAccount\nname=Soldier1\n")
	c.expect(wire.TypeAcct, 8, "TXN=DisableSubAccount\nerrorContainer=[]\nerrorCode=101\n")
	h.acct.mu.Lock()
	h.acct.fail = errors.New("database down")
	h.acct.mu.Unlock()
	c.send(wire.TypeAcct, "TXN=DisableSubAccount\nname=Soldier2\n")
	c.expect(wire.TypeAcct, 9, "TXN=DisableSubAccount\nerrorContainer=[]\nerrorCode=99\n")
	c.send(wire.TypeAcct, "TXN=GetSubAccounts\n")
	c.expect(wire.TypeAcct, 10, "TXN=GetSubAccounts\nsubAccounts.[]=2\nsubAccounts.0=\"Soldier2\"\nsubAccounts.1=\"Soldier3\"\n")
}

func TestNuFlow(t *testing.T) {
	h := setup(t, nil)
	uid, pid := h.acct.addUser("nu@example", "pw", "NuAccount", "Hero")
	c := h.dial()
	c.send(wire.TypeAcct, "TXN=NuGetPersonas\nTID=1\n")
	c.silent()
	c.send(wire.TypeAcct, "TXN=NuLogin\nTID=2\nnuid=nu@example\npassword=pw\n")
	c.expect(wire.TypeAcct, 1, fmt.Sprintf("TXN=NuLogin\nTID=2\nlkey=0123456789abcdef01234567\ndisplayName=NuAccount\nuserId=%d\nprofileId=%d\n", uid, pid))
	c.expect(wire.TypeAcct, 2, "TXN=NuGetPersonas\nTID=1\npersonas.[]=1\npersonas.0=\"Hero\"\n")
	require.Equal(t, "nu@example", h.acct.logins[0].Email)
	c.send(wire.TypeAcct, "TXN=NuAddPersona\nTID=3\nname=Hero2\n")
	c.expect(wire.TypeAcct, 3, "TXN=NuAddPersona\nTID=3\nerrorContainer=[]\nerrorCode=182\n")
	c.send(wire.TypeAcct, "TXN=NuLoginPersona\nTID=4\nname=Hero2\n")
	c.expect(wire.TypeAcct, 4, fmt.Sprintf("TXN=NuLoginPersona\nTID=4\nlkey=0123456789abcdef01234567\nprofileId=%d\nuserId=%d\n", pid+2, uid))
	c.send(wire.TypeAcct, "TXN=NuLoginPersona\nTID=5\nname=Ghost\n")
	c.expect(wire.TypeAcct, 5, "TXN=NuLoginPersona\nTID=5\nerrorContainer=[]\nerrorCode=101\n")
}

// lockedBuffer collects log output written from the serving goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestNuLoginLogsNoEmail(t *testing.T) {
	var logs lockedBuffer
	h := setupLogged(t, nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	h.acct.addUser("nu@example", "pw", "NuAccount", "Hero")
	c := h.dial()
	c.send(wire.TypeAcct, "TXN=NuLogin\nTID=1\nnuid=nu@example\npassword=wrong\n")
	c.expect(wire.TypeAcct, 1, "TXN=NuLogin\nTID=1\nerrorContainer=[]\nerrorCode=122\n")
	c.send(wire.TypeAcct, "TXN=NuLogin\nTID=2\nnuid=nu@example\npassword=pw\n")
	c.recv()
	c.send(wire.TypeAcct, "TXN=NuGetPersonas\nTID=3\n")
	c.recv()

	out := logs.String()
	require.Contains(t, out, `msg="fesl login rejected" conn=`)
	require.Contains(t, out, "method=email")
	require.Contains(t, out, "user=NuAccount")
	require.NotContains(t, out, "nu@example")
}

func TestAccountManagement(t *testing.T) {
	h := setup(t, nil)
	h.acct.addUser("taken@example", "x", "Taken")
	c := h.dial()
	c.send(wire.TypeAcct, "TXN=AddAccount\nname=New\npassword=pw\n")
	c.expect(wire.TypeAcct, 1, "TXN=AddAccount\nerrorContainer=[]\nerrorCode=21\nerrorContainer.0.fieldName=Account.EmailAddress\n"+
		"errorContainer.0.fieldError=The specified email was invalid. Please change it and try again.\n")
	c.send(wire.TypeAcct, "TXN=AddAccount\nname=Taken\nemail=a@example\npassword=pw\n")
	c.expect(wire.TypeAcct, 2, "TXN=AddAccount\nerrorContainer=[]\nerrorCode=160\n")
	c.send(wire.TypeAcct, "TXN=AddAccount\nname=New\nemail=bad\npassword=pw\n")
	c.expect(wire.TypeAcct, 3, "TXN=AddAccount\nerrorContainer=[]\nerrorCode=21\nerrorContainer.0.fieldName=Account.EmailAddress\n"+
		"errorContainer.0.fieldError=The specified email was invalid. Please change it and try again.\n")
	c.send(wire.TypeAcct, "TXN=AddAccount\nname=New\nemail=new@example\npassword=pw\ncountryCode=DE\nzipCode=10115\nDOBDay=4\nDOBMonth=5\nDOBYear=1991\n")
	p := c.recv()
	require.Contains(t, string(p.Body), "TXN=AddAccount\nuserId=")

	c.send(wire.TypeAcct, "TXN=Login\nname=New\npassword=pw\n")
	c.recv()
	c.send(wire.TypeAcct, "TXN=GetAccount\nTID=5\n")
	body := string(c.recv().Body)
	require.Contains(t, body, "TXN=GetAccount\nTID=5\nparentalEmail=parents"+"@ea.com\ncountryCode=US\ncountryDesc=\"United States\"\nthirdPartyMailFlag=0\n"+
		"dobDay=2\ndobMonth=3\ndobYear=1990\nname=New\nemail=new@example\n")
	require.True(t, strings.HasSuffix(body, "zipCode=12345\ngender=M\neaMailFlag=0\n"), body)

	c.send(wire.TypeAcct, "TXN=UpdateAccount\nemail=taken@example\ncountryCode=CA\n")
	c.expect(wire.TypeAcct, 7, "TXN=UpdateAccount\nerrorContainer=[]\nerrorCode=21\nerrorContainer.0.fieldName=Account.EmailAddress\n"+
		"errorContainer.0.fieldError=The specified email was in use.\n")
	c.send(wire.TypeAcct, "TXN=UpdateAccount\nTID=8\nemail=renamed@example\ncountryCode=CA\n")
	c.expect(wire.TypeAcct, 8, "TXN=UpdateAccount\nTID=8\n")
	c.send(wire.TypeAcct, "TXN=GetAccount\n")
	body = string(c.recv().Body)
	require.Contains(t, body, "countryCode=CA\ncountryDesc=\"Canada\"\n")
	require.Contains(t, body, "email=renamed@example\n")
}

func TestStaticReplies(t *testing.T) {
	h := setup(t, nil)
	c := h.dial()
	c.send(wire.TypeAcct, "TXN=GetTelemetryToken\nTID=1\n")
	c.expect(wire.TypeAcct, 1, "TXN=GetTelemetryToken\nTID=1\ntelemetryToken=\"teleToken\"\nenabled=0\ndisabled=1\n")
	c.send(wire.TypeAcct, "TXN=RegisterGame\n")
	c.expect(wire.TypeAcct, 2, "TXN=RegisterGame\n")
	c.send(wire.TypeAcct, "TXN=GetTos\n")
	c.expect(wire.TypeFsys, 3, "TXN=GetTos\ntos=\"Be nice.\"\n")
	c.send(wire.TypeSubs, "TXN=GetEntitlementByBundle\nbundleId=REG-PC-BF2142-UNLOCK-1\n")
	c.expect(wire.TypeSubs, 4, "TXN=GetEntitlementByBundle\nEntitlementByBundle.[]=0\n")
	c.send(wire.TypeAcct, "TXN=GetCountryList\n")
	body := string(c.recv().Body)
	require.True(t, strings.HasPrefix(body, "TXN=GetCountryList\ncountryList.0.description=\"Afghanistan\"\ncountryList.0.ISOCode=AF\n"), body)
	require.Contains(t, body, "ISOCode=US\n")
	require.Contains(t, body, "ISOCode=DE\n")
	require.NotContains(t, body, "ISOCode=JM\n", "Caribbean countries are left out")
	require.NotContains(t, body, "ISOCode=KE\n", "only listed African countries appear")
	require.Contains(t, body, "ISOCode=ZA\n")

	c.send(wire.TypeAcct, "TXN=SendPassword\n")
	c.send(wire.TypeAcct, "TXN=NoSuchCommand\n")
	c.send(wire.TypeDobj, "TXN=GetObjectInventory\n")
	c.silent()
	c.send(wire.TypeFsys, "TXN=Goodbye\nreason=GOODBYE_CLIENT_NORMAL\n")
	_, err := c.r.ReadByte()
	require.ErrorIs(t, err, io.EOF)
}

func TestObjectInventory(t *testing.T) {
	h := setup(t, nil)
	c := h.loggedIn()
	uid := int64(101)
	require.NoError(t, h.store.AddFESLInventoryItem(context.Background(), storage.FESLInventoryItem{UserID: uid, GameID: bf2142.GameID,
		EntitleID: 7, Domain: "eagames", Subdomain: "bf2142", Partition: "online_content", ObjectID: "bf2142_bp2",
		EditionNo: 1, DateEntitled: time.Date(2009, 1, 2, 3, 4, 5, 0, time.UTC), UseCount: 2}))
	c.send(wire.TypeDobj, "TXN=GetObjectInventory\nTID=4\ndomainId=eagames\nsubdomainId=bf2142\npartitionKey=online_content\nobjectIds.[]=2\nobjectIds.0=bf2142_bp1\nobjectIds.1=bf2142_bp2\n")
	c.expect(wire.TypeDobj, 3, "TXN=GetObjectInventory\nTID=4\nentitlements.[]=3\n"+
		"entitlements.0editionNo=0\nentitlements.0objectId=bf2142_bp1\nentitlements.0dateEntitled=May-%201-08%2008%3A30%3A52%20UTC\nentitlements.0useCount=0\nentitlements.0entitleId=114793868\n"+
		"entitlements.1editionNo=0\nentitlements.1objectId=bf2142_bp1\nentitlements.1dateEntitled=May-%201-08%2008%3A30%3A52%20UTC\nentitlements.1useCount=0\nentitlements.1entitleId=245445381\n"+
		"entitlements.2editionNo=1\nentitlements.2objectId=bf2142_bp2\nentitlements.2dateEntitled=Jan-%202-09%2003%3A04%3A05%20UTC\nentitlements.2useCount=2\nentitlements.2entitleId=7\n")
	c.send(wire.TypeDobj, "TXN=GetObjectInventory\ndomainId=eagames\nsubdomainId=bf2142\npartitionKey=other\nobjectIds.[]=1\nobjectIds.0=bf2142_bp1\n")
	c.expect(wire.TypeDobj, 4, "TXN=GetObjectInventory\nentitlements.[]=0\n")
}

func TestStoredFeatures(t *testing.T) {
	h := setup(t, nil)
	uid, _ := h.acct.addUser("alpha@example", "secret", "Alpha")
	exp := time.Date(2027, 2, 3, 4, 5, 6, 0, time.UTC)
	days := 30
	require.NoError(t, h.store.SetFESLGameFeature(context.Background(), storage.FESLGameFeature{UserID: uid, GameID: bf2142.GameID,
		FeatureID: 2590, Status: 1, ExpiresAt: &exp, ExpirationDays: &days, Message: "hi there"}))
	require.NoError(t, h.store.SetFESLGameFeature(context.Background(), storage.FESLGameFeature{UserID: uid, GameID: bf2142.GameID, FeatureID: 3000}))
	c := h.dial()
	c.send(wire.TypeAcct, "TXN=Login\nname=Alpha\npassword=secret\n")
	body := string(c.recv().Body)
	require.Contains(t, body, "entitledGameFeatureWrappers.[]=2\nentitledGameFeatureWrappers.0.gameFeatureId=2590\nentitledGameFeatureWrappers.0.status=1\n"+
		"entitledGameFeatureWrappers.0.entitlementExpirationDays=30\nentitledGameFeatureWrappers.0.entitlementExpirationDate=\"Feb-%203-27%2004%3A05%3A06%20GMT\"\n"+
		"entitledGameFeatureWrappers.0.message=\"hi%20there\"\nentitledGameFeatureWrappers.1.gameFeatureId=3000\n")
}

func TestPing(t *testing.T) {
	h := setup(t, nil)
	c := h.dial()
	c.send(wire.TypeFsys, "TXN=Hello\n")
	c.recv()
	c.recv()
	h.rt.Mu.Lock()
	h.svc.Ping()
	h.rt.Mu.Unlock()
	c.silent()
	h.rt.Mu.Lock()
	h.rt.Now = func() time.Time { return now.Add(121 * time.Second) }
	h.svc.Ping()
	h.rt.Mu.Unlock()
	c.expect(wire.TypeFsys, 1, "TXN=Ping\nTID=121\n")
	require.Equal(t, 240*time.Second, h.svc.IdleTimeout())
}

func TestRateLimitedLogin(t *testing.T) {
	h := setup(t, nil)
	h.rt.Access = denyAll{}
	c := h.dial()
	c.send(wire.TypeAcct, "TXN=Login\nname=Alpha\npassword=x\n")
	c.expect(wire.TypeAcct, 1, "TXN=Login\nerrorContainer=[]\nerrorCode=121\n")
}

type denyAll struct{}

func (denyAll) AllowAuthentication(string) bool          { return false }
func (denyAll) HashSlot(context.Context) (func(), error) { return func() {}, nil }

package accounts_test

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/base64"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

func newService(t *testing.T, opts accounts.Options) *accounts.Service {
	t.Helper()
	a, err := accounts.New(storage.NewMemory(), servicetest.Logger(), opts)
	require.NoError(t, err)
	return a
}

func TestValidity(t *testing.T) {
	require.True(t, accounts.ValidNick("Aria the Bold"))
	require.False(t, accounts.ValidNick(""))
	require.False(t, accounts.ValidNick("a\\b"))
	require.False(t, accounts.ValidNick("0123456789012345678901234567890"))
	require.True(t, accounts.ValidUniquenick("anything goes", 0), "namespace 0 has none")
	require.True(t, accounts.ValidUniquenick("Aria_99", 1))
	require.False(t, accounts.ValidUniquenick("@aria", 1))
	require.False(t, accounts.ValidUniquenick("ar ia", 1))
	require.False(t, accounts.ValidUniquenick("ar,ia", 1))
	require.False(t, accounts.ValidUniquenick("aria~", 1))
	require.False(t, accounts.ValidUniquenick("123456789012345678901", 1))
	require.True(t, accounts.ValidUniquenick("aria-9.x", accounts.NamespaceIGN))
	require.False(t, accounts.ValidUniquenick("aria!", accounts.NamespaceIGN))
}

func TestRegister(t *testing.T) {
	ctx := context.Background()
	a := newService(t, accounts.Options{})
	u, p, err := a.Register(ctx, accounts.Registration{Email: "Aria@Mail", Password: "secret1", Nick: "aria",
		Uniquenick: "AriaU", NamespaceID: 1})
	require.NoError(t, err)
	require.Equal(t, "aria@mail", u.Email)
	require.Equal(t, gp.MD5Hex("secret1"), u.PasswordMD5)
	require.Equal(t, "AriaU", p.Uniquenick)

	_, _, err = a.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "wrong", Nick: "other", NamespaceID: 1})
	require.ErrorIs(t, err, accounts.ErrUserExists)

	_, _, err = a.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "x",
		Uniquenick: "ariau", NamespaceID: 1})
	var inUse *accounts.InUseError
	require.ErrorAs(t, err, &inUse, "own uniquenick, right password: owner IDs given")
	require.Equal(t, p.ID, inUse.ProfileID)
	_, _, err = a.Register(ctx, accounts.Registration{Email: "brom@mail", Password: "x", Nick: "x",
		Uniquenick: "ARIAU", NamespaceID: 1})
	require.ErrorAs(t, err, &inUse)
	require.Zero(t, inUse.ProfileID, "a stranger learns nothing")

	_, p2, err := a.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "ARIA", NamespaceID: 1})
	require.NoError(t, err)
	require.Equal(t, p.ID, p2.ID, "same nick: the existing profile")
	_, p3, err := a.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "second", NamespaceID: 1})
	require.NoError(t, err)
	require.NotEqual(t, p.ID, p3.ID)

	_, p0, err := a.Register(ctx, accounts.Registration{Email: "zero@mail", Password: "x", Nick: "z", Uniquenick: "Zed"})
	require.NoError(t, err)
	require.Empty(t, p0.Uniquenick, "namespace 0 drops uniquenicks")

	_, _, err = a.Register(ctx, accounts.Registration{Email: "", Password: "x", Nick: "z"})
	require.ErrorIs(t, err, accounts.ErrEmailInvalid)
	_, _, err = a.Register(ctx, accounts.Registration{Email: "n@mail", Password: "x"})
	require.ErrorIs(t, err, accounts.ErrNickInvalid)
	_, _, err = a.Register(ctx, accounts.Registration{Email: "n@mail", Password: "x", Nick: "n", Uniquenick: "#bad", NamespaceID: 1})
	require.ErrorIs(t, err, accounts.ErrUniquenickInvalid)
}

func TestPasswordAuth(t *testing.T) {
	ctx := context.Background()
	a := newService(t, accounts.Options{})
	u, p, err := a.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "aria",
		Uniquenick: "AriaU", NamespaceID: 1, PartnerCode: 0})
	require.NoError(t, err)

	got, err := a.AuthUser(ctx, accounts.UserLookup{Email: "ARIA@mail", PartnerCode: storage.AnyPartner}, "secret1")
	require.NoError(t, err)
	require.Equal(t, u.ID, got.ID)
	_, err = a.AuthUser(ctx, accounts.UserLookup{ID: u.ID}, gp.MD5Hex("secret1"))
	require.NoError(t, err, "the hex MD5 also works (peerchat)")
	_, err = a.AuthUser(ctx, accounts.UserLookup{ID: u.ID}, "nope")
	require.ErrorIs(t, err, accounts.ErrInvalidCredentials)
	_, err = a.AuthUser(ctx, accounts.UserLookup{Email: "nobody@mail", PartnerCode: storage.AnyPartner}, "x")
	require.ErrorIs(t, err, accounts.ErrNoSuchUser)

	_, gotP, err := a.AuthNickEmail(ctx, accounts.NickEmail{Nick: "ARIA", Email: "aria@mail", PartnerCode: 0, NamespaceID: -1}, "secret1")
	require.NoError(t, err)
	require.Equal(t, p.ID, gotP.ID)
	_, _, err = a.AuthNickEmail(ctx, accounts.NickEmail{Nick: "ghost", Email: "aria@mail", PartnerCode: 0, NamespaceID: -1}, "secret1")
	require.ErrorIs(t, err, accounts.ErrNickInvalid)
	_, _, err = a.AuthNickEmail(ctx, accounts.NickEmail{Nick: "aria", Email: "aria@mail", PartnerCode: 0, NamespaceID: 2}, "secret1")
	require.ErrorIs(t, err, accounts.ErrNickInvalid, "other namespace")

	_, gotP, err = a.AuthUniquenick(ctx, "ariau", 1, storage.AnyPartner, "secret1")
	require.NoError(t, err)
	require.Equal(t, p.ID, gotP.ID)
	_, _, err = a.AuthUniquenick(ctx, "nobody", 1, storage.AnyPartner, "secret1")
	require.ErrorIs(t, err, accounts.ErrUniquenickInvalid)
	_, _, err = a.AuthProfile(ctx, p.ID, "secret1")
	require.NoError(t, err)
}

func TestGPProofs(t *testing.T) {
	ctx := context.Background()
	a := newService(t, accounts.Options{})
	u, p, err := a.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "aria",
		Uniquenick: "AriaU", NamespaceID: 1, PartnerCode: 10})
	require.NoError(t, err)
	pw := gp.MD5Hex("secret1")
	user := gp.NickEmailUser(10, "aria", "aria@mail")
	c := accounts.Challenge{Server: "SERVERCHAL", Client: "clientchal", Response: gp.Proof(pw, user, "clientchal", "SERVERCHAL")}
	res, err := a.ProofNickEmail(ctx, accounts.NickEmail{Nick: "aria", Email: "aria@mail", PartnerCode: 10, NamespaceID: 1}, c, "gp")
	require.NoError(t, err)
	require.Equal(t, u.ID, res.User.ID)
	require.Equal(t, p.ID, res.Profile.ID)
	require.Equal(t, gp.Proof(pw, user, "SERVERCHAL", "clientchal"), res.Proof)
	require.Len(t, res.Session.Key, 24)

	bad := c
	bad.Response = "0123"
	_, err = a.ProofNickEmail(ctx, accounts.NickEmail{Nick: "aria", Email: "aria@mail", PartnerCode: 10, NamespaceID: 1}, bad, "gp")
	require.ErrorIs(t, err, accounts.ErrInvalidCredentials)
	_, err = a.ProofNickEmail(ctx, accounts.NickEmail{Nick: "aria", Email: "aria@mail", PartnerCode: 0, NamespaceID: 1}, c, "gp")
	require.ErrorIs(t, err, accounts.ErrNoSuchUser, "partner code scopes the email")

	uc := accounts.Challenge{Server: "S", Client: "C", Response: gp.Proof(pw, "10@AriaU", "C", "S")}
	_, err = a.ProofUniquenick(ctx, "AriaU", 1, uc, "gp")
	require.NoError(t, err)

	lt := res.Session.Key
	tc := accounts.Challenge{Server: "S", Client: "C", Response: gp.Proof(gp.MD5Hex(lt), lt, "C", "S")}
	res2, err := a.ProofLoginTicket(ctx, lt, tc, "gp")
	require.NoError(t, err)
	require.Equal(t, gp.Proof(gp.MD5Hex(lt), lt, "S", "C"), res2.Proof)
	require.True(t, a.DeleteSession(lt))
	_, err = a.ProofLoginTicket(ctx, lt, tc, "gp")
	require.ErrorIs(t, err, accounts.ErrInvalidCredentials)
}

func TestPreAuthTokens(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	a := newService(t, accounts.Options{Now: clock})
	_, p, err := a.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "aria"})
	require.NoError(t, err)
	token, challenge, err := a.GenAuthTicket(ctx, p.ID, 0)
	require.NoError(t, err)
	raw, err := base64.StdEncoding.DecodeString(token)
	require.NoError(t, err)
	require.Equal(t, `{"profileId":"1","userId":"1","expiresAt":"1800086400"}`, string(raw))
	require.LessOrEqual(t, len(token)+len(challenge), 255, "fits GP's auth token field with room")

	c := accounts.Challenge{Server: "S", Client: "C", Response: gp.Proof(gp.MD5Hex(challenge), token, "C", "S")}
	res, err := a.ProofPreAuth(ctx, token, c, "gp")
	require.NoError(t, err)
	require.Equal(t, p.ID, res.Profile.ID)
	require.Equal(t, gp.Proof(gp.MD5Hex(challenge), token, "S", "C"), res.Proof)

	_, gotP, sess, err := a.TestPreAuth(ctx, token, challenge, "web")
	require.NoError(t, err)
	require.Equal(t, p.ID, gotP.ID)
	require.Equal(t, time.Unix(1800086400, 0), sess.ExpiresAt)
	_, _, _, err = a.TestPreAuth(ctx, token, "forged", "web")
	require.ErrorIs(t, err, accounts.ErrInvalidCredentials)

	resp := gp.MD5Hex(challenge + gp.PersistChallenge(77))
	_, _, err = a.PersistPreAuth(ctx, token, 77, resp)
	require.NoError(t, err)
	_, _, err = a.PersistPreAuth(ctx, token, 78, resp)
	require.ErrorIs(t, err, accounts.ErrInvalidCredentials)

	_, _, err = a.PersistProfileAuth(ctx, p.ID, 77, gp.MD5Hex(gp.MD5Hex("secret1")+gp.PersistChallenge(77)))
	require.NoError(t, err)

	now = now.Add(25 * time.Hour)
	_, err = a.ProofPreAuth(ctx, token, c, "gp")
	require.ErrorIs(t, err, accounts.ErrInvalidCredentials, "expired")
}

func TestSigner(t *testing.T) {
	s, err := accounts.GenerateSigner(512)
	require.NoError(t, err)
	require.Equal(t, 512, s.Bits())
	sig := s.Sign([]byte("payload"))
	require.Len(t, sig, 64)
	require.True(t, s.Verify([]byte("payload"), sig))
	require.False(t, s.Verify([]byte("other"), sig))

	big, err := accounts.GenerateSigner(1024)
	require.NoError(t, err)
	h := sha1.Sum([]byte("payload"))
	require.NoError(t, rsa.VerifyPKCS1v15(big.PublicKey(), crypto.SHA1, h[:], big.Sign([]byte("payload"))),
		"matches crypto/rsa's PKCS#1 v1.5")

	dir := t.TempDir()
	pemPath := filepath.Join(dir, "preauth.pem")
	require.NoError(t, os.WriteFile(pemPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: s.MarshalPKCS1()}), 0o600))
	loaded, err := accounts.LoadSigner(pemPath)
	require.NoError(t, err)
	require.Equal(t, sig, loaded.Sign([]byte("payload")))
	b64Path := filepath.Join(dir, "preauth.b64")
	require.NoError(t, os.WriteFile(b64Path, []byte(base64.StdEncoding.EncodeToString(s.MarshalPKCS1())+"\n"), 0o600))
	loaded, err = accounts.LoadSigner(b64Path)
	require.NoError(t, err, "upstream's base64 DER setting")
	require.Equal(t, sig, loaded.Sign([]byte("payload")))
	_, err = accounts.ParseSigner([]byte("garbage"))
	require.Error(t, err)
}

func TestProfilesAndSuggestions(t *testing.T) {
	ctx := context.Background()
	a := newService(t, accounts.Options{})
	u, p, err := a.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "x", Nick: "aria", Uniquenick: "Aria", NamespaceID: 1})
	require.NoError(t, err)
	p2, err := a.NewProfile(ctx, u.ID, "aria2", "", 1)
	require.NoError(t, err)
	_, p3, err := a.Register(ctx, accounts.Registration{Email: "brom@mail", Password: "x", Nick: "brom", NamespaceID: 1})
	require.NoError(t, err)

	p3.Uniquenick = "aria"
	require.ErrorIs(t, a.UpdateProfile(ctx, p3), accounts.ErrUniquenickInUse)
	p3.Uniquenick = "Bromu"
	require.NoError(t, a.UpdateProfile(ctx, p3))
	p2.Nick = "ARIA"
	require.ErrorIs(t, a.UpdateProfile(ctx, p2), accounts.ErrNickInUse, "sibling with that nick")

	names, err := a.SuggestUniquenicks(ctx, "aria", 1, 5)
	require.NoError(t, err)
	require.Len(t, names, 5)
	require.NotContains(t, names, "aria")
	names, err = a.SuggestUniquenicks(ctx, "fresh", 1, 5)
	require.NoError(t, err)
	require.Equal(t, "fresh", names[0])

	require.NoError(t, a.DeleteProfile(ctx, p.ID))
	ps, err := a.ProfilesOfUser(ctx, u.ID, -1)
	require.NoError(t, err)
	require.Len(t, ps, 1)
	require.ErrorIs(t, a.DeleteProfile(ctx, ps[0].ID), accounts.ErrCannotDeleteLastProfile)

	u.Email = "brom@mail"
	require.ErrorIs(t, a.UpdateUser(ctx, u, ""), accounts.ErrUserExists)
	u.Email = "aria2@mail"
	require.NoError(t, a.UpdateUser(ctx, u, "newpass"))
	_, err = a.AuthUser(ctx, accounts.UserLookup{ID: u.ID}, "newpass")
	require.NoError(t, err)
}

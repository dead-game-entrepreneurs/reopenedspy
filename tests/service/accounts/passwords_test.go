package accounts_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

func vault(t *testing.T) *accounts.PasswordVault {
	t.Helper()
	v, err := accounts.NewPasswordVault(bytes.Repeat([]byte{7}, accounts.PasswordKeySize))
	require.NoError(t, err)
	return v
}

// gstats' \authp\ by profile ID proves MD5(password + challenge), as Black
// Hawk Down: Team Sabre sends it.
func TestPersistProofNeedsTheStoredPassword(t *testing.T) {
	ctx := context.Background()
	const challenge = "ABCDEF"
	proof := gp.MD5Hex("secret1" + challenge)

	plain := newService(t, accounts.Options{})
	_, p, err := plain.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "aria"})
	require.NoError(t, err)
	_, _, err = plain.PersistProfileAuthChallenge(ctx, p.ID, challenge, proof)
	require.ErrorIs(t, err, accounts.ErrInvalidCredentials, "MD5 alone cannot check this proof")

	sealed := newService(t, accounts.Options{Passwords: vault(t)})
	_, p, err = sealed.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "aria"})
	require.NoError(t, err)
	_, got, err := sealed.PersistProfileAuthChallenge(ctx, p.ID, challenge, proof)
	require.NoError(t, err)
	require.Equal(t, p.ID, got.ID)
	_, _, err = sealed.PersistProfileAuthChallenge(ctx, p.ID, challenge, gp.MD5Hex("wrong"+challenge))
	require.ErrorIs(t, err, accounts.ErrInvalidCredentials)
}

func TestPasswordIsRememberedAndReplaced(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemory()
	old, err := accounts.New(store, servicetest.Logger(), accounts.Options{})
	require.NoError(t, err)
	u, p, err := old.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "aria"})
	require.NoError(t, err)
	stored, _ := store.UserByID(ctx, u.ID)
	require.Empty(t, stored.PasswordEnc, "no vault, nothing sealed")

	a, err := accounts.New(store, servicetest.Logger(), accounts.Options{Passwords: vault(t)})
	require.NoError(t, err)
	// A check with the hex MD5 cannot recover the password; the plain one can.
	_, _, err = a.AuthProfile(ctx, p.ID, gp.MD5Hex("secret1"))
	require.NoError(t, err)
	stored, _ = store.UserByID(ctx, u.ID)
	require.Empty(t, stored.PasswordEnc)
	_, _, err = a.AuthNickEmail(ctx, accounts.NickEmail{Nick: "aria", Email: "aria@mail", NamespaceID: -1}, "secret1")
	require.NoError(t, err)
	_, _, err = a.PersistProfileAuthChallenge(ctx, p.ID, "XY", gp.MD5Hex("secret1XY"))
	require.NoError(t, err, "remembered at the plain-password login")

	require.NoError(t, a.UpdateUser(ctx, u, "secret2"))
	_, _, err = a.PersistProfileAuthChallenge(ctx, p.ID, "XY", gp.MD5Hex("secret2XY"))
	require.NoError(t, err, "a new password replaces the sealed copy")
	_, _, err = a.PersistProfileAuthChallenge(ctx, p.ID, "XY", gp.MD5Hex("secret1XY"))
	require.ErrorIs(t, err, accounts.ErrInvalidCredentials)
}

func TestLoadPasswordVault(t *testing.T) {
	dir := t.TempDir()
	hexKey := filepath.Join(dir, "hex")
	require.NoError(t, os.WriteFile(hexKey, []byte("0707070707070707070707070707070707070707070707070707070707070707\n"), 0o600))
	v, err := accounts.LoadPasswordVault(hexKey)
	require.NoError(t, err)
	pw, err := vault(t).Open(v.Seal("secret1"))
	require.NoError(t, err)
	require.Equal(t, "secret1", pw, "hex and raw keys agree")

	short := filepath.Join(dir, "short")
	require.NoError(t, os.WriteFile(short, []byte("abcd"), 0o600))
	_, err = accounts.LoadPasswordVault(short)
	require.Error(t, err)
}

// Re-registering with the same email and password stores the encrypted
// password even when the uniquenick is taken (how players of uniquenick
// games such as Black Hawk Down recover).
func TestReRegisterRemembersPassword(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemory()
	old, err := accounts.New(store, servicetest.Logger(), accounts.Options{})
	require.NoError(t, err)
	_, p, err := old.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "aria",
		Uniquenick: "AriaU", NamespaceID: 1})
	require.NoError(t, err)

	a, err := accounts.New(store, servicetest.Logger(), accounts.Options{Passwords: vault(t)})
	require.NoError(t, err)
	_, _, err = a.Register(ctx, accounts.Registration{Email: "aria@mail", Password: "secret1", Nick: "aria",
		Uniquenick: "AriaU", NamespaceID: 1})
	var inUse *accounts.InUseError
	require.ErrorAs(t, err, &inUse)
	_, _, err = a.PersistProfileAuthChallenge(ctx, p.ID, "XY", gp.MD5Hex("secret1XY"))
	require.NoError(t, err)
}

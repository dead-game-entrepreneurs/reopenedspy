package accounts

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// PasswordKeySize is the AES-256 key length.
const PasswordKeySize = 32

// PasswordVault encrypts passwords with the server's key (AES-256-GCM), for
// login proofs that need the password itself (docs/services/accounts.md#passwords).
type PasswordVault struct{ aead cipher.AEAD }

// NewPasswordVault returns a vault for a 32-byte key.
func NewPasswordVault(key []byte) (*PasswordVault, error) {
	if len(key) != PasswordKeySize {
		return nil, fmt.Errorf("accounts: password key must be %d bytes, not %d", PasswordKeySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &PasswordVault{aead: aead}, nil
}

// LoadPasswordVault reads a key file: 32 raw bytes, or 64 hex or base64
// characters (surrounding whitespace ignored).
func LoadPasswordVault(path string) (*PasswordVault, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) == PasswordKeySize {
		return NewPasswordVault(b)
	}
	text := strings.TrimSpace(string(b))
	if k, err := hex.DecodeString(text); err == nil {
		return NewPasswordVault(k)
	}
	if k, err := base64.StdEncoding.DecodeString(text); err == nil {
		return NewPasswordVault(k)
	}
	return nil, errors.New("accounts: password key file is not 32 bytes, hex or base64")
}

// Seal encrypts a password; the result is the nonce followed by the sealed text.
func (v *PasswordVault) Seal(password string) []byte {
	nonce := make([]byte, v.aead.NonceSize())
	rand.Read(nonce)
	return v.aead.Seal(nonce, nonce, []byte(password), nil)
}

// Open decrypts what Seal produced.
func (v *PasswordVault) Open(sealed []byte) (string, error) {
	n := v.aead.NonceSize()
	if len(sealed) < n {
		return "", errors.New("accounts: sealed password too short")
	}
	plain, err := v.aead.Open(nil, sealed[:n], sealed[n:], nil)
	return string(plain), err
}

// sealFor seals a plain password, or returns nil without a vault.
func (s *Service) sealFor(password string) []byte {
	if s.opts.Passwords == nil || password == "" {
		return nil
	}
	return s.opts.Passwords.Seal(password)
}

// rememberPassword stores the encrypted password after a check that saw the
// plain password (not its MD5) and found no copy yet. Failures only log.
func (s *Service) rememberPassword(ctx context.Context, u storage.User, password string) {
	if s.opts.Passwords == nil || len(u.PasswordEnc) > 0 || gp.MD5Hex(password) != u.PasswordMD5 {
		return
	}
	if err := s.store.SetUserPasswordEnc(ctx, u.ID, s.opts.Passwords.Seal(password)); err != nil {
		s.log.Warn("encrypted password not stored", "user_id", u.ID, "err", err)
	}
}

// password returns the user's plain password when it is stored encrypted.
func (s *Service) password(u storage.User) (string, bool) {
	if s.opts.Passwords == nil || len(u.PasswordEnc) == 0 {
		return "", false
	}
	pw, err := s.opts.Passwords.Open(u.PasswordEnc)
	if err != nil {
		s.log.Warn("encrypted password unreadable", "user_id", u.ID)
		return "", false
	}
	return pw, true
}

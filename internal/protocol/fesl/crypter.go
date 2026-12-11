package fesl

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
)

// StringCrypter seals saved logins (encryptedInfo) as upstream's core/SSL
// StringCrypter: RSA PKCS #1 v1.5 over the text and its NUL, then base64.
type StringCrypter struct{ key *rsa.PrivateKey }

// ErrCrypt reports a string that does not decrypt.
var ErrCrypt = errors.New("fesl: encrypted string does not decrypt")

// LoadStringCrypter reads a PEM RSA private key (PKCS #1 or PKCS #8).
func LoadStringCrypter(path string) (*StringCrypter, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("fesl: string crypter key: %w", err)
	}
	return NewStringCrypter(b)
}

// NewStringCrypter parses a PEM RSA private key.
func NewStringCrypter(keyPEM []byte) (*StringCrypter, error) {
	for rest := keyPEM; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return nil, errors.New("fesl: no RSA private key in the string crypter key")
		}
		switch block.Type {
		case "RSA PRIVATE KEY":
			k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
			if err != nil {
				return nil, errors.New("fesl: unreadable string crypter key")
			}
			return &StringCrypter{k}, nil
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			rk, ok := k.(*rsa.PrivateKey)
			if err != nil || !ok {
				return nil, errors.New("fesl: unreadable string crypter key")
			}
			return &StringCrypter{rk}, nil
		}
	}
}

// Encrypt seals s (which must fit the key, 116 bytes for 1024 bits).
func (c *StringCrypter) Encrypt(s string) (string, error) {
	out, err := rsa.EncryptPKCS1v15(rand.Reader, &c.key.PublicKey, append([]byte(s), 0))
	if err != nil {
		return "", fmt.Errorf("fesl: encrypt: %w", err)
	}
	return base64.StdEncoding.EncodeToString(out), nil
}

// Decrypt opens a sealed string, up to its first NUL.
func (c *StringCrypter) Decrypt(s string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(strings.TrimSpace(s), "="))
	}
	if err != nil {
		return "", ErrCrypt
	}
	out, err := rsa.DecryptPKCS1v15(nil, c.key, raw)
	if err != nil {
		return "", ErrCrypt
	}
	text, _, _ := strings.Cut(string(out), "\x00")
	return text, nil
}

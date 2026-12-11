package stats

import (
	"crypto/aes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
)

// crypterKey: EACrypter.js's table-driven decryption is AES-128 under this
// key (its round keys are stored as little-endian words; tests check it).
var crypterKey = []byte{
	0x4c, 0xbb, 0x56, 0xaa, 0x78, 0x00, 0x00, 0xc3, 0x65, 0xff, 0xef, 0x44, 0x23, 0x12, 0x2c, 0x2c,
}

// DecodeAuth is EACrypter.DecodeBuffer: base64 with "]" for "/", "[" for
// "+" and "_" for "=", decoded leniently as Node's Buffer.from(s, "base64").
func DecodeAuth(s string) []byte {
	s = strings.NewReplacer("]", "/", "[", "+", "_", "=").Replace(s)
	var clean strings.Builder
	for _, c := range s {
		switch {
		case c == '=':
			goto done
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
			clean.WriteRune(c)
		case c == '-':
			clean.WriteByte('+')
		case c == '_':
			clean.WriteByte('/')
		}
	}
done:
	b := clean.String()
	if len(b)%4 == 1 {
		b = b[:len(b)-1]
	}
	out, _ := base64.RawStdEncoding.DecodeString(b)
	return out
}

// ErrShortAuth reports an auth parameter under one cipher block.
var ErrShortAuth = errors.New("bf2142 stats: auth block too short")

// DecryptAuth is EACrypter.DecryptBlock on the first 16 bytes.
func DecryptAuth(b []byte) ([]byte, error) {
	if len(b) < aes.BlockSize {
		return nil, ErrShortAuth
	}
	c, _ := aes.NewCipher(crypterKey)
	out := make([]byte, aes.BlockSize)
	c.Decrypt(out, b[:aes.BlockSize])
	return out, nil
}

// EncryptAuth is the inverse, for tests and tools: a block with the
// profile ID at offset 8, encoded as the game sends it.
func EncryptAuth(block []byte) string {
	c, _ := aes.NewCipher(crypterKey)
	out := make([]byte, aes.BlockSize)
	c.Encrypt(out, block)
	s := base64.StdEncoding.EncodeToString(out)
	return strings.NewReplacer("/", "]", "+", "[", "=", "_").Replace(s)
}

// AuthProfileID returns the profile ID inside a decrypted auth block.
func AuthProfileID(block []byte) uint32 { return binary.LittleEndian.Uint32(block[8:12]) }

// Package gscert is the GameSpy login certificate (AuthService's
// <certificate>): its signed byte layout, MD5 RSA signature and key files.
package gscert

import (
	"bytes"
	"crypto"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"
)

// KeyBits is the size of generated keys: the SDK expects 128-byte signatures.
const KeyBits = 1024

// Certificate is a login certificate. Integers are packed as 32-bit
// little-endian values (Python struct "I") in the signed bytes.
type Certificate struct {
	Length, Version                                     uint32
	PartnerCode, NamespaceID, UserID, ProfileID, Expire uint32
	ProfileNick, UniqueNick, CDKeyHash                  string
	PeerModulus, PeerExponent                           []byte
	ServerData                                          []byte
	Signature                                           []byte
}

// SignedBytes is the buffer the signature covers (CryptoWriter.generate_signature).
func (c *Certificate) SignedBytes() []byte {
	var b bytes.Buffer
	for _, v := range []uint32{c.Length, c.Version, c.PartnerCode, c.NamespaceID, c.UserID, c.ProfileID, c.Expire} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString(c.ProfileNick)
	b.WriteString(c.UniqueNick)
	b.WriteString(c.CDKeyHash)
	b.Write(c.PeerModulus)
	b.Write(c.PeerExponent)
	b.Write(c.ServerData)
	return b.Bytes()
}

// Sign sets Signature: PKCS#1 v1.5 over the MD5 of SignedBytes.
func (c *Certificate) Sign(key *rsa.PrivateKey) error {
	sum := md5.Sum(c.SignedBytes())
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.MD5, sum[:])
	if err != nil {
		return err
	}
	c.Signature = sig
	return nil
}

// Verify checks Signature with an MD5 or SHA-1 digest, as Python rsa.verify
// accepts either.
func (c *Certificate) Verify(pub *rsa.PublicKey) bool {
	if pub == nil {
		return false
	}
	data := c.SignedBytes()
	m := md5.Sum(data)
	if rsa.VerifyPKCS1v15(pub, crypto.MD5, m[:], c.Signature) == nil {
		return true
	}
	s := sha1.Sum(data)
	return rsa.VerifyPKCS1v15(pub, crypto.SHA1, s[:], c.Signature) == nil
}

// EvenHex is Python's hex(n) without "0x", left-padded to an even length.
func EvenHex(n *big.Int) string {
	s := n.Text(16)
	if len(s)%2 == 1 {
		s = "0" + s
	}
	return s
}

// PeerKey is the key pair handed to clients for peer authentication.
type PeerKey struct {
	Modulus, Exponent, Private string // even-length lowercase hex
}

// NewPeerKey returns the hex forms of key's modulus, exponent and private exponent.
func NewPeerKey(key *rsa.PrivateKey) PeerKey {
	return PeerKey{
		Modulus:  EvenHex(key.N),
		Exponent: EvenHex(big.NewInt(int64(key.E))),
		Private:  EvenHex(key.D),
	}
}

// LoadPrivateKey reads a PEM RSA key (PKCS#1 or PKCS#8).
func LoadPrivateKey(path string) (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("gscert: %s: no PEM block", path)
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("gscert: %s: not an RSA private key", path)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("gscert: %s: not an RSA private key", path)
	}
	return rk, nil
}

// LoadOrGenerate loads path, or generates an ephemeral key when path is empty.
func LoadOrGenerate(path string) (key *rsa.PrivateKey, generated bool, err error) {
	if strings.TrimSpace(path) != "" {
		key, err = LoadPrivateKey(path)
		return key, false, err
	}
	key, err = rsa.GenerateKey(rand.Reader, KeyBits)
	return key, true, err
}

// DecryptPassword decrypts the hex PKCS#1 v1.5 password field.
func DecryptPassword(key *rsa.PrivateKey, hexText string) (string, error) {
	data, err := hex.DecodeString(strings.TrimSpace(hexText))
	if err != nil {
		return "", err
	}
	plain, err := rsa.DecryptPKCS1v15(nil, key, data)
	if err != nil {
		return "", errors.New("gscert: password does not decrypt")
	}
	return string(plain), nil
}

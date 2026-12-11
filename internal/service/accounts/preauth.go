package accounts

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
)

// Signer signs pre-auth tokens with RSA PKCS#1 v1.5 over SHA-1, as upstream's
// PresencePreAuthProvider. It is implemented on math/big because Go's
// crypto/rsa refuses the 512-bit keys GP's 255-byte token field needs.
type Signer struct {
	n, d, p, q *big.Int
	e          int
	size       int
}

// sha1Prefix is the DER DigestInfo header for SHA-1 (RFC 8017 9.2).
var sha1Prefix = []byte{0x30, 0x21, 0x30, 0x09, 0x06, 0x05, 0x2b, 0x0e, 0x03, 0x02, 0x1a, 0x05, 0x00, 0x04, 0x14}

// GenerateSigner makes a new key of bits bits (ReOpenedSpy uses 512).
func GenerateSigner(bits int) (*Signer, error) {
	if bits < 384 || bits%2 != 0 {
		return nil, fmt.Errorf("accounts: unsupported pre-auth key size %d", bits)
	}
	e := big.NewInt(65537)
	one := big.NewInt(1)
	for {
		p, err := rand.Prime(rand.Reader, bits/2)
		if err != nil {
			return nil, err
		}
		q, err := rand.Prime(rand.Reader, bits/2)
		if err != nil {
			return nil, err
		}
		n := new(big.Int).Mul(p, q)
		if p.Cmp(q) == 0 || n.BitLen() != bits {
			continue
		}
		phi := new(big.Int).Mul(new(big.Int).Sub(p, one), new(big.Int).Sub(q, one))
		d := new(big.Int).ModInverse(e, phi)
		if d == nil {
			continue
		}
		return &Signer{n: n, d: d, p: p, q: q, e: 65537, size: (bits + 7) / 8}, nil
	}
}

type pkcs1Key struct {
	Version               int
	N                     *big.Int
	E                     int
	D, P, Q, Dp, Dq, Qinv *big.Int
	Other                 []asn1.RawValue `asn1:"optional"`
}

type pkcs8Key struct {
	Version    int
	Algorithm  pkix.AlgorithmIdentifier
	PrivateKey []byte
}

// ParseSigner reads a PKCS#1 or PKCS#8 RSA private key as PEM, as base64 DER
// (upstream's PresencePreAuthPrivateKey setting) or as raw DER.
func ParseSigner(data []byte) (*Signer, error) {
	der := data
	if block, _ := pem.Decode(data); block != nil {
		der = block.Bytes
	} else if b, err := base64.StdEncoding.DecodeString(string(bytes.Join(bytes.Fields(data), nil))); err == nil {
		der = b
	}
	var k pkcs1Key
	if _, err := asn1.Unmarshal(der, &k); err != nil || k.N == nil {
		var p8 pkcs8Key
		if _, err := asn1.Unmarshal(der, &p8); err != nil {
			return nil, errors.New("accounts: pre-auth key is not an RSA private key")
		}
		if _, err := asn1.Unmarshal(p8.PrivateKey, &k); err != nil || k.N == nil {
			return nil, errors.New("accounts: pre-auth key is not an RSA private key")
		}
	}
	if k.N.Sign() <= 0 || k.D == nil || k.D.Sign() <= 0 || k.E < 3 {
		return nil, errors.New("accounts: pre-auth key is invalid")
	}
	return &Signer{n: k.N, d: k.D, p: k.P, q: k.Q, e: k.E, size: (k.N.BitLen() + 7) / 8}, nil
}

// LoadSigner reads a key file for ParseSigner.
func LoadSigner(path string) (*Signer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseSigner(data)
}

// MarshalPKCS1 encodes the key as PKCS#1 DER, for writing a key file.
func (s *Signer) MarshalPKCS1() []byte {
	k := pkcs1Key{N: s.n, E: s.e, D: s.d, P: s.p, Q: s.q}
	one := big.NewInt(1)
	if s.p != nil && s.q != nil && s.p.Sign() > 0 && s.q.Sign() > 0 {
		k.Dp = new(big.Int).Mod(s.d, new(big.Int).Sub(s.p, one))
		k.Dq = new(big.Int).Mod(s.d, new(big.Int).Sub(s.q, one))
		k.Qinv = new(big.Int).ModInverse(s.q, s.p)
	}
	for _, v := range []**big.Int{&k.P, &k.Q, &k.Dp, &k.Dq, &k.Qinv} {
		if *v == nil {
			*v = new(big.Int)
		}
	}
	der, _ := asn1.Marshal(k)
	return der
}

// Bits is the modulus size.
func (s *Signer) Bits() int { return s.n.BitLen() }

// PublicKey is the verification key.
func (s *Signer) PublicKey() *rsa.PublicKey { return &rsa.PublicKey{N: s.n, E: s.e} }

func (s *Signer) encode(data []byte) []byte {
	h := sha1.Sum(data)
	t := append(append([]byte{}, sha1Prefix...), h[:]...)
	em := make([]byte, s.size)
	em[1] = 1
	for i := 2; i < s.size-len(t)-1; i++ {
		em[i] = 0xff
	}
	copy(em[s.size-len(t):], t)
	return em
}

// Sign is RSASSA-PKCS1-v1_5 with SHA-1.
func (s *Signer) Sign(data []byte) []byte {
	m := new(big.Int).SetBytes(s.encode(data))
	return new(big.Int).Exp(m, s.d, s.n).FillBytes(make([]byte, s.size))
}

// Verify checks a Sign signature.
func (s *Signer) Verify(data, sig []byte) bool {
	if len(sig) != s.size {
		return false
	}
	m := new(big.Int).Exp(new(big.Int).SetBytes(sig), big.NewInt(int64(s.e)), s.n)
	return bytes.Equal(m.FillBytes(make([]byte, s.size)), s.encode(data))
}

package fesl_test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/fesl"
)

func TestEncodeAndRead(t *testing.T) {
	b := fesl.Encode(fesl.TypeFsys, fesl.ReplyFlag|1, "TXN=Hello\n")
	want := append([]byte("fsys\x80\x00\x00\x01\x00\x00\x00\x17"), []byte("TXN=Hello\n\x00")...)
	require.Equal(t, want, b)

	p, err := fesl.Read(bytes.NewReader(b))
	require.NoError(t, err)
	require.Equal(t, fesl.TypeFsys, p.Type)
	require.Equal(t, uint32(0x80000001), p.ID)
	require.Equal(t, "TXN=Hello\n\x00", string(p.Body))
	require.Equal(t, "fsys", fesl.TypeName(p.Type))
	require.Equal(t, "dobj", fesl.TypeName(fesl.TypeDobj))

	_, err = fesl.Read(bytes.NewReader([]byte("acct\x00\x00\x00\x00\x00\x00\x00\x05")))
	require.ErrorContains(t, err, "packet length 5")
	_, err = fesl.Read(bytes.NewReader([]byte("acct\x00\x00\x00\x00\x00\x01\x00\x00")))
	require.ErrorContains(t, err, "packet length")
}

func TestParse(t *testing.T) {
	f := fesl.Parse([]byte("TXN=Login\nname=Val=ue\nname=second\nflag\nTID=12abc\n\x00"))
	require.Equal(t, "Login", f.Value("TXN"))
	require.Equal(t, "Val=ue", f.Value("name"), "the first key wins; the value runs to the end of the line")
	require.True(t, f.Has("flag"))
	require.Equal(t, "", f.Value("flag"))
	require.Equal(t, 12, f.Int("TID"))
	require.Equal(t, 0, f.Int("missing"))
	require.Equal(t, 4, f.Len())
}

func TestAtoi(t *testing.T) {
	for in, want := range map[string]int{"": 0, "42": 42, " -7x": -7, "+3": 3, "abc": 0, "99999999999": 1<<31 - 1, "-99999999999": -1 << 31} {
		require.Equal(t, want, fesl.Atoi(in), in)
	}
}

func TestBuilder(t *testing.T) {
	var b fesl.Builder
	b.Add("TXN", "GetTos").Add("TID", 3).Quoted("tos", "text")
	require.Equal(t, "TXN=GetTos\nTID=3\ntos=\"text\"\n", b.String())
}

func TestURLEncoding(t *testing.T) {
	require.Equal(t, "May-%201-08%2008%3A30%3A52%20UTC", fesl.URLEncode("May- 1-08 08:30:52 UTC"))
	require.Equal(t, "a-b.c_d~e%2B%2F%3D", fesl.URLEncode("a-b.c_d~e+/="))
	require.Equal(t, "a+b/=%zz%4", fesl.URLDecode("a+b%2F%3d%zz%4"))
}

func TestFormatTime(t *testing.T) {
	require.Equal(t, "May- 1-08 08:30:52 UTC", fesl.FormatTime(time.Date(2008, 5, 1, 8, 30, 52, 0, time.UTC), "UTC"))
	require.Equal(t, "Dec-10-26 23:04:05 GMT", fesl.FormatTime(time.Date(2026, 12, 10, 23, 4, 5, 0, time.UTC), "GMT"))
	// %g is the ISO week-based year: 1 January 2027 is in week 53 of 2026.
	require.Equal(t, "Jan- 1-26 00:00:00 GMT", fesl.FormatTime(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), "GMT"))
}

func TestStringCrypter(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	c, err := fesl.NewStringCrypter(keyPEM)
	require.NoError(t, err)
	sealed, err := c.Encrypt(`\name\Alpha\password\secret`)
	require.NoError(t, err)
	require.Len(t, sealed, 172) // base64 of one 128-byte RSA block
	text, err := c.Decrypt(sealed)
	require.NoError(t, err)
	require.Equal(t, `\name\Alpha\password\secret`, text)

	_, err = c.Decrypt("bm90IHNlYWxlZA==")
	require.ErrorIs(t, err, fesl.ErrCrypt)
	_, err = fesl.NewStringCrypter([]byte("nothing"))
	require.Error(t, err)

	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	c8, err := fesl.NewStringCrypter(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))
	require.NoError(t, err)
	text, err = c8.Decrypt(sealed)
	require.NoError(t, err)
	require.Equal(t, `\name\Alpha\password\secret`, text)
}

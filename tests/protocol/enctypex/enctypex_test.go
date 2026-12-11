package enctypex_test

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/enctypex"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

// Vectors from an independent transliteration of upstream sb_crypt.cpp
// (GOACryptInit, GOAEncrypt) and V2Peer::setupCryptHeader.
func TestKnownAnswers(t *testing.T) {
	var c enctypex.Cipher
	c.Init([]byte{1, 2, 3, 4, 5, 6, 7, 8})
	b := []byte("hello server list")
	c.Encrypt(b)
	assert.Equal(t, "2a39631537e0342f2359ea4f29e5f6ddb5", hex.EncodeToString(b))

	var chal [8]byte
	copy(chal[:], []byte{1, 2, 3, 4, 5, 6, 7, 8})
	serv := make([]byte, 25)
	for i := range serv {
		serv[i] = byte(100 + i)
	}
	key := enctypex.ListKey(chal, "HA6zkS", serv)
	assert.Equal(t, "7c0e60771b61196b", hex.EncodeToString(key[:]))

	var c2 enctypex.Cipher
	c2.Init(key[:])
	data := make([]byte, 0, 30)
	for range 3 {
		data = append(data, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9)
	}
	c2.Encrypt(data)
	assert.Equal(t, unhex(t, "93b7b7198267a76175826702d635ffb22c8eaa99fc3260f69f0641364c86"), data)
}

func TestRoundTrip(t *testing.T) {
	var enc, dec enctypex.Cipher
	enc.Init([]byte("8bytekey"))
	dec.Init([]byte("8bytekey"))
	msg := []byte("a much longer message that crosses several shuffles of the deck")
	b := append([]byte(nil), msg...)
	enc.Encrypt(b[:10])
	enc.Encrypt(b[10:])
	assert.NotEqual(t, msg, b)
	dec.Decrypt(b)
	assert.Equal(t, msg, b)
}

func TestZeroCipherPassesThrough(t *testing.T) {
	var c enctypex.Cipher
	b := []byte{3, 3, 9}
	c.Encrypt(b)
	assert.Equal(t, []byte{3, 3, 9}, b)
}

func TestHeader(t *testing.T) {
	var cc [10]byte
	var sc [25]byte
	cc[1] = 0xff
	h := enctypex.Header(cc, sc, false)
	require.Len(t, h, enctypex.HeaderLen)
	assert.Equal(t, byte(10^0xEC), h[0])
	assert.Equal(t, byte(0x7f), h[2])
	assert.Equal(t, byte(25^0xEA), h[11])
	cc[1] = 0
	assert.Equal(t, byte(0x80), enctypex.Header(cc, sc, true)[2])
}

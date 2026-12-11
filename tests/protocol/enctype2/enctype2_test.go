package enctype2_test

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/enctype2"
)

// Vector from an independent transliteration of upstream gutil.cpp
// (init_crypt_key, crypt_docrypt): key 00..0c, data 00..c7.
const want = "e6aada0fdc8290c866929cbb76dd8a9049c626de46ad97d51ed56e5e0dcca65d95d17701ea650acdaa83e6b4c5b9b6" +
	"65760ebc5d0f72e5175975b2f3ac241ac9231ea2f9a06e5a71d916c22f4eda6d110b00b065e895862b4cba4da40216fdbe" +
	"3f0cffc96102d51686dee90972b7b459a3ce22f59c3f1ff58a84681a4ca41f398259eb7560c7daeefc6798202825b765e9" +
	"dfd05c59116559757f4a58eec046de8187590caad24459f12fdcf77e9f66e15201d791726e0ddccfe803e4a4bcbb007c04" +
	"6553335362b6"

func data() []byte {
	b := make([]byte, 200)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

func key() []byte {
	k := make([]byte, 13)
	for i := range k {
		k[i] = byte(i)
	}
	return k
}

func TestKnownAnswer(t *testing.T) {
	b := data()
	enctype2.New(key()).XOR(b)
	assert.Equal(t, want, hex.EncodeToString(b))
}

func TestChunkingAndRoundTrip(t *testing.T) {
	b := data()
	c := enctype2.New(key())
	c.XOR(b[:7])
	c.XOR(b[7:100])
	c.XOR(b[100:])
	assert.Equal(t, want, hex.EncodeToString(b))
	enctype2.New(key()).XOR(b)
	assert.Equal(t, data(), b)
}

func TestHeader(t *testing.T) {
	h := enctype2.Header(key(), "HA6zkS")
	assert.Len(t, h, 14)
	assert.Equal(t, byte(13^0xEC), h[0])
	assert.Equal(t, byte(0^'H'), h[1])
	assert.Equal(t, byte(6), h[7], "bytes past the secret key are sent as is")
}

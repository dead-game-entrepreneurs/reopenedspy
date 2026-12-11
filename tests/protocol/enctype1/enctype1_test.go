package enctype1_test

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/enctype1"
)

func random() []byte {
	r := make([]byte, enctype1.RandomLen)
	for i := range r {
		r[i] = byte(i*7 + 3)
	}
	return r
}

func plain() []byte {
	return []byte(strings.Repeat(`\ip\192.0.2.1:6500`, 8) + `\final\`)
}

// Vector from an independent transliteration of upstream
// enctype1_helper.cpp, enctype1_encoder.cpp and enctype_shared.cpp.
const want = "000000d12ada8f969da4abb2b9c0c7ced5dce31f26041f3b000410574a5d6c07008105ea030a1118f1f8ff060d141b22" +
	"2930373e454c535a6168c96a8a9c5c7b7da85f8cf2960d87a6a5455311d0ed98ec697376f0783257f23c5e3b1a7b844ffc" +
	"f6a6d870442c78d84ea5daacf7adf51d71fb10bda765d9eb934c0657362f88b5101b04ab91f679eba4477bdf77fa54352e" +
	"8863c1816ad60a0f56712b9f2f45ab9a4f4e9611506ad1fa569c12e584c885f59de592c38cf39fa37a00d7fa733ee9cbed" +
	"b78715a1678d3e8c3b1e2eef87cc"

func TestKnownAnswer(t *testing.T) {
	out, err := enctype1.Encode("Aq3Z9x", plain(), bytes.NewReader(random()))
	require.NoError(t, err)
	assert.Equal(t, want, hex.EncodeToString(out))
}

func TestDecode(t *testing.T) {
	out, err := enctype1.Encode("Aq3Z9x", plain(), bytes.NewReader(random()))
	require.NoError(t, err)
	got, err := enctype1.Decode("Aq3Z9x", out)
	require.NoError(t, err)
	assert.Equal(t, plain(), got)

	for _, n := range []int{0, 5, 33, 34, 35} {
		msg := bytes.Repeat([]byte{'x'}, n)
		out, err := enctype1.Encode("abcdef", append([]byte(nil), msg...), bytes.NewReader(random()))
		require.NoError(t, err)
		assert.Len(t, out, enctype1.HeaderLen+n)
		got, err := enctype1.Decode("abcdef", out)
		require.NoError(t, err)
		assert.Equal(t, string(msg), string(got), "length %d", n)
	}
	_, err = enctype1.Decode("abcdef", []byte{1, 2, 3})
	assert.Error(t, err)
}

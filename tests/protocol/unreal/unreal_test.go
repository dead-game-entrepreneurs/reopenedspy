package unreal_test

import (
	"bufio"
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/unreal"
)

func TestCompactIntKnownBytes(t *testing.T) {
	cases := []struct {
		v    int
		wire []byte
	}{
		{0, []byte{0x00}},
		{10, []byte{0x0a}},
		{63, []byte{0x3f}},
		{64, []byte{0x40, 0x01}},
		{930, []byte{0x62, 0x0e}},
		{8191, []byte{0x7f, 0x7f}},
		{8192, []byte{0x40, 0x80, 0x01}},
		{-5, []byte{0x85}},
		{-100, []byte{0xe4, 0x01}},
		{1 << 30, []byte{0x40, 0x80, 0x80, 0x80, 0x08}},
	}
	for _, c := range cases {
		w := new(unreal.Writer).CompactInt(c.v)
		assert.Equal(t, c.wire, w.Bytes(), "write %d", c.v)
		r := unreal.NewReader(c.wire)
		assert.Equal(t, c.v, r.CompactInt(), "read %d", c.v)
		assert.Zero(t, r.Remaining())
		assert.False(t, r.Short())
	}
}

func TestStrings(t *testing.T) {
	w := new(unreal.Writer).String("111111111")
	assert.Equal(t, append([]byte{0x0a}, []byte("111111111\x00")...), w.Bytes())

	r := unreal.NewReader(w.Bytes())
	assert.Equal(t, "111111111", r.String(false))

	// Colour codes are 0x1B and three colour bytes.
	coloured := append([]byte{0x0c, 0x1b, 0xff, 0x00, 0x00}, []byte("Red\x1b\x01\x02\x03")...)
	coloured = append(coloured, 0x00)
	assert.Equal(t, "Red", unreal.NewReader(coloured).String(true))
	assert.Equal(t, "\x1b\xff\x00\x00Red\x1b\x01\x02\x03", unreal.NewReader(coloured).String(false))

	// Negative lengths are UTF-16LE; characters past Latin-1 become '?'.
	uni := []byte{0x84, 'A', 0, 0xe9, 0, 0x3a, 0x04, 0, 0}
	r = unreal.NewReader(append(uni, 0x07))
	assert.Equal(t, "A\xe9?", r.String(false))
	assert.Equal(t, byte(7), r.Byte())

	// A length past the end yields "" and leaves the rest unread.
	r = unreal.NewReader([]byte{0x10, 'a', 'b'})
	assert.Equal(t, "", r.String(false))
	assert.Equal(t, 2, r.Remaining())
}

func TestShortReadsReturnZero(t *testing.T) {
	r := unreal.NewReader([]byte{1, 2})
	assert.Equal(t, uint32(0), r.Uint32())
	assert.True(t, r.Short())
	assert.Equal(t, uint16(0x0201), r.Uint16())
	assert.Equal(t, byte(0), r.Byte())
}

func TestFrames(t *testing.T) {
	framed := unreal.Frame([]byte{0xaa, 0xbb})
	assert.Equal(t, []byte{2, 0, 0, 0, 0xaa, 0xbb}, framed)

	in := bufio.NewReader(bytes.NewReader(append(framed, 0, 0, 0, 0)))
	body, err := unreal.ReadFrame(in, unreal.MaxFrame)
	require.NoError(t, err)
	assert.Equal(t, []byte{0xaa, 0xbb}, body)
	body, err = unreal.ReadFrame(in, unreal.MaxFrame)
	require.NoError(t, err)
	assert.Empty(t, body)

	_, err = unreal.ReadFrame(bufio.NewReader(bytes.NewReader([]byte{1, 0, 1, 0})), unreal.MaxFrame)
	assert.ErrorIs(t, err, unreal.ErrFrameTooLarge)
}

func TestCDKeyChallenge(t *testing.T) {
	assert.Equal(t, "d41d8cd98f00b204e9800998ecf8427e", unreal.CDKeyHash(""))
	assert.Equal(t, unreal.CDKeyHash("KEY111111111"), unreal.CDKeyResponse("KEY", "111111111"))
}

func TestLatin1(t *testing.T) {
	assert.Equal(t, "plain", unreal.Latin1("plain"))
	assert.Equal(t, "café", unreal.Latin1("caf\xe9"))
}

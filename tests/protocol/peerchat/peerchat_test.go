package peerchat_test

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/peerchat"
)

func unhex(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

// Vectors from an independent transliteration of gs_peerchat.cpp.
func TestCipherKnownAnswer(t *testing.T) {
	c := peerchat.NewCipher([]byte("0123456789abcdef"), []byte("HA6zkS"))
	b := []byte("NICK tester\r\n")
	c.Crypt(b)
	assert.Equal(t, unhex(t, "cae7aca4920181555605979284"), b)
	b = []byte("USER x\r\n")
	c.Crypt(b)
	assert.Equal(t, unhex(t, "723f2bf398ff5050"), b, "the stream continues across calls")

	c = peerchat.NewCipher([]byte("ABCDEFGHIJKLMNOP"), []byte("2ozFrM"))
	b = make([]byte, 32)
	c.Crypt(b)
	assert.Equal(t, unhex(t, "9ce0a39479e2daf79c31b1939dd066f7efe69b199bab5f0841bfb1470d26a79b"), b)
}

func TestCipherRoundTrip(t *testing.T) {
	enc := peerchat.NewCipher([]byte("ABCDEFGHIJKLMNOP"), []byte("key\x00ignored"))
	dec := peerchat.NewCipher([]byte("ABCDEFGHIJKLMNOP"), []byte("key"))
	b := []byte("PRIVMSG #room :hello")
	enc.Crypt(b)
	assert.NotEqual(t, "PRIVMSG #room :hello", string(b))
	dec.Crypt(b)
	assert.Equal(t, "PRIVMSG #room :hello", string(b), "the key stops at a NUL")
}

func TestMatch(t *testing.T) {
	cases := []struct {
		mask, name string
		want       bool
	}{
		{"*", "#anything", true},
		{"#gsp!*", "#GSP!gmtest!abc", true},
		{"#gsp!?mtest", "#gsp!gmtest", true},
		{"#gsp!?mtest", "#gsp!mtest", false},
		{"a*c", "abbbc", true},
		{"a*c", "abbbd", false},
		{"*c", "c", true},
		{"a_b", "a b", true},
		{"abc", "ab", false},
		{"ab", "abc", false},
		{"", "", true},
		{"*x*", "aaxbb", true},
		{"198.51.100.*", "198.51.100.7", true},
		{"*@198.51.100.*", "nick!user@198.51.100.7", true},
		{"*@198.51.100.*", "198.51.100.7", false},
		{"*!user@*", "nick!user@203.0.113.1", true},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, peerchat.Match(c.mask, c.name), "%q vs %q", c.mask, c.name)
	}
	assert.True(t, peerchat.MatchName("*@x", "a@b@x"))
	assert.False(t, peerchat.Match("*@x", "a@b@x"), "Match skips only to the first @")
}

func TestNamesAndLines(t *testing.T) {
	assert.True(t, peerchat.ValidNick("Tester"))
	assert.True(t, peerchat.ValidNick("9lives"), "upstream allows a leading digit")
	assert.True(t, peerchat.ValidNick("a!b"), "only the leading character run is checked")
	assert.False(t, peerchat.ValidNick("*"))
	assert.False(t, peerchat.ValidNick("#chan"))
	assert.False(t, peerchat.ValidNick("@op"))
	assert.False(t, peerchat.ValidNick("!x"))
	assert.False(t, peerchat.ValidNick("abcdefghijabcdefghijabcdefghijabc"))

	assert.True(t, peerchat.ValidChannel("#GSP!gmtest"))
	assert.True(t, peerchat.ValidChannel("#GPG!12"))
	assert.False(t, peerchat.ValidChannel("#!x"))
	assert.False(t, peerchat.ValidChannel("room"))
	assert.False(t, peerchat.ValidChannel("#"))

	assert.Equal(t, "PRIVMSG #a :hithere", peerchat.Clean("PRIVMSG #a :hi\tthere\r"))
	f := peerchat.Fields("PRIVMSG  #a :hi  there")
	assert.Equal(t, []string{"PRIVMSG", "#a", ":hi", "there"}, f)
	assert.Equal(t, "hi there", peerchat.Trailing(f, 2))
	assert.Equal(t, "#a", peerchat.Trailing(f, 1))
	assert.Equal(t, "", peerchat.Trailing(f, 9))
	assert.Equal(t, ":", peerchat.StripColon(":"))
	assert.Equal(t, `\a\b`, peerchat.StripColon(`:\a\b`))
}

func TestKV(t *testing.T) {
	p := peerchat.ParseKV(`\a\1\b\\a\3\c`)
	assert.Equal(t, []peerchat.Pair{{Key: "a", Value: "1"}, {Key: "b", Value: ""}, {Key: "c", Value: ""}}, p,
		"the first a wins and a trailing key has an empty value")
	assert.Equal(t, []peerchat.Pair{{Key: "a", Value: "1"}}, peerchat.ParseKV(`a\1\`))
	assert.Empty(t, peerchat.ParseKV(`\`))
	assert.Equal(t, []string{"b_flags", "x"}, peerchat.KeyList(`\b_flags\\x\b_flags`))
	assert.Equal(t, `\1\\c`, peerchat.Values([]peerchat.Pair{{Key: "a", Value: "1"}, {Key: "b"}, {Key: "x", Value: "c"}}))
	assert.Equal(t, `\a\1\b\`, peerchat.Format([]peerchat.Pair{{Key: "a", Value: "1"}, {Key: "b"}}))
}

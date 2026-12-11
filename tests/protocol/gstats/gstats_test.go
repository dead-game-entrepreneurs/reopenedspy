package gstats_test

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
)

func TestEncodeKnownAnswer(t *testing.T) {
	// "\lc\1" XOR "GameS", then the plain terminator.
	want := append([]byte{0x1b, 0x0d, 0x0e, 0x39, 0x62}, `\final\`...)
	require.Equal(t, want, gstats.Encode([]byte(`\lc\1`)))
}

func TestXORSkipsFinalAndRestartsKey(t *testing.T) {
	b := []byte(`\lc\1\final\\lc\1`)
	gstats.XOR(b)
	first := gstats.Encode([]byte(`\lc\1`))
	require.Equal(t, append(first, first[:5]...), b)
	gstats.XOR(b)
	require.Equal(t, `\lc\1\final\\lc\1`, string(b))
}

func TestReadMessageSplitsStream(t *testing.T) {
	m1 := []byte(`\auth\\gamename\gmtest\response\abc\port\0\id\1`)
	m2 := []byte("\\setpd\\\\length\\9\\data\\a\\b\\c\x00\xff\x01\\")
	stream := append(gstats.Encode(m1), gstats.Encode(m2)...)
	r := bufio.NewReaderSize(&slowReader{data: stream}, 16)
	got, err := gstats.ReadMessage(r, gstats.MaxMessage)
	require.NoError(t, err)
	require.Equal(t, m1, got)
	got, err = gstats.ReadMessage(r, gstats.MaxMessage)
	require.NoError(t, err)
	require.Equal(t, m2, got)
	_, err = gstats.ReadMessage(r, gstats.MaxMessage)
	require.ErrorIs(t, err, io.EOF)
}

func TestReadMessageLimit(t *testing.T) {
	r := bufio.NewReader(strings.NewReader(strings.Repeat(`a\`, 200)))
	_, err := gstats.ReadMessage(r, 100)
	require.ErrorIs(t, err, gstats.ErrTooLong)
}

// slowReader returns three bytes per read, splitting \final\ across reads.
type slowReader struct{ data []byte }

func (s *slowReader) Read(p []byte) (int, error) {
	if len(s.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), 3)], s.data)
	s.data = s.data[n:]
	return n, nil
}

func TestParseData(t *testing.T) {
	m := gstats.Parse([]byte(`\setpd\\pid\5\length\3\data\a\b\lid\2\pid\9`))
	require.Equal(t, "setpd", m.Command())
	require.Equal(t, "", m.Value("setpd"))
	require.Equal(t, "5", m.Value("pid"), "a repeated key keeps its first value")
	require.Equal(t, `a\b`, m.Value("data"))
	require.Equal(t, "2", m.Value("lid"))

	m = gstats.Parse([]byte(`\getpdr\1\length\3\data\x\y`))
	require.Equal(t, `x\y`, m.Value("data"))

	m = gstats.Parse([]byte(`\length\99\data\abc`))
	require.Equal(t, "", m.Value("data"), "a length past the message is dropped")
	require.True(t, m.Has("data"))
}

func TestParseKV(t *testing.T) {
	m := gstats.ParseKV(`\name\Ana\score\10\name\Bo\last`)
	require.Equal(t, []string{"name", "score", "last"}, keys(m.Pairs))
	require.Equal(t, "Ana", m.Value("name"))
	require.Equal(t, "", m.Value("last"))
	require.Len(t, gstats.ParseKV(`\a\1\`).Pairs, 1, "a trailing backslash adds no key")
}

func keys(pairs []kv.Pair) []string {
	var out []string
	for _, p := range pairs {
		out = append(out, p.Key)
	}
	return out
}

func TestKeyListAndMap(t *testing.T) {
	require.Equal(t, []string{"rank", "kills"}, gstats.KeyList("\x01rank\x01kills"))
	require.Equal(t, map[string]string{"map": "dm1", "score": "12"},
		gstats.KeyMap("\x01map\x01dm1\x01score\x01\x01score\x0112"))
	// An empty value shifts the positions, as upstream KeyStringToMap.
	require.Equal(t, map[string]string{"b": "c"}, gstats.KeyMap("\x01a\x01\x01b\x01c"))
}

func TestChallengeResponse(t *testing.T) {
	require.Equal(t, int32(65), gstats.ChallengeNumber("A"))
	require.Equal(t, int32(-793486949), gstats.ChallengeNumber("AB"))
	sum := md5.Sum([]byte("-793486949HA6zkS"))
	require.Equal(t, hex.EncodeToString(sum[:]), gstats.Response("AB", "HA6zkS"))
}

func TestSessionChallenge(t *testing.T) {
	require.Equal(t, "DJyGLG|N", gstats.SessionChallenge(0))
	// Negative keys format as unsigned, as C# ToString("x4") on Int32.
	require.Len(t, gstats.SessionChallenge(-1), 8)
	sum := md5.Sum([]byte("secret" + "DJyGLG|N"))
	require.Equal(t, hex.EncodeToString(sum[:]), gstats.Proof("secret", 0))
}

func TestAtoi(t *testing.T) {
	for in, want := range map[string]int{"12": 12, " -7x": -7, "": 0, "abc": 0, "+3": 3, "4294967297": 1} {
		require.Equal(t, want, gstats.Atoi(in), in)
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	msg := []byte(`\getpdr\1\lid\1\pid\2\length\0\data\`)
	r := bufio.NewReader(bytes.NewReader(gstats.Encode(msg)))
	got, err := gstats.ReadMessage(r, gstats.MaxMessage)
	require.NoError(t, err)
	require.Equal(t, msg, got)
}

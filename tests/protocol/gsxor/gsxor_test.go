package gsxor_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gsxor"
)

func TestKnownAnswer(t *testing.T) {
	require.Equal(t, []byte{0x3b, 0x14, 0x02, 0x0e, 0x2f}, gsxor.Encode(`\uok\`, gsxor.GameSpy))
}

func TestRoundTripWrapsKey(t *testing.T) {
	msg := `\auth\\pid\0\ch\abcdef\resp\0123456789\skey\5`
	b := gsxor.Encode(msg, gsxor.GameSpy)
	require.Equal(t, msg[7]^'g', b[7], "the key restarts after seven bytes")
	gsxor.XOR(b, gsxor.GameSpy)
	require.Equal(t, msg, string(b))
}

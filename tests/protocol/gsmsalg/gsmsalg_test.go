package gsmsalg_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gsmsalg"
)

// Vectors from an independent transliteration of upstream
// core/OS/gamespy/gsmsalg.cpp (gsseckey).
func TestKnownAnswers(t *testing.T) {
	cases := []struct {
		challenge, key string
		enctype        int
		want           string
	}{
		{"ABCDEF", "kbeafe", 0, "iJbjNilG"},
		{"ABCDEF", "kbeafe", 1, "AL4GKXZH"},
		{"ABCDEF", "kbeafe", 2, "4/SGV08j"},
		{"Aq3Z9x", "HA6zkS", 0, "lsSMcXk2"},
		{"aB7xYz01C0000201", "HA6zkS", 0, "RptDAte/siQ2+MeVYo9dXQAA"},
		{"abcdefghijklmnopqrst", "G2k8cF", 0, "K5+lRBoSo+gSOn2TpJUMrRnQs3wA"},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, gsmsalg.Response(c.challenge, c.key, c.enctype), "%+v", c)
	}
}

func TestPrefixDependsOnlyOnPrefix(t *testing.T) {
	// QR version 1 truncates a 20-byte challenge to 8 and the response to 8:
	// the first 8 response bytes depend only on the first 6 challenge bytes.
	full := gsmsalg.Response("abcdefghijklmnopqrst", "G2k8cF", 0)
	short := gsmsalg.Response("abcdefgh", "G2k8cF", 0)
	assert.Equal(t, full[:8], short[:8])
}

func TestBounds(t *testing.T) {
	assert.Empty(t, gsmsalg.Response("", "key", 0))
	assert.Empty(t, gsmsalg.Response(strings.Repeat("a", 66), "key", 0))
	assert.Empty(t, gsmsalg.Response("abc", "", 0))
	assert.Len(t, gsmsalg.Response("abcdefghijklmnopqrst", "k", 0), 28)
}

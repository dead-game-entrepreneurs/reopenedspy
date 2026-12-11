package kvreader_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kvreader"
)

func TestParse(t *testing.T) {
	r := kvreader.Parse(`\heartbeat\6500\gamename\gmtest\gamename\other\`)
	assert.Equal(t, []kvreader.Pair{{Key: "heartbeat", Value: "6500"}, {Key: "gamename", Value: "gmtest"}}, r.Pairs)
	assert.Equal(t, "heartbeat", r.Key(0))
	assert.Equal(t, "6500", r.ValueAt(0))
	assert.Equal(t, "", r.Key(5))

	// A trailing key keeps the previous value, as upstream's KVReader does.
	r = kvreader.Parse(`\a\1\b`)
	assert.Equal(t, []kvreader.Pair{{Key: "a", Value: "1"}, {Key: "b", Value: "1"}}, r.Pairs)

	r = kvreader.Parse(`\basic\\secure\abc`)
	assert.Equal(t, "", r.Value("basic"))
	assert.Equal(t, "abc", r.Value("secure"))
	assert.Zero(t, kvreader.Parse("").Len())
}

func TestAtoi(t *testing.T) {
	assert.Equal(t, 12, kvreader.Atoi("12abc"))
	assert.Equal(t, -3, kvreader.Atoi(" -3"))
	assert.Equal(t, 0, kvreader.Atoi("x"))
}

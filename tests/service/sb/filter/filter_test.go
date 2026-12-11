package filter_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/sb/filter"
)

func match(f string, kv map[string]string) bool { return filter.Parse(f).Match(kv) }

// The cases of upstream serverbrowsing/test/filter.
func TestUpstreamCases(t *testing.T) {
	assert.False(t, match("numplayers>0", map[string]string{"numplayers": "0"}))
	assert.True(t, match("numplayers>0", map[string]string{"numplayers": "1"}))
	assert.True(t, match("hostname LIKE '%SERVER%'", map[string]string{"hostname": "THE SERVER"}))
	assert.False(t, match("hostname LIKE '%SERVER%'", map[string]string{"hostname": "SOME NAME"}))
	assert.True(t, match("maxplayers-numplayers == 1", map[string]string{"maxplayers": "2", "numplayers": "1"}))
	assert.False(t, match("maxplayers-numplayers == 1", map[string]string{"maxplayers": "999", "numplayers": "1"}))
}

func TestLanguage(t *testing.T) {
	kv := map[string]string{"appnamever": "PS3POKER1.28", "password": "0", "hostname": "splitnum", "avchatmode": "2",
		"gametype": "ctf", "numplayers": "4", "maxplayers": "8"}
	// The examples recorded in upstream CToken.cpp's header comment.
	assert.False(t, match("appnamever='PS3POKER1.28' and (password=0 or password=1) and hostname<>'splitnum' "+
		"and avchatmode=3", kv))
	assert.True(t, match("appnamever='PS3POKER1.28' and (password=0 or password=1)", kv))
	assert.True(t, match("", kv))
	assert.True(t, match("   ", kv))
	assert.True(t, match(`gametype = "ctf" && numplayers >= 4`, kv))
	assert.False(t, match("gametype != 'ctf'", kv))
	assert.True(t, match("numplayers * 2 = maxplayers", kv))
	assert.True(t, match("NOT password", kv))
	assert.True(t, match("missing = 0", kv), "a missing key reads as 0")
	assert.True(t, match("missing is null", kv))
	assert.True(t, match("hostname like 'SPLIT%'", kv), "like ignores case")
	assert.True(t, match("hostname like 'spl?tnum'", kv))
	assert.False(t, match("hostname like 'split'", kv))
}

func TestQuirks(t *testing.T) {
	kv := map[string]string{"hostname": "ab", "isdedicated": "1", "dedicated": "0"}
	// String >= and <= compare lengths, right operand first.
	assert.True(t, match("hostname >= 'abc'", kv))
	assert.False(t, match("hostname <= 'abc'", kv))
	// String < and > are always true.
	assert.True(t, match("hostname < 'a'", kv))
	// A variable starting with "is" reads as "=" then the rest of the name.
	assert.Equal(t, []string{"dedicated"}, filter.Parse("isdedicated=1").Variables())
	// A float literal repeats the previous token.
	assert.Equal(t, []string{"gamever"}, filter.Parse("gamever=1.5").Variables())
	// Integer arithmetic wraps like C int.
	assert.True(t, match("2147483647 + 1 < 0", kv))
	// Division by zero yields nothing comparable: = with a non-integer is true.
	assert.True(t, match("1/0 = 5", kv))
}

func TestVariables(t *testing.T) {
	assert.Equal(t, []string{"numplayers", "maxplayers", "hostname"},
		filter.Parse("numplayers < maxplayers and hostname like '%x%'").Variables())
	assert.True(t, filter.Parse("").Empty())
	// An unclosed bracket stays in the output and matches nothing.
	assert.False(t, filter.Parse("(").Match(nil))
}

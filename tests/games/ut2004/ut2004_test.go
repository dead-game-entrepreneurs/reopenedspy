package ut2004_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/ut2003"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/ut2004"
)

func TestMappings(t *testing.T) {
	cat := catalog.MustLoad()
	g, ok := cat.ByID(ut2004.GameID)
	require.True(t, ok)
	assert.Equal(t, "ut2004", g.Name)
	g, ok = cat.ByID(ut2003.GameID)
	require.True(t, ok)
	assert.Equal(t, "ut2", g.Name)

	c := ut2004.Clients()
	require.Len(t, c, 2)
	assert.Equal(t, "UT2K4SERVER", c[0].Name)
	assert.True(t, c[0].Server)
	assert.Equal(t, 3369, c[0].LatestVersion)
	require.Len(t, c[0].Packages, 930)
	versions := map[int]int{}
	for _, p := range c[0].Packages {
		assert.Len(t, p.GUID, 32)
		assert.Len(t, p.MD5, 32)
		versions[p.Version]++
	}
	assert.Equal(t, map[int]int{29: 1, 38: 14, 48: 915}, versions)
	assert.Equal(t, "UT2K4CLIENT", c[1].Name)
	assert.False(t, c[1].Server)
	assert.Len(t, c[1].Maps, 1)

	old := ut2003.Clients()
	require.Len(t, old, 2)
	assert.Equal(t, []string{"CLIENT", "SERVER"}, []string{old[0].Name, old[1].Name})
	assert.Equal(t, 2225, old[1].LatestVersion)
	assert.Empty(t, old[1].Packages)
}

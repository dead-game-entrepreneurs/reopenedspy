package bf2142_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/bf2142"
)

func TestCatalogGame(t *testing.T) {
	g, ok := catalog.MustLoad().ByID(bf2142.GameID)
	require.True(t, ok)
	require.Equal(t, bf2142.GameName, g.Name)
}

func TestFESLOptions(t *testing.T) {
	o := bf2142.FESLOptions()
	require.Equal(t, 1324, o.GameID)
	require.Equal(t, "eagames", o.DomainPartition)
	require.Equal(t, "bf2142", o.SubDomain)
	require.Len(t, o.Features, 1)
	require.Equal(t, 2590, o.Features[0].ID)
	require.Len(t, o.Inventory, 2)
	require.Equal(t, int64(114793868), o.Inventory[0].EntitleID)
	require.Equal(t, int64(245445381), o.Inventory[1].EntitleID)
	require.Equal(t, 18300, bf2142.FESLPort)
}

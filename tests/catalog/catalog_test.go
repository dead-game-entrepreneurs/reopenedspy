package catalog_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
)

func TestEmbeddedCatalog(t *testing.T) {
	c, err := catalog.Load()
	require.NoError(t, err)
	assert.Greater(t, c.Len(), 2800)

	g, ok := c.ByName("GMTEST")
	require.True(t, ok, "lookup ignores case")
	assert.Equal(t, 0, g.ID)
	assert.Equal(t, "HA6zkS", g.SecretKey)
	assert.Equal(t, catalog.Key{Name: "maxplayers", Type: 1}, g.Keys[6])

	bf, ok := c.ByName("bf2142")
	require.True(t, ok)
	assert.NotZero(t, bf.BackendFlags&catalog.FlagQueryChallenge)

	un, _ := c.ByName("unavailable")
	assert.Equal(t, catalog.Unavailable, un.Availability)
	tmp, _ := c.ByName("tempunavail")
	assert.Equal(t, catalog.TemporarilyUnavailable, tmp.Availability)
	cw, _ := c.ByName("coldwinter")
	assert.Equal(t, catalog.Available, cw.Availability, "OpenSpy disabled it; players reach the lobby again")

	groups := c.Groups(706)
	require.NotEmpty(t, groups)
	grp, ok := c.Group(706, groups[0].ID)
	require.True(t, ok)
	assert.Equal(t, groups[0].Name, grp.Name)
}

func TestParseRejectsDuplicateIDs(t *testing.T) {
	row := "1\ta\tk\t6500\t0\t0\tA\t\t\n"
	_, err := catalog.Parse([]byte(row+row), nil)
	assert.Error(t, err)
}

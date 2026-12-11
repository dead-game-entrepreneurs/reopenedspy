package registry_test

import (
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

func TestIndexesAndPurge(t *testing.T) {
	rt := servicetest.Runtime(t, "master", nil)
	reg := registry.New(rt)
	g, _ := rt.Catalog.ByName("gmtest")
	a := netip.MustParseAddrPort("192.0.2.1:6500")
	now := time.Unix(1_800_000_000, 0)

	require.Equal(t, 1, reg.ServerID(a))
	srv := reg.Ensure("gmtest:1:")
	srv.ID, srv.Game, srv.LastHeartbeat = 1, g, now
	srv.Keys["groupid"] = "3"
	reg.SetAddr(a, srv.Key)
	reg.SetInstance([4]byte{1}, a, srv.Key)
	reg.SetQR1(a, srv.Key)
	assert.Equal(t, 1, reg.ServerID(a), "an address keeps its ID")
	assert.Equal(t, 2, reg.ServerID(netip.MustParseAddrPort("192.0.2.2:6500")))
	assert.Same(t, srv, reg.ByInstance([4]byte{1}, a))
	assert.Same(t, srv, reg.ByQR1(a))
	assert.Nil(t, reg.ByInstance([4]byte{2}, a))
	assert.Equal(t, 1, reg.GroupServers(g.ID, 3))
	assert.Equal(t, []*registry.Server{srv}, reg.Servers(g.ID))

	assert.Empty(t, reg.Purge(now.Add(599*time.Second), 600*time.Second))
	assert.Len(t, reg.Purge(now.Add(600*time.Second), 600*time.Second), 1)
	assert.Nil(t, reg.ByAddr(a))
	assert.Nil(t, reg.ByQR1(a))
	assert.Zero(t, reg.Len())
}

func TestEventOrderAndReport(t *testing.T) {
	rt := servicetest.Runtime(t, "master", nil)
	reg := registry.New(rt)
	var order []string
	reg.Subscribe(func(ev registry.Event) { order = append(order, "listener:"+ev.Server.Country) })
	reg.Annotate(func(ev registry.Event) {
		ev.Server.Country = "ZZ"
		order = append(order, "annotator")
	})
	g, _ := rt.Catalog.ByName("gmtest")
	srv := reg.Ensure("gmtest:7:")
	srv.ID, srv.Game = 7, g
	srv.Keys = map[string]string{"hostname": "secret name", "numplayers": "3", "gamemode": "openstaging",
		"gamever": "1.2", "haspass": "1", "localip0": "192.0.2.100"}
	reg.Publish(registry.NewServer, srv)
	assert.Equal(t, []string{"annotator", "listener:ZZ"}, order)

	r := stats.NewReport()
	reg.Report(r)
	title := r.Title("gmtest", "TEST", "pc")
	require.Len(t, title.Lobbies, 1)
	l := title.Lobbies[0]
	assert.Equal(t, "server-7", l.ID)
	assert.Equal(t, stats.Waiting, l.State)
	assert.Equal(t, 3, l.Players)
	assert.Nil(t, l.MaxPlayers)
	assert.Equal(t, map[string]any{"version": "1.2", "password": true}, l.Attributes)
	assert.Equal(t, 3, title.PlayersOnline)
	assert.Equal(t, 3, title.PlayersInLobbies, "players on a hosted server are in a game")

	for value, want := range map[string]bool{"1": true, "True": true, "0": false, "False": false, "": false} {
		srv.Keys["haspass"] = value
		r = stats.NewReport()
		reg.Report(r)
		assert.Equal(t, want, r.Title("gmtest", "TEST", "pc").Lobbies[0].Attributes["password"], "haspass %q", value)
	}

	// A server shutting down is no longer a hosted game.
	srv.Keys["gamemode"] = "exiting"
	r = stats.NewReport()
	reg.Report(r)
	assert.Empty(t, r.Games())
}

package storage_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// feslStores returns a memory store and, when REOPENEDSPY_TEST_DATABASE_URL is
// set, a PostgreSQL store migrated from an empty schema.
func feslStores(t *testing.T) map[string]storage.Store {
	out := map[string]storage.Store{"memory": storage.NewMemory()}
	url := os.Getenv("REOPENEDSPY_TEST_DATABASE_URL")
	if url == "" {
		return out
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
	require.NoError(t, err)
	pool.Close()
	pg, err := storage.OpenPostgres(ctx, url)
	require.NoError(t, err)
	t.Cleanup(pg.Close)
	out["postgres"] = pg
	return out
}

func TestFESLGameFeatures(t *testing.T) {
	for name, s := range feslStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			got, err := s.FESLGameFeatures(ctx, 1, 1324)
			require.NoError(t, err)
			require.Empty(t, got)

			exp := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
			days := 30
			full := storage.FESLGameFeature{UserID: 1, GameID: 1324, FeatureID: 3000, Status: 1, ExpiresAt: &exp, ExpirationDays: &days, Message: "trial"}
			require.NoError(t, s.SetFESLGameFeature(ctx, full))
			require.NoError(t, s.SetFESLGameFeature(ctx, storage.FESLGameFeature{UserID: 1, GameID: 1324, FeatureID: 2590}))
			require.NoError(t, s.SetFESLGameFeature(ctx, storage.FESLGameFeature{UserID: 2, GameID: 1324, FeatureID: 1}))
			require.NoError(t, s.SetFESLGameFeature(ctx, storage.FESLGameFeature{UserID: 1, GameID: 9, FeatureID: 1}))

			got, err = s.FESLGameFeatures(ctx, 1, 1324)
			require.NoError(t, err)
			require.Equal(t, []storage.FESLGameFeature{{UserID: 1, GameID: 1324, FeatureID: 2590}, full}, got)

			full.Status, full.ExpiresAt, full.ExpirationDays = 2, nil, nil
			require.NoError(t, s.SetFESLGameFeature(ctx, full))
			got, err = s.FESLGameFeatures(ctx, 1, 1324)
			require.NoError(t, err)
			require.Equal(t, full, got[1])

			require.NoError(t, s.DeleteFESLGameFeature(ctx, 1, 1324, 3000))
			require.ErrorIs(t, s.DeleteFESLGameFeature(ctx, 1, 1324, 3000), storage.ErrNotFound)
			got, err = s.FESLGameFeatures(ctx, 1, 1324)
			require.NoError(t, err)
			require.Len(t, got, 1)
		})
	}
}

func TestFESLInventory(t *testing.T) {
	for name, s := range feslStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			base := storage.FESLInventoryItem{UserID: 1, GameID: 1324, Domain: "eagames", Subdomain: "bf2142", Partition: "online_content"}
			a := base
			a.EntitleID, a.ObjectID, a.EditionNo, a.UseCount = 20, "bf2142_bp1", 1, 3
			a.DateEntitled = time.Date(2008, 5, 1, 8, 30, 52, 0, time.UTC)
			b := base
			b.EntitleID, b.ObjectID = 10, "bf2142_bp2"
			b.DateEntitled = a.DateEntitled
			c := base
			c.EntitleID, c.ObjectID, c.DateEntitled = 5, "bf2142_bp1", a.DateEntitled.Add(time.Hour)
			other := base
			other.EntitleID, other.ObjectID, other.Partition = 6, "bf2142_bp1", "elsewhere"
			for _, it := range []storage.FESLInventoryItem{a, b, c, other} {
				require.NoError(t, s.AddFESLInventoryItem(ctx, it))
			}
			require.ErrorIs(t, s.AddFESLInventoryItem(ctx, a), storage.ErrConflict)
			bad := base
			bad.EntitleID = 99
			require.ErrorIs(t, s.AddFESLInventoryItem(ctx, bad), storage.ErrInvalid)

			q := storage.FESLInventoryQuery{UserID: 1, GameID: 1324, Domain: "eagames", Subdomain: "bf2142", Partition: "online_content",
				ObjectIDs: []string{"bf2142_bp1", "bf2142_bp2"}}
			got, err := s.FESLInventory(ctx, q)
			require.NoError(t, err)
			require.Equal(t, []storage.FESLInventoryItem{b, a, c}, got, "by date entitled, then entitle ID")

			q.ObjectIDs = []string{"bf2142_bp2"}
			got, err = s.FESLInventory(ctx, q)
			require.NoError(t, err)
			require.Equal(t, []storage.FESLInventoryItem{b}, got)
			q.ObjectIDs = nil
			got, err = s.FESLInventory(ctx, q)
			require.NoError(t, err)
			require.Empty(t, got)
			q.ObjectIDs, q.UserID = []string{"bf2142_bp1"}, 2
			got, err = s.FESLInventory(ctx, q)
			require.NoError(t, err)
			require.Empty(t, got)

			require.NoError(t, s.DeleteFESLInventoryItem(ctx, 1, 1324, 10))
			require.ErrorIs(t, s.DeleteFESLInventoryItem(ctx, 1, 1324, 10), storage.ErrNotFound)

			d := base
			d.EntitleID, d.ObjectID = 7, "dated-now"
			require.NoError(t, s.AddFESLInventoryItem(ctx, d))
			q.UserID, q.ObjectIDs = 1, []string{"dated-now"}
			got, err = s.FESLInventory(ctx, q)
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.WithinDuration(t, time.Now(), got[0].DateEntitled, time.Minute, "a zero date means now")
		})
	}
}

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

// persistStores returns the memory store and, when REOPENEDSPY_TEST_DATABASE_URL is
// set, a PostgreSQL store migrated into an emptied schema.
func persistStores(t *testing.T) map[string]storage.Store {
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

func TestPersistData(t *testing.T) {
	for name, s := range persistStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			k := storage.PersistKey{ProfileID: 100, GameID: 7, Type: storage.PersistPrivateRW, Index: 2}
			_, err := s.PersistData(ctx, k, time.Time{})
			require.ErrorIs(t, err, storage.ErrNotFound)

			before := time.Now().Add(-time.Second)
			mod, err := s.SetPersistData(ctx, k, []byte("a\\b\x00c"))
			require.NoError(t, err)
			require.WithinDuration(t, time.Now(), mod, 2*time.Second)
			require.Zero(t, mod.Nanosecond(), "whole seconds, as the wire carries")

			d, err := s.PersistData(ctx, k, time.Time{})
			require.NoError(t, err)
			require.Equal(t, []byte("a\\b\x00c"), d.Data)
			require.True(t, d.Modified.Equal(mod))
			_, err = s.PersistData(ctx, k, before)
			require.NoError(t, err)
			_, err = s.PersistData(ctx, k, mod.Add(time.Second))
			require.ErrorIs(t, err, storage.ErrNotFound, "not modified since")

			other := k
			other.Index = 3
			_, err = s.PersistData(ctx, other, time.Time{})
			require.ErrorIs(t, err, storage.ErrNotFound)

			_, err = s.SetPersistData(ctx, k, []byte("new"))
			require.NoError(t, err)
			d, err = s.PersistData(ctx, k, time.Time{})
			require.NoError(t, err)
			require.Equal(t, []byte("new"), d.Data)

			_, err = s.SetPersistData(ctx, k, nil)
			require.NoError(t, err)
			_, err = s.PersistData(ctx, k, time.Time{})
			require.ErrorIs(t, err, storage.ErrNotFound, "empty data deletes")
		})
	}
}

func TestPersistValues(t *testing.T) {
	for name, s := range persistStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			k := storage.PersistKey{ProfileID: 100, GameID: 7, Type: storage.PersistPublicRW}
			_, err := s.SetPersistValues(ctx, k, nil)
			require.ErrorIs(t, err, storage.ErrInvalid)

			mod, err := s.SetPersistValues(ctx, k, []storage.PersistValue{
				{Key: "rank", Value: []byte("7")}, {Key: "name", Value: []byte("Ana")}, {Key: "empty"},
			})
			require.NoError(t, err)
			got, err := s.PersistValues(ctx, k, nil, time.Time{})
			require.NoError(t, err)
			require.Equal(t, []string{"empty", "name", "rank"}, valueKeys(got))
			require.Empty(t, got[0].Value)
			require.True(t, got[2].Modified.Equal(mod))

			_, err = s.SetPersistValues(ctx, k, []storage.PersistValue{{Key: "rank", Value: []byte("8")}})
			require.NoError(t, err)
			got, err = s.PersistValues(ctx, k, []string{"rank", "missing"}, time.Time{})
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.Equal(t, []byte("8"), got[0].Value)

			got, err = s.PersistValues(ctx, k, nil, mod.Add(time.Hour))
			require.NoError(t, err)
			require.Empty(t, got)

			other := k
			other.ProfileID = 101
			got, err = s.PersistValues(ctx, other, nil, time.Time{})
			require.NoError(t, err)
			require.Empty(t, got)
		})
	}
}

func valueKeys(values []storage.PersistValue) []string {
	var out []string
	for _, v := range values {
		out = append(out, v.Key)
	}
	return out
}

func TestGameSnapshots(t *testing.T) {
	for name, s := range persistStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			id, err := s.CreateGameSnapshot(ctx, 7, 100, "192.0.2.10:6500", "challenge")
			require.NoError(t, err)
			other, err := s.CreateGameSnapshot(ctx, 8, 0, "198.51.100.4:6500", "")
			require.NoError(t, err)
			require.NotEqual(t, id, other)

			require.NoError(t, s.AppendGameSnapshot(ctx, id, storage.GameSnapshotUpdate{
				ProfileID: 100, GameID: 7, Data: map[string]string{"map": "dm1"}}))
			require.NoError(t, s.AppendGameSnapshot(ctx, id, storage.GameSnapshotUpdate{
				ProfileID: 100, GameID: 7, Data: map[string]string{"score": "12"}, Completed: true}))
			require.ErrorIs(t, s.AppendGameSnapshot(ctx, 9999, storage.GameSnapshotUpdate{}), storage.ErrNotFound)

			snap, err := s.GameSnapshot(ctx, id)
			require.NoError(t, err)
			require.Equal(t, 7, snap.GameID)
			require.Equal(t, 100, snap.ProfileID)
			require.Equal(t, "192.0.2.10:6500", snap.IP)
			require.Equal(t, "challenge", snap.Challenge)
			require.False(t, snap.Processed)
			require.Len(t, snap.Updates, 2)
			require.Equal(t, map[string]string{"map": "dm1"}, snap.Updates[0].Data)
			require.True(t, snap.Updates[1].Completed)
			require.False(t, snap.Updates[1].Created.IsZero())
			_, err = s.GameSnapshot(ctx, 9999)
			require.ErrorIs(t, err, storage.ErrNotFound)

			paged, err := s.GameSnapshots(ctx, storage.GameSnapshotFilter{AfterID: id})
			require.NoError(t, err)
			require.Len(t, paged, 1)
			require.Equal(t, other, paged[0].ID, "AfterID pages by ID")

			require.NoError(t, s.SetGameSnapshotProcessed(ctx, id, true))
			require.ErrorIs(t, s.SetGameSnapshotProcessed(ctx, 9999, true), storage.ErrNotFound)
			game, unprocessed := 7, false
			list, err := s.GameSnapshots(ctx, storage.GameSnapshotFilter{GameID: &game})
			require.NoError(t, err)
			require.Len(t, list, 1)
			require.True(t, list[0].Processed)
			list, err = s.GameSnapshots(ctx, storage.GameSnapshotFilter{Processed: &unprocessed})
			require.NoError(t, err)
			require.Len(t, list, 1)
			require.Equal(t, other, list[0].ID)
			require.Empty(t, list[0].Updates)
			list, err = s.GameSnapshots(ctx, storage.GameSnapshotFilter{Limit: 1})
			require.NoError(t, err)
			require.Len(t, list, 1)
			require.Equal(t, id, list[0].ID)
		})
	}
}

package storage_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// peerchatStores returns a memory store and, when REOPENEDSPY_TEST_DATABASE_URL is
// set, a PostgreSQL store migrated into an emptied schema.
func peerchatStores(t *testing.T) map[string]storage.Store {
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

func TestPeerchatUsermodes(t *testing.T) {
	for name, s := range peerchatStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
			_, err := s.CreatePeerchatUsermode(ctx, storage.PeerchatUsermode{})
			require.ErrorIs(t, err, storage.ErrInvalid)

			game := -4
			ban, err := s.CreatePeerchatUsermode(ctx, storage.PeerchatUsermode{
				ChannelMask: "#gsp!*", HostMask: "198.51.100.*", Comment: "test", ModeFlags: 512,
				GameID: &game, SetByNick: "Admin", SetByHost: "203.0.113.9", SetByPID: 7, SetAt: now,
			})
			require.NoError(t, err)
			assert.NotZero(t, ban.ID)
			assert.Equal(t, now, ban.SetAt)
			expired, err := s.CreatePeerchatUsermode(ctx, storage.PeerchatUsermode{
				ChannelMask: "*", ProfileID: 12, ModeFlags: 8, ExpiresAt: now.Add(-time.Minute),
			})
			require.NoError(t, err)
			voice, err := s.CreatePeerchatUsermode(ctx, storage.PeerchatUsermode{
				ChannelMask: "#lobby", MachineID: "machine", ModeFlags: 2, ExpiresAt: now.Add(time.Hour),
			})
			require.NoError(t, err)

			live, err := s.PeerchatUsermodes(ctx, now)
			require.NoError(t, err)
			require.Len(t, live, 2)
			assert.Equal(t, ban, live[0])
			require.NotNil(t, live[0].GameID)
			assert.Equal(t, -4, *live[0].GameID)
			assert.Nil(t, live[1].GameID)
			assert.Equal(t, now.Add(time.Hour), live[1].ExpiresAt)

			gone, err := s.DeletePeerchatUsermode(ctx, voice.ID)
			require.NoError(t, err)
			assert.Equal(t, "#lobby", gone.ChannelMask)
			_, err = s.DeletePeerchatUsermode(ctx, voice.ID)
			require.ErrorIs(t, err, storage.ErrNotFound)
			_, err = s.DeletePeerchatUsermode(ctx, expired.ID)
			require.NoError(t, err, "expired records can still be deleted")
		})
	}
}

func TestPeerchatChanprops(t *testing.T) {
	for name, s := range peerchatStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			_, err := s.SetPeerchatChanprops(ctx, storage.PeerchatChanprops{})
			require.ErrorIs(t, err, storage.ErrInvalid)

			first, err := s.SetPeerchatChanprops(ctx, storage.PeerchatChanprops{
				ChannelMask: "#GSP!GMTest", Topic: "Welcome", Limit: 50, ModeFlags: 64, GroupName: "Group",
			})
			require.NoError(t, err)
			assert.Equal(t, "#gsp!gmtest", first.ChannelMask, "masks are stored lowercase")
			second, err := s.SetPeerchatChanprops(ctx, storage.PeerchatChanprops{
				ChannelMask: "#gsp!gmtest", Password: "pw", EntryMsg: "hi", OnlyOwner: true,
				ExpiresAt: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
			})
			require.NoError(t, err)
			assert.Equal(t, first.ID, second.ID, "the same mask is replaced")
			_, err = s.SetPeerchatChanprops(ctx, storage.PeerchatChanprops{ChannelMask: "#other"})
			require.NoError(t, err)

			all, err := s.PeerchatChanprops(ctx)
			require.NoError(t, err)
			require.Len(t, all, 2)
			assert.Equal(t, second, all[0])
			assert.Empty(t, all[0].Topic)

			require.NoError(t, s.DeletePeerchatChanprops(ctx, "#GSP!gmtest"))
			require.ErrorIs(t, s.DeletePeerchatChanprops(ctx, "#gsp!gmtest"), storage.ErrNotFound)
		})
	}
}

func TestPeerchatOpers(t *testing.T) {
	for name, s := range peerchatStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			flags, err := s.PeerchatOperFlags(ctx, 5)
			require.NoError(t, err)
			assert.Zero(t, flags)
			require.ErrorIs(t, s.SetPeerchatOper(ctx, 0, 1), storage.ErrInvalid)
			require.NoError(t, s.SetPeerchatOper(ctx, 5, 8))
			require.NoError(t, s.SetPeerchatOper(ctx, 5, 9))
			flags, err = s.PeerchatOperFlags(ctx, 5)
			require.NoError(t, err)
			assert.Equal(t, 9, flags)
			require.NoError(t, s.DeletePeerchatOper(ctx, 5))
			require.ErrorIs(t, s.DeletePeerchatOper(ctx, 5), storage.ErrNotFound)
		})
	}
}

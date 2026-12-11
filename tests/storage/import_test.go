package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// The Import* methods serve cmd/reopenedspy-import-openspy (docs/import.md).
func TestImportMethods(t *testing.T) {
	for name, s := range accountStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			found, err := s.AnyUsers(ctx)
			require.NoError(t, err)
			require.False(t, found)

			created := time.Date(2019, 3, 4, 5, 6, 7, 0, time.UTC)
			ok, err := s.ImportUser(ctx, storage.User{ID: 40, Email: "Ida@Mail", PasswordMD5: "aa", CreatedAt: created})
			require.NoError(t, err)
			require.True(t, ok)
			found, err = s.AnyUsers(ctx)
			require.NoError(t, err)
			require.True(t, found)
			u, err := s.UserByID(ctx, 40)
			require.NoError(t, err)
			assert.Equal(t, "ida@mail", u.Email)
			assert.True(t, u.CreatedAt.Equal(created))
			ok, err = s.ImportUser(ctx, storage.User{ID: 40, Email: "other@mail"})
			require.NoError(t, err)
			assert.False(t, ok, "ID present")
			_, err = s.ImportUser(ctx, storage.User{ID: 41, Email: "ida@mail"})
			require.ErrorIs(t, err, storage.ErrConflict)
			ok, err = s.ImportUser(ctx, storage.User{ID: 42, Email: "ida@mail", Deleted: true})
			require.NoError(t, err)
			require.True(t, ok, "deleted users do not hold their email")
			_, err = s.UserByID(ctx, 42)
			require.ErrorIs(t, err, storage.ErrNotFound)
			_, err = s.ImportUser(ctx, storage.User{Email: "noid@mail"})
			require.ErrorIs(t, err, storage.ErrInvalid)

			ok, err = s.ImportProfile(ctx, storage.Profile{ID: 400, UserID: 40, Nick: "ida", Uniquenick: "Ida",
				NamespaceID: 1, Admin: true, CreatedAt: created})
			require.NoError(t, err)
			require.True(t, ok)
			p, err := s.ProfileByID(ctx, 400)
			require.NoError(t, err)
			assert.True(t, p.Admin)
			assert.True(t, p.CreatedAt.Equal(created))
			_, err = s.ImportProfile(ctx, storage.Profile{ID: 401, UserID: 40, Uniquenick: "IDA", NamespaceID: 1})
			require.ErrorIs(t, err, storage.ErrConflict)
			ok, err = s.ImportProfile(ctx, storage.Profile{ID: 402, UserID: 42, Uniquenick: "ida", NamespaceID: 1,
				Deleted: true})
			require.NoError(t, err)
			require.True(t, ok, "a deleted user's deleted profile")
			_, err = s.ImportProfile(ctx, storage.Profile{ID: 403, UserID: 99})
			require.ErrorIs(t, err, storage.ErrNotFound)
			next, err := s.CreateProfile(ctx, storage.Profile{UserID: 40, Nick: "next"})
			require.NoError(t, err)
			assert.Equal(t, int64(403), next.ID)

			k := storage.PersistKey{ProfileID: 400, GameID: 1, Type: 1}
			_, err = s.ImportPersistData(ctx, k, storage.PersistData{Modified: created})
			require.ErrorIs(t, err, storage.ErrInvalid)
			ok, err = s.ImportPersistData(ctx, k, storage.PersistData{Data: []byte{1}, Modified: created})
			require.NoError(t, err)
			require.True(t, ok)
			ok, err = s.ImportPersistData(ctx, k, storage.PersistData{Data: []byte{2}, Modified: created})
			require.NoError(t, err)
			assert.False(t, ok)
			_, err = s.PersistData(ctx, k, created.Add(time.Second))
			require.ErrorIs(t, err, storage.ErrNotFound, "modification time kept")
			ok, err = s.ImportPersistValue(ctx, k, storage.PersistValue{Key: "a", Modified: created})
			require.NoError(t, err)
			require.True(t, ok)
			ok, err = s.ImportPersistValue(ctx, k, storage.PersistValue{Key: "a", Value: []byte("x")})
			require.NoError(t, err)
			assert.False(t, ok)

			ok, err = s.ImportCDKey(ctx, storage.CDKey{ID: 9, GameID: 5, Key: "AAAA-BBBB"})
			require.NoError(t, err)
			require.True(t, ok)
			_, err = s.ImportCDKey(ctx, storage.CDKey{ID: 10, GameID: 5, Key: "AAAA-BBBB"})
			require.ErrorIs(t, err, storage.ErrConflict)
			_, err = s.ImportProfileCDKey(ctx, 1, 77, 400)
			require.ErrorIs(t, err, storage.ErrNotFound)
			ok, err = s.ImportProfileCDKey(ctx, 8, 9, 400)
			require.NoError(t, err)
			require.True(t, ok)
			require.NoError(t, s.AssociateCDKey(ctx, 5, "AAAA-BBBB", 401))
			owners, err := s.CDKeyProfiles(ctx, 9)
			require.NoError(t, err)
			assert.Equal(t, []int{400, 401}, owners)
			k2, err := s.CreateCDKey(ctx, 5, "CCCC", false)
			require.NoError(t, err)
			assert.Equal(t, int64(10), k2.ID)

			ok, err = s.ImportPeerchatUsermode(ctx, storage.PeerchatUsermode{ID: 30, ChannelMask: "#a", SetAt: created})
			require.NoError(t, err)
			require.True(t, ok)
			ok, err = s.ImportPeerchatUsermode(ctx, storage.PeerchatUsermode{ID: 30, ChannelMask: "#b"})
			require.NoError(t, err)
			assert.False(t, ok)
			m, err := s.CreatePeerchatUsermode(ctx, storage.PeerchatUsermode{ChannelMask: "#c"})
			require.NoError(t, err)
			assert.Equal(t, int64(31), m.ID)
			ok, err = s.ImportPeerchatChanprops(ctx, storage.PeerchatChanprops{ID: 20, ChannelMask: "#Room"})
			require.NoError(t, err)
			require.True(t, ok)
			_, err = s.ImportPeerchatChanprops(ctx, storage.PeerchatChanprops{ID: 21, ChannelMask: "#room"})
			require.ErrorIs(t, err, storage.ErrConflict)
			props, err := s.PeerchatChanprops(ctx)
			require.NoError(t, err)
			require.Len(t, props, 1)
			assert.Equal(t, int64(20), props[0].ID)
		})
	}
}

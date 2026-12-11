package storage_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

func TestCDKeyHash(t *testing.T) {
	// MD5("") is the well-known d41d8cd9... digest.
	require.Equal(t, "d41d8cd98f00b204e9800998ecf8427e", storage.CDKeyHash(""))
}

func TestCDKeys(t *testing.T) {
	for name, s := range persistStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			const key = "SYNTH-AAAA-0001"
			k, err := s.CreateCDKey(ctx, 7, key, false)
			require.NoError(t, err)
			require.Equal(t, storage.CDKeyHash(key), k.Hash)
			require.False(t, k.InsertedByUser)
			_, err = s.CreateCDKey(ctx, 7, key, false)
			require.ErrorIs(t, err, storage.ErrConflict)
			_, err = s.CreateCDKey(ctx, 8, key, false)
			require.NoError(t, err, "keys are per game")

			for _, lookup := range []string{key, k.Hash, strings.ToUpper(k.Hash)} {
				got, err := s.FindCDKey(ctx, 7, lookup)
				require.NoError(t, err, lookup)
				require.Equal(t, k, got)
			}
			got, err := s.CDKeyByHash(ctx, 7, strings.ToUpper(k.Hash))
			require.NoError(t, err)
			require.Equal(t, k.ID, got.ID)
			_, err = s.CDKeyByHash(ctx, 7, key)
			require.ErrorIs(t, err, storage.ErrNotFound, "by hash only")
			_, err = s.FindCDKey(ctx, 9, key)
			require.ErrorIs(t, err, storage.ErrNotFound)

			require.NoError(t, s.DeleteCDKey(ctx, k.ID))
			require.ErrorIs(t, s.DeleteCDKey(ctx, k.ID), storage.ErrNotFound)
			_, err = s.CreateCDKey(ctx, 7, "", false)
			require.ErrorIs(t, err, storage.ErrInvalid)
		})
	}
}

func TestCDKeyAssociation(t *testing.T) {
	for name, s := range persistStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			const key = "SYNTH-BBBB-0002"
			// An unknown key in a lenient game is added on registration.
			require.NoError(t, s.AssociateCDKey(ctx, 7, key, 100))
			k, err := s.ProfileCDKey(ctx, 7, 100)
			require.NoError(t, err)
			require.Equal(t, key, k.Key)
			require.True(t, k.InsertedByUser)
			require.ErrorIs(t, s.AssociateCDKey(ctx, 7, "SYNTH-OTHER", 100), storage.ErrCDKeyAlreadySet)

			// A second profile may share the key; the first is the owner.
			require.NoError(t, s.AssociateCDKey(ctx, 7, k.Hash, 101))
			pids, err := s.CDKeyProfiles(ctx, k.ID)
			require.NoError(t, err)
			require.Equal(t, []int{100, 101}, pids)
			_, err = s.ProfileCDKey(ctx, 8, 100)
			require.ErrorIs(t, err, storage.ErrNotFound)

			fail, err := s.CDKeyRule(ctx, 9)
			require.NoError(t, err)
			require.False(t, fail)
			ok, err := s.CDKeyValid(ctx, 9, "SYNTH-ANY")
			require.NoError(t, err)
			require.True(t, ok, "lenient games accept any key")

			require.NoError(t, s.SetCDKeyRule(ctx, 9, true))
			fail, err = s.CDKeyRule(ctx, 9)
			require.NoError(t, err)
			require.True(t, fail)
			require.ErrorIs(t, s.AssociateCDKey(ctx, 9, "SYNTH-ANY", 100), storage.ErrBadCDKey)
			ok, err = s.CDKeyValid(ctx, 9, "SYNTH-ANY")
			require.NoError(t, err)
			require.False(t, ok)
			_, err = s.CreateCDKey(ctx, 9, "SYNTH-CCCC-0003", false)
			require.NoError(t, err)
			ok, err = s.CDKeyValid(ctx, 9, storage.CDKeyHash("SYNTH-CCCC-0003"))
			require.NoError(t, err)
			require.True(t, ok)
			require.NoError(t, s.AssociateCDKey(ctx, 9, "SYNTH-CCCC-0003", 100))

			require.NoError(t, s.SetCDKeyRule(ctx, 9, false))
			fail, err = s.CDKeyRule(ctx, 9)
			require.NoError(t, err)
			require.False(t, fail)

			require.NoError(t, s.DeleteCDKey(ctx, k.ID))
			_, err = s.ProfileCDKey(ctx, 7, 100)
			require.ErrorIs(t, err, storage.ErrNotFound, "deleting a key drops its registrations")
		})
	}
}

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

// accountStores is a Memory store and, with REOPENEDSPY_TEST_DATABASE_URL, a
// PostgreSQL store on a fresh schema.
func accountStores(t *testing.T) map[string]storage.Store {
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

func TestAccountsUsers(t *testing.T) {
	for name, s := range accountStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			u, err := s.CreateUser(ctx, storage.User{Email: "Aria@Mail", PasswordMD5: "aa", PartnerCode: 0})
			require.NoError(t, err)
			require.NotZero(t, u.ID)
			require.Equal(t, "aria@mail", u.Email)
			_, err = s.CreateUser(ctx, storage.User{Email: "ARIA@mail", PasswordMD5: "bb"})
			require.ErrorIs(t, err, storage.ErrConflict, "email unique per partner, any case")
			other, err := s.CreateUser(ctx, storage.User{Email: "aria@mail", PasswordMD5: "cc", PartnerCode: 10})
			require.NoError(t, err, "another partner code")

			got, err := s.UserByEmail(ctx, "ARIA@MAIL", 10)
			require.NoError(t, err)
			require.Equal(t, other.ID, got.ID)
			got, err = s.UserByEmail(ctx, "aria@mail", storage.AnyPartner)
			require.NoError(t, err)
			require.Equal(t, u.ID, got.ID, "lowest ID first")

			got.PublicMask, got.CPUSpeed, got.Email = 32, 800, "Aria2@Mail"
			require.NoError(t, s.UpdateUser(ctx, got))
			got, err = s.UserByID(ctx, u.ID)
			require.NoError(t, err)
			require.Equal(t, "aria2@mail", got.Email)
			require.Equal(t, 32, got.PublicMask)
			require.Equal(t, "aa", got.PasswordMD5, "empty password keeps the old one")

			imported, err := s.CreateUser(ctx, storage.User{ID: 5000, Email: "imp@mail", PasswordMD5: "dd"})
			require.NoError(t, err)
			require.Equal(t, int64(5000), imported.ID)
			next, err := s.CreateUser(ctx, storage.User{Email: "next@mail", PasswordMD5: "ee"})
			require.NoError(t, err)
			require.Greater(t, next.ID, int64(5000), "generated IDs pass imported ones")

			require.NoError(t, s.DeleteUser(ctx, next.ID))
			_, err = s.UserByID(ctx, next.ID)
			require.ErrorIs(t, err, storage.ErrNotFound)
			_, err = s.CreateUser(ctx, storage.User{Email: "next@mail", PasswordMD5: "ff"})
			require.NoError(t, err, "a deleted user frees its email")
		})
	}
}

func TestAccountsProfiles(t *testing.T) {
	for name, s := range accountStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			u, err := s.CreateUser(ctx, storage.User{Email: "brom@mail", PasswordMD5: "aa", PartnerCode: 0})
			require.NoError(t, err)
			u2, err := s.CreateUser(ctx, storage.User{Email: "cass@mail", PasswordMD5: "aa", PartnerCode: 20})
			require.NoError(t, err)

			p, err := s.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: "Brom", Uniquenick: "BromU", NamespaceID: 1,
				Birthday: storage.Date{Year: 1990, Month: 7, Day: 21}, Firstname: "B"})
			require.NoError(t, err)
			require.NotZero(t, p.ID)
			_, err = s.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: "x", Uniquenick: "bromu", NamespaceID: 1})
			require.ErrorIs(t, err, storage.ErrConflict, "uniquenick unique per namespace, any case")
			_, err = s.CreateProfile(ctx, storage.Profile{UserID: u2.ID, Nick: "x", Uniquenick: "bromu", NamespaceID: 1})
			require.NoError(t, err, "another partner code")
			_, err = s.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: "y", Uniquenick: "bromu", NamespaceID: 2})
			require.NoError(t, err, "another namespace")
			_, err = s.CreateProfile(ctx, storage.Profile{UserID: 999999, Nick: "z"})
			require.ErrorIs(t, err, storage.ErrNotFound)

			got, err := s.ProfileByID(ctx, p.ID)
			require.NoError(t, err)
			require.Equal(t, storage.Date{Year: 1990, Month: 7, Day: 21}, got.Birthday)
			require.Equal(t, "B", got.Firstname)

			found, err := s.FindProfiles(ctx, storage.ProfileQuery{Nick: "BROM", PartnerCode: storage.AnyPartner})
			require.NoError(t, err)
			require.Len(t, found, 1)
			found, err = s.FindProfiles(ctx, storage.ProfileQuery{Uniquenick: "BromU", NamespaceIDs: []int{1}, PartnerCode: 20})
			require.NoError(t, err)
			require.Len(t, found, 1)
			require.Equal(t, u2.ID, found[0].UserID)
			found, err = s.FindProfiles(ctx, storage.ProfileQuery{UserID: u.ID, PartnerCode: storage.AnyPartner})
			require.NoError(t, err)
			require.Len(t, found, 2)
			_, err = s.FindProfiles(ctx, storage.ProfileQuery{PartnerCode: storage.AnyPartner})
			require.ErrorIs(t, err, storage.ErrInvalid, "wide queries are refused")

			got.Zipcode, got.Birthday, got.Uniquenick = 12345, storage.Date{Year: 2001, Month: 2, Day: 30}, "Brommy"
			require.NoError(t, s.UpdateProfile(ctx, got))
			got, err = s.ProfileByID(ctx, p.ID)
			require.NoError(t, err)
			require.Equal(t, 12345, got.Zipcode)
			require.Equal(t, storage.Date{}, got.Birthday, "invalid dates are not stored")
			require.Equal(t, "Brommy", got.Uniquenick)

			imported, err := s.CreateProfile(ctx, storage.Profile{ID: 2957553, UserID: u.ID, Nick: "old"})
			require.NoError(t, err)
			require.Equal(t, int64(2957553), imported.ID)

			require.NoError(t, s.DeleteProfile(ctx, p.ID))
			_, err = s.ProfileByID(ctx, p.ID)
			require.ErrorIs(t, err, storage.ErrNotFound)
			_, err = s.CreateProfile(ctx, storage.Profile{UserID: u2.ID, Nick: "q", Uniquenick: "brommy", NamespaceID: 1})
			require.NoError(t, err, "a deleted profile frees its uniquenick")
		})
	}
}

func TestAccountsLists(t *testing.T) {
	for name, s := range accountStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			u, err := s.CreateUser(ctx, storage.User{Email: "lists@mail", PasswordMD5: "aa"})
			require.NoError(t, err)
			var ids []int64
			for _, n := range []string{"a", "b", "c"} {
				p, err := s.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: n})
				require.NoError(t, err)
				ids = append(ids, p.ID)
			}
			a, b, c := ids[0], ids[1], ids[2]
			require.NoError(t, s.AddBuddy(ctx, a, b))
			require.NoError(t, s.AddBuddy(ctx, a, b), "idempotent")
			require.NoError(t, s.AddBuddy(ctx, a, c))
			require.NoError(t, s.AddBuddy(ctx, c, b))
			got, err := s.Buddies(ctx, a)
			require.NoError(t, err)
			require.Equal(t, []int64{b, c}, got)
			got, err = s.BuddiesOf(ctx, b)
			require.NoError(t, err)
			require.Equal(t, []int64{a, c}, got)
			removed, err := s.RemoveBuddy(ctx, a, c)
			require.NoError(t, err)
			require.True(t, removed)
			removed, err = s.RemoveBuddy(ctx, a, c)
			require.NoError(t, err)
			require.False(t, removed)
			require.Error(t, s.AddBuddy(ctx, a, 999999))

			require.NoError(t, s.AddBlock(ctx, b, a))
			got, err = s.Blocks(ctx, b)
			require.NoError(t, err)
			require.Equal(t, []int64{a}, got)
			got, err = s.BlockedBy(ctx, a)
			require.NoError(t, err)
			require.Equal(t, []int64{b}, got)
			removed, err = s.RemoveBlock(ctx, b, a)
			require.NoError(t, err)
			require.True(t, removed)

			require.NoError(t, s.DeleteProfile(ctx, b))
			got, err = s.Buddies(ctx, a)
			require.NoError(t, err)
			require.Empty(t, got, "deleted profiles leave lists")
		})
	}
}

func TestAccountsRequestsAndMessages(t *testing.T) {
	for name, s := range accountStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			u, err := s.CreateUser(ctx, storage.User{Email: "req@mail", PasswordMD5: "aa"})
			require.NoError(t, err)
			a, err := s.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: "a"})
			require.NoError(t, err)
			b, err := s.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: "b"})
			require.NoError(t, err)
			now := time.Now().UTC().Truncate(time.Second)
			old := now.Add(-8 * 24 * time.Hour)
			require.NoError(t, s.AddBuddyRequest(ctx, storage.BuddyRequest{From: a.ID, To: b.ID, Reason: "hi", CreatedAt: now}))
			reqs, err := s.BuddyRequests(ctx, b.ID, now.Add(-time.Hour))
			require.NoError(t, err)
			require.Len(t, reqs, 1)
			require.Equal(t, "hi", reqs[0].Reason)
			ok, err := s.TakeBuddyRequest(ctx, a.ID, b.ID, now.Add(-time.Hour))
			require.NoError(t, err)
			require.True(t, ok)
			ok, err = s.TakeBuddyRequest(ctx, a.ID, b.ID, now.Add(-time.Hour))
			require.NoError(t, err)
			require.False(t, ok)
			require.NoError(t, s.AddBuddyRequest(ctx, storage.BuddyRequest{From: b.ID, To: a.ID, CreatedAt: old}))
			ok, err = s.TakeBuddyRequest(ctx, b.ID, a.ID, now.Add(-7*24*time.Hour))
			require.NoError(t, err)
			require.False(t, ok, "expired")
			require.NoError(t, s.AddBuddyRequest(ctx, storage.BuddyRequest{From: b.ID, To: a.ID, CreatedAt: old}))
			n, err := s.PruneBuddyRequests(ctx, now.Add(-7*24*time.Hour))
			require.NoError(t, err)
			require.Equal(t, int64(1), n)

			for i, text := range []string{"one", "two", "three"} {
				stored, err := s.AddOfflineMessage(ctx, storage.OfflineMessage{From: a.ID, To: b.ID, Type: 1, Message: text,
					CreatedAt: now.Add(time.Duration(i) * time.Second)}, 2)
				require.NoError(t, err)
				require.Equal(t, i < 2, stored, "limit 2")
			}
			msgs, err := s.TakeOfflineMessages(ctx, b.ID)
			require.NoError(t, err)
			require.Len(t, msgs, 2)
			require.Equal(t, "one", msgs[0].Message)
			require.Equal(t, a.ID, msgs[0].From)
			msgs, err = s.TakeOfflineMessages(ctx, b.ID)
			require.NoError(t, err)
			require.Empty(t, msgs)
		})
	}
}

func TestAccountsPasswordEnc(t *testing.T) {
	ctx := context.Background()
	for name, s := range accountStores(t) {
		t.Run(name, func(t *testing.T) {
			u, err := s.CreateUser(ctx, storage.User{Email: "enc@mail", PasswordMD5: "x", PasswordEnc: []byte{1, 2, 3}})
			require.NoError(t, err)
			got, err := s.UserByID(ctx, u.ID)
			require.NoError(t, err)
			require.Equal(t, []byte{1, 2, 3}, got.PasswordEnc)
			require.NoError(t, s.SetUserPasswordEnc(ctx, u.ID, []byte{9}))
			got, _ = s.UserByID(ctx, u.ID)
			require.Equal(t, []byte{9}, got.PasswordEnc)
			require.NoError(t, s.SetUserPasswordEnc(ctx, u.ID, nil))
			got, _ = s.UserByID(ctx, u.ID)
			require.Empty(t, got.PasswordEnc)
			require.ErrorIs(t, s.SetUserPasswordEnc(ctx, 999999, []byte{1}), storage.ErrNotFound)
		})
	}
}

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

func TestNews(t *testing.T) {
	for name, s := range feslStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			got, err := s.NewsMessages(ctx, 1135)
			require.NoError(t, err)
			require.Empty(t, got)

			day := func(d int) time.Time { return time.Date(2026, 12, d, 15, 4, 5, 0, time.UTC) }
			old, err := s.AddNews(ctx, storage.NewsMessage{GameID: 1135, Published: day(1), Body: " OLD\r\nfirst \n"})
			require.NoError(t, err)
			require.Equal(t, "OLD\nfirst", old.Body, "trimmed, CRLF made LF")
			require.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), old.Published, "kept as a date")
			newer, err := s.AddNews(ctx, storage.NewsMessage{GameID: 1135, Published: day(20), Body: "NEW"})
			require.NoError(t, err)
			same, err := s.AddNews(ctx, storage.NewsMessage{GameID: 1135, Published: day(20), Body: "SAME DAY"})
			require.NoError(t, err)
			_, err = s.AddNews(ctx, storage.NewsMessage{GameID: 1401, Published: day(5), Body: "OTHER GAME"})
			require.NoError(t, err)

			got, err = s.NewsMessages(ctx, 1135)
			require.NoError(t, err)
			var ids []int64
			for _, m := range got {
				ids = append(ids, m.ID)
			}
			require.Equal(t, []int64{same.ID, newer.ID, old.ID}, ids, "newest date first, then newest ID")

			m, err := s.NewsMessage(ctx, 1135, newer.ID)
			require.NoError(t, err)
			require.Equal(t, "NEW", m.Body)
			_, err = s.NewsMessage(ctx, 1401, newer.ID)
			require.ErrorIs(t, err, storage.ErrNotFound, "another game's ID")

			require.NoError(t, s.DeleteNews(ctx, 1135, newer.ID))
			require.ErrorIs(t, s.DeleteNews(ctx, 1135, newer.ID), storage.ErrNotFound)
			_, err = s.AddNews(ctx, storage.NewsMessage{GameID: 1135, Published: day(2), Body: "  \n"})
			require.ErrorIs(t, err, storage.ErrInvalid)
			_, err = s.AddNews(ctx, storage.NewsMessage{GameID: 1135, Published: time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC), Body: "x"})
			require.ErrorIs(t, err, storage.ErrInvalid)
		})
	}
}

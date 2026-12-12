package storage

import (
	"context"
	"strings"
	"time"
)

// News holds operator-written messages games fetch, such as announcements
// and MOTDs, per game. Tables: migrations/0008_news.sql.
type News interface {
	// NewsMessages lists a game's messages, newest Published first (then
	// newest ID).
	NewsMessages(ctx context.Context, gameID int) ([]NewsMessage, error)
	// NewsMessage returns one of a game's messages, or ErrNotFound.
	NewsMessage(ctx context.Context, gameID int, id int64) (NewsMessage, error)
	// AddNews stores m (ID and Created are set here); ErrInvalid for an empty
	// body or a Published date before 2000.
	AddNews(ctx context.Context, m NewsMessage) (NewsMessage, error)
	// DeleteNews removes one of a game's messages, or ErrNotFound.
	DeleteNews(ctx context.Context, gameID int, id int64) error
}

// NewsMessage is one message. Published is a date (UTC midnight): games show
// dates, not times.
type NewsMessage struct {
	ID        int64
	GameID    int
	Published time.Time
	Body      string
	Created   time.Time
}

// newsValidate normalizes m for storage.
func newsValidate(m NewsMessage) (NewsMessage, error) {
	m.Body = strings.TrimSpace(strings.ReplaceAll(m.Body, "\r\n", "\n"))
	y, mo, d := m.Published.UTC().Date()
	m.Published = time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
	if m.Body == "" || y < 2000 || m.GameID < 0 {
		return NewsMessage{}, ErrInvalid
	}
	return m, nil
}

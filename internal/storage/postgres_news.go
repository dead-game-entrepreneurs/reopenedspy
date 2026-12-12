package storage

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const newsColumns = `id, gameid, published, body, created`

func newsScan(row pgx.Row) (NewsMessage, error) {
	var m NewsMessage
	err := row.Scan(&m.ID, &m.GameID, &m.Published, &m.Body, &m.Created)
	if errors.Is(err, pgx.ErrNoRows) {
		return NewsMessage{}, ErrNotFound
	}
	m.Published = m.Published.UTC()
	return m, err
}

// NewsMessages lists a game's messages, newest first.
func (p *Postgres) NewsMessages(ctx context.Context, gameID int) ([]NewsMessage, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+newsColumns+` FROM news WHERE gameid = $1
		ORDER BY published DESC, id DESC`, gameID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NewsMessage
	for rows.Next() {
		m, err := newsScan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// NewsMessage returns one of a game's messages.
func (p *Postgres) NewsMessage(ctx context.Context, gameID int, id int64) (NewsMessage, error) {
	return newsScan(p.pool.QueryRow(ctx, `SELECT `+newsColumns+` FROM news WHERE gameid = $1 AND id = $2`, gameID, id))
}

// AddNews stores a message.
func (p *Postgres) AddNews(ctx context.Context, m NewsMessage) (NewsMessage, error) {
	m, err := newsValidate(m)
	if err != nil {
		return NewsMessage{}, err
	}
	return newsScan(p.pool.QueryRow(ctx, `INSERT INTO news (gameid, published, body) VALUES ($1, $2, $3)
		RETURNING `+newsColumns, m.GameID, m.Published, m.Body))
}

// DeleteNews removes one of a game's messages.
func (p *Postgres) DeleteNews(ctx context.Context, gameID int, id int64) error {
	tag, err := p.pool.Exec(ctx, `DELETE FROM news WHERE gameid = $1 AND id = $2`, gameID, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (p *Postgres) PersistData(ctx context.Context, k PersistKey, since time.Time) (PersistData, error) {
	var d PersistData
	err := p.pool.QueryRow(ctx, `SELECT data, modified FROM persist_data
		WHERE profileid = $1 AND gameid = $2 AND persist_type = $3 AND data_index = $4 AND modified >= $5`,
		k.ProfileID, k.GameID, k.Type, k.Index, since).Scan(&d.Data, &d.Modified)
	if errors.Is(err, pgx.ErrNoRows) {
		return PersistData{}, ErrNotFound
	}
	d.Modified = d.Modified.UTC()
	return d, err
}

func (p *Postgres) SetPersistData(ctx context.Context, k PersistKey, data []byte) (time.Time, error) {
	now := persistNow()
	var err error
	if len(data) == 0 {
		_, err = p.pool.Exec(ctx, `DELETE FROM persist_data
			WHERE profileid = $1 AND gameid = $2 AND persist_type = $3 AND data_index = $4`,
			k.ProfileID, k.GameID, k.Type, k.Index)
	} else {
		_, err = p.pool.Exec(ctx, `INSERT INTO persist_data (profileid, gameid, persist_type, data_index, data, modified)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (profileid, gameid, persist_type, data_index)
			DO UPDATE SET data = excluded.data, modified = excluded.modified`,
			k.ProfileID, k.GameID, k.Type, k.Index, data, now)
	}
	return now, err
}

func (p *Postgres) PersistValues(ctx context.Context, k PersistKey, keys []string, since time.Time) ([]PersistValue, error) {
	if keys == nil {
		keys = []string{}
	}
	rows, err := p.pool.Query(ctx, `SELECT key_name, key_value, modified FROM persist_keyed_data
		WHERE profileid = $1 AND gameid = $2 AND persist_type = $3 AND data_index = $4 AND modified >= $5
		AND (cardinality($6::text[]) = 0 OR key_name = ANY($6))
		ORDER BY key_name COLLATE "C"`,
		k.ProfileID, k.GameID, k.Type, k.Index, since, keys)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PersistValue, error) {
		var v PersistValue
		err := row.Scan(&v.Key, &v.Value, &v.Modified)
		v.Modified = v.Modified.UTC()
		return v, err
	})
	return out, err
}

func (p *Postgres) SetPersistValues(ctx context.Context, k PersistKey, values []PersistValue) (time.Time, error) {
	if len(values) == 0 {
		return time.Time{}, ErrInvalid
	}
	now := persistNow()
	batch := &pgx.Batch{}
	for _, v := range values {
		value := v.Value
		if value == nil {
			value = []byte{}
		}
		batch.Queue(`INSERT INTO persist_keyed_data
			(profileid, gameid, persist_type, data_index, key_name, key_value, modified)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (profileid, gameid, persist_type, data_index, key_name)
			DO UPDATE SET key_value = excluded.key_value, modified = excluded.modified`,
			k.ProfileID, k.GameID, k.Type, k.Index, v.Key, value, now)
	}
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		return tx.SendBatch(ctx, batch).Close()
	})
	return now, err
}

func (p *Postgres) ImportPersistData(ctx context.Context, k PersistKey, d PersistData) (bool, error) {
	if len(d.Data) == 0 {
		return false, ErrInvalid
	}
	tag, err := p.pool.Exec(ctx, `INSERT INTO persist_data (profileid, gameid, persist_type, data_index, data, modified)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`,
		k.ProfileID, k.GameID, k.Type, k.Index, d.Data, d.Modified.UTC())
	return err == nil && tag.RowsAffected() > 0, err
}

func (p *Postgres) ImportPersistValue(ctx context.Context, k PersistKey, v PersistValue) (bool, error) {
	if v.Value == nil {
		v.Value = []byte{}
	}
	tag, err := p.pool.Exec(ctx, `INSERT INTO persist_keyed_data
		(profileid, gameid, persist_type, data_index, key_name, key_value, modified)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING`,
		k.ProfileID, k.GameID, k.Type, k.Index, v.Key, v.Value, v.Modified.UTC())
	return err == nil && tag.RowsAffected() > 0, err
}

func (p *Postgres) CreateGameSnapshot(ctx context.Context, gameID, profileID int, ip, challenge string) (int64, error) {
	var id int64
	err := p.pool.QueryRow(ctx, `INSERT INTO game_snapshots (gameid, profileid, ip, challenge, created)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`, gameID, profileID, ip, challenge, persistNow()).Scan(&id)
	return id, err
}

func (p *Postgres) AppendGameSnapshot(ctx context.Context, id int64, u GameSnapshotUpdate) error {
	u.Created = persistNow()
	if u.Data == nil {
		u.Data = map[string]string{}
	}
	doc, err := json.Marshal([]GameSnapshotUpdate{u})
	if err != nil {
		return err
	}
	tag, err := p.pool.Exec(ctx, `UPDATE game_snapshots SET updates = updates || $2::jsonb WHERE id = $1`, id, doc)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

const persistSnapshotColumns = `id, gameid, profileid, ip, challenge, created, processed, updates`

func persistScanSnapshot(row pgx.CollectableRow) (GameSnapshot, error) {
	var s GameSnapshot
	var updates []byte
	if err := row.Scan(&s.ID, &s.GameID, &s.ProfileID, &s.IP, &s.Challenge, &s.Created, &s.Processed, &updates); err != nil {
		return s, err
	}
	s.Created = s.Created.UTC()
	if err := json.Unmarshal(updates, &s.Updates); err != nil {
		return s, fmt.Errorf("storage: snapshot %d updates: %w", s.ID, err)
	}
	for i := range s.Updates {
		s.Updates[i].Created = s.Updates[i].Created.UTC()
	}
	return s, nil
}

func (p *Postgres) GameSnapshot(ctx context.Context, id int64) (GameSnapshot, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+persistSnapshotColumns+` FROM game_snapshots WHERE id = $1`, id)
	if err != nil {
		return GameSnapshot{}, err
	}
	s, err := pgx.CollectExactlyOneRow(rows, persistScanSnapshot)
	if errors.Is(err, pgx.ErrNoRows) {
		return GameSnapshot{}, ErrNotFound
	}
	return s, err
}

func (p *Postgres) GameSnapshots(ctx context.Context, f GameSnapshotFilter) ([]GameSnapshot, error) {
	var where []string
	var args []any
	if f.GameID != nil {
		args = append(args, *f.GameID)
		where = append(where, fmt.Sprintf("gameid = $%d", len(args)))
	}
	if f.Processed != nil {
		args = append(args, *f.Processed)
		where = append(where, fmt.Sprintf("processed = $%d", len(args)))
	}
	if f.AfterID > 0 {
		args = append(args, f.AfterID)
		where = append(where, fmt.Sprintf("id > $%d", len(args)))
	}
	q := `SELECT ` + persistSnapshotColumns + ` FROM game_snapshots`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	q += ` ORDER BY id`
	if f.Limit > 0 {
		args = append(args, f.Limit)
		q += fmt.Sprintf(" LIMIT $%d", len(args))
	}
	rows, err := p.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, persistScanSnapshot)
}

func (p *Postgres) SetGameSnapshotProcessed(ctx context.Context, id int64, processed bool) error {
	tag, err := p.pool.Exec(ctx, `UPDATE game_snapshots SET processed = $2 WHERE id = $1`, id, processed)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

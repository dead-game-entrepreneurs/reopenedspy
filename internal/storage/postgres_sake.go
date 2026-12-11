package storage

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

func (p *Postgres) SakeCreateRecord(ctx context.Context, gameID int, table string, ownerID int64, fields map[string]SakeField) (int64, error) {
	data, err := json.Marshal(sakeFieldsOrEmpty(fields))
	if err != nil {
		return 0, err
	}
	var id int64
	err = pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO sake_tables (gameid, table_id, last_record_id) VALUES ($1, $2, 1)
			ON CONFLICT (gameid, table_id) DO UPDATE SET last_record_id = sake_tables.last_record_id + 1
			RETURNING last_record_id`, gameID, table).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO sake_records (gameid, table_id, record_id, owner_id, fields)
			VALUES ($1, $2, $3, $4, $5)`, gameID, table, id, ownerID, data)
		return err
	})
	return id, err
}

func sakeFieldsOrEmpty(fields map[string]SakeField) map[string]SakeField {
	if fields == nil {
		return map[string]SakeField{}
	}
	return fields
}

func (p *Postgres) SakeUpdateRecord(ctx context.Context, gameID int, table string, recordID, ownerID int64, fields map[string]SakeField) error {
	data, err := json.Marshal(sakeFieldsOrEmpty(fields))
	if err != nil {
		return err
	}
	tag, err := p.pool.Exec(ctx, `UPDATE sake_records SET fields = fields || $5, updated_at = now()
		WHERE gameid = $1 AND table_id = $2 AND record_id = $3 AND owner_id = $4`, gameID, table, recordID, ownerID, data)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) SakeDeleteRecord(ctx context.Context, gameID int, table string, recordID, ownerID int64) error {
	tag, err := p.pool.Exec(ctx, `DELETE FROM sake_records WHERE gameid = $1 AND table_id = $2 AND record_id = $3 AND owner_id = $4`,
		gameID, table, recordID, ownerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) SakeTableExists(ctx context.Context, gameID int, table string) (bool, error) {
	var ok bool
	err := p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sake_tables WHERE gameid = $1 AND table_id = $2)`, gameID, table).Scan(&ok)
	return ok, err
}

const sakeRecordSelect = `SELECT r.gameid, r.table_id, r.record_id, r.owner_id, r.fields, r.created_at, r.updated_at,
	coalesce(t.n, 0), coalesce(t.avg, 0), coalesce(m.rating, 0)
	FROM sake_records r
	LEFT JOIN (SELECT gameid, table_id, record_id, count(*) n, avg(rating)::float8 avg FROM sake_ratings
		GROUP BY gameid, table_id, record_id) t USING (gameid, table_id, record_id)
	LEFT JOIN sake_ratings m ON m.gameid = r.gameid AND m.table_id = r.table_id AND m.record_id = r.record_id AND m.rater_id = $3 `

func scanSakeRecords(rows pgx.Rows) ([]SakeRecord, error) {
	defer rows.Close()
	var out []SakeRecord
	for rows.Next() {
		var r SakeRecord
		var data []byte
		if err := rows.Scan(&r.GameID, &r.Table, &r.RecordID, &r.OwnerID, &data, &r.Created, &r.Updated,
			&r.NumRatings, &r.AverageRating, &r.MyRating); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &r.Fields); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *Postgres) SakeRecords(ctx context.Context, q SakeRecordQuery) ([]SakeRecord, error) {
	var owners, records []int64
	if len(q.OwnerIDs) > 0 {
		owners = q.OwnerIDs
	}
	if len(q.RecordIDs) > 0 {
		records = q.RecordIDs
	}
	rows, err := p.pool.Query(ctx, sakeRecordSelect+`WHERE r.gameid = $1 AND r.table_id = $2
		AND ($4::bigint[] IS NULL OR r.owner_id = ANY($4)) AND ($5::bigint[] IS NULL OR r.record_id = ANY($5))
		ORDER BY r.record_id`, q.GameID, q.Table, q.RaterID, owners, records)
	if err != nil {
		return nil, err
	}
	return scanSakeRecords(rows)
}

func (p *Postgres) SakeRateRecord(ctx context.Context, gameID int, table string, recordID, raterID int64, rating int) (SakeRecord, error) {
	tag, err := p.pool.Exec(ctx, `INSERT INTO sake_ratings (gameid, table_id, record_id, rater_id, rating)
		SELECT gameid, table_id, record_id, $4, $5 FROM sake_records WHERE gameid = $1 AND table_id = $2 AND record_id = $3
		ON CONFLICT (gameid, table_id, record_id, rater_id) DO UPDATE SET rating = EXCLUDED.rating`,
		gameID, table, recordID, raterID, rating)
	if err != nil {
		return SakeRecord{}, err
	}
	if tag.RowsAffected() == 0 {
		return SakeRecord{}, ErrNotFound
	}
	rows, err := p.pool.Query(ctx, sakeRecordSelect+`WHERE r.gameid = $1 AND r.table_id = $2 AND r.record_id = $4`,
		gameID, table, raterID, recordID)
	if err != nil {
		return SakeRecord{}, err
	}
	out, err := scanSakeRecords(rows)
	if err != nil {
		return SakeRecord{}, err
	}
	if len(out) == 0 {
		return SakeRecord{}, ErrNotFound
	}
	return out[0], nil
}

func (p *Postgres) SakePutFile(ctx context.Context, gameID int, ownerID int64, name string, data []byte) (int64, error) {
	if data == nil {
		data = []byte{}
	}
	var id int64
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE sake_files SET data = $4, updated_at = now()
			WHERE gameid = $1 AND owner_id = $2 AND name = $3 RETURNING file_id`, gameID, ownerID, name, data).Scan(&id)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO sake_file_counters (gameid, last_file_id) VALUES ($1, 1)
			ON CONFLICT (gameid) DO UPDATE SET last_file_id = sake_file_counters.last_file_id + 1
			RETURNING last_file_id`, gameID).Scan(&id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO sake_files (gameid, file_id, owner_id, name, data) VALUES ($1, $2, $3, $4, $5)`,
			gameID, id, ownerID, name, data)
		return err
	})
	if _, ok := uniqueViolation(err); ok {
		return p.SakePutFile(ctx, gameID, ownerID, name, data)
	}
	return id, err
}

func (p *Postgres) SakeFile(ctx context.Context, gameID int, ownerID, fileID int64) (SakeFile, error) {
	f := SakeFile{GameID: gameID, OwnerID: ownerID, FileID: fileID}
	err := p.pool.QueryRow(ctx, `SELECT name, data, created_at, updated_at FROM sake_files
		WHERE gameid = $1 AND owner_id = $2 AND file_id = $3`, gameID, ownerID, fileID).Scan(&f.Name, &f.Data, &f.Created, &f.Updated)
	if errors.Is(err, pgx.ErrNoRows) {
		return SakeFile{}, ErrNotFound
	}
	return f, err
}

func (p *Postgres) CompetitionCreateSession(ctx context.Context, s CompetitionSession) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO competition_sessions (csid, gameid, profileid, platformid, matchless)
		VALUES ($1, $2, $3, $4, $5)`, s.CSID, s.GameID, s.ProfileID, s.PlatformID, s.Matchless)
	if _, ok := uniqueViolation(err); ok {
		return ErrConflict
	}
	return err
}

func (p *Postgres) CompetitionSetIntention(ctx context.Context, csid string, gameID int, profileID int64, authoritative int, newCCID string) (string, error) {
	var ccid string
	err := p.pool.QueryRow(ctx, `INSERT INTO competition_intentions (ccid, csid, gameid, profileid, authoritative)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (gameid, profileid, csid) DO UPDATE SET authoritative = EXCLUDED.authoritative, modified = now()
		RETURNING ccid`, newCCID, csid, gameID, profileID, authoritative).Scan(&ccid)
	if _, ok := uniqueViolation(err); ok {
		return "", ErrConflict
	}
	return ccid, err
}

func (p *Postgres) CompetitionSubmitReport(ctx context.Context, r CompetitionReport) error {
	tag, err := p.pool.Exec(ctx, `INSERT INTO competition_reports (csid, ccid, profileid, gameid, authoritative, report)
		SELECT csid, $2, $3, $4, $5, $6 FROM competition_sessions WHERE csid = $1`,
		r.CSID, r.CCID, r.ProfileID, r.GameID, r.Authoritative, []byte(r.Report))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) CompetitionSession(ctx context.Context, csid string) (CompetitionSession, error) {
	s := CompetitionSession{CSID: csid}
	err := p.pool.QueryRow(ctx, `SELECT gameid, profileid, platformid, matchless, created_at FROM competition_sessions WHERE csid = $1`,
		csid).Scan(&s.GameID, &s.ProfileID, &s.PlatformID, &s.Matchless, &s.Created)
	if errors.Is(err, pgx.ErrNoRows) {
		return CompetitionSession{}, ErrNotFound
	}
	return s, err
}

func (p *Postgres) CompetitionReports(ctx context.Context, csid string) ([]CompetitionReport, error) {
	rows, err := p.pool.Query(ctx, `SELECT csid, ccid, profileid, gameid, authoritative, report, created_at
		FROM competition_reports WHERE csid = $1 ORDER BY id`, csid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CompetitionReport
	for rows.Next() {
		var r CompetitionReport
		var data []byte
		if err := rows.Scan(&r.CSID, &r.CCID, &r.ProfileID, &r.GameID, &r.Authoritative, &data, &r.Created); err != nil {
			return nil, err
		}
		r.Report = data
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *Postgres) PlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string) (PlayerProgressPage, error) {
	pg := PlayerProgressPage{GameID: gameID, ProfileID: profileID, PageKey: pageKey}
	var data string
	err := p.pool.QueryRow(ctx, `SELECT data::text, modified FROM player_progress WHERE gameid = $1 AND profileid = $2 AND page_key = $3`,
		gameID, profileID, pageKey).Scan(&data, &pg.Modified)
	if errors.Is(err, pgx.ErrNoRows) {
		return PlayerProgressPage{}, ErrNotFound
	}
	pg.Data = json.RawMessage(data)
	return pg, err
}

func (p *Postgres) PlayerProgressPages(ctx context.Context, gameID int, pageKey string) ([]PlayerProgressPage, error) {
	rows, err := p.pool.Query(ctx, `SELECT profileid, page_key, data::text, modified FROM player_progress
		WHERE gameid = $1 AND ($2 = '' OR page_key = $2) ORDER BY profileid, page_key`, gameID, pageKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlayerProgressPage
	for rows.Next() {
		pg := PlayerProgressPage{GameID: gameID}
		var data string
		if err := rows.Scan(&pg.ProfileID, &pg.PageKey, &data, &pg.Modified); err != nil {
			return nil, err
		}
		pg.Data = json.RawMessage(data)
		out = append(out, pg)
	}
	return out, rows.Err()
}

func (p *Postgres) PutPlayerProgress(ctx context.Context, pg PlayerProgressPage) error {
	if err := sakeValidJSON(pg.Data); err != nil {
		return err
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO player_progress (gameid, profileid, page_key, data) VALUES ($1, $2, $3, $4::json)
		ON CONFLICT (gameid, profileid, page_key) DO UPDATE SET data = EXCLUDED.data, modified = now()`,
		pg.GameID, pg.ProfileID, pg.PageKey, string(pg.Data))
	return err
}

func (p *Postgres) UpdatePlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string, update func(old json.RawMessage) (json.RawMessage, error)) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		// A 'null' placeholder row lets FOR UPDATE serialize writers of a new page.
		if _, err := tx.Exec(ctx, `INSERT INTO player_progress (gameid, profileid, page_key, data) VALUES ($1, $2, $3, 'null')
			ON CONFLICT DO NOTHING`, gameID, profileID, pageKey); err != nil {
			return err
		}
		var current string
		if err := tx.QueryRow(ctx, `SELECT data::text FROM player_progress WHERE gameid = $1 AND profileid = $2 AND page_key = $3 FOR UPDATE`,
			gameID, profileID, pageKey).Scan(&current); err != nil {
			return err
		}
		var old json.RawMessage
		if current != "null" {
			old = json.RawMessage(current)
		}
		data, err := update(old)
		if err != nil {
			return err
		}
		if data == nil {
			if old == nil {
				_, err = tx.Exec(ctx, `DELETE FROM player_progress WHERE gameid = $1 AND profileid = $2 AND page_key = $3`, gameID, profileID, pageKey)
			}
			return err
		}
		if err := sakeValidJSON(data); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE player_progress SET data = $4::json, modified = now() WHERE gameid = $1 AND profileid = $2 AND page_key = $3`,
			gameID, profileID, pageKey, string(data))
		return err
	})
}

func (p *Postgres) Leaderboard(ctx context.Context, gameID int, baseKey string) (Leaderboard, error) {
	l := Leaderboard{GameID: gameID, BaseKey: baseKey}
	var data string
	err := p.pool.QueryRow(ctx, `SELECT data::text, modified FROM leaderboards WHERE gameid = $1 AND base_key = $2`,
		gameID, baseKey).Scan(&data, &l.Modified)
	if errors.Is(err, pgx.ErrNoRows) {
		return Leaderboard{}, ErrNotFound
	}
	l.Data = json.RawMessage(data)
	return l, err
}

func (p *Postgres) PutLeaderboard(ctx context.Context, l Leaderboard) error {
	if err := sakeValidJSON(l.Data); err != nil {
		return err
	}
	if l.Modified.IsZero() {
		l.Modified = time.Now()
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO leaderboards (gameid, base_key, data, modified) VALUES ($1, $2, $3::json, $4)
		ON CONFLICT (gameid, base_key) DO UPDATE SET data = EXCLUDED.data, modified = EXCLUDED.modified`,
		l.GameID, l.BaseKey, string(l.Data), l.Modified)
	return err
}

func (p *Postgres) GSACatalog(ctx context.Context) (GSACatalog, error) {
	var c GSACatalog
	rows, err := p.pool.Query(ctx, `SELECT id, name, keys, modified, active FROM gsa_services ORDER BY id`)
	if err != nil {
		return c, err
	}
	c.Services, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (GSAService, error) {
		var s GSAService
		return s, r.Scan(&s.ID, &s.Name, &s.Keys, &s.Modified, &s.Active)
	})
	if err != nil {
		return c, err
	}
	rows, err = p.pool.Query(ctx, `SELECT id, service_id, name, fsvid, num1, num2, modified, active FROM gsa_files ORDER BY id`)
	if err != nil {
		return c, err
	}
	c.Files, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (GSAFile, error) {
		var f GSAFile
		return f, r.Scan(&f.ID, &f.ServiceID, &f.Name, &f.FSVID, &f.Num1, &f.Num2, &f.Modified, &f.Active)
	})
	if err != nil {
		return c, err
	}
	rows, err = p.pool.Query(ctx, `SELECT id, service_id, keys, modified FROM gsa_detection ORDER BY id`)
	if err != nil {
		return c, err
	}
	c.Detections, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (GSADetection, error) {
		var d GSADetection
		return d, r.Scan(&d.ID, &d.ServiceID, &d.Keys, &d.Modified)
	})
	if err != nil {
		return c, err
	}
	rows, err = p.pool.Query(ctx, `SELECT service_id, product_id FROM gsa_visible_services ORDER BY service_id, product_id`)
	if err != nil {
		return c, err
	}
	c.Visible, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (GSAVisibility, error) {
		var v GSAVisibility
		return v, r.Scan(&v.ServiceID, &v.ProductID)
	})
	return c, err
}

func (p *Postgres) GSAReplaceCatalog(ctx context.Context, c GSACatalog) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM gsa_services; DELETE FROM gsa_files; DELETE FROM gsa_detection; DELETE FROM gsa_visible_services`); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"gsa_services"}, []string{"id", "name", "keys", "modified", "active"},
			pgx.CopyFromSlice(len(c.Services), func(i int) ([]any, error) {
				s := c.Services[i]
				return []any{s.ID, s.Name, s.Keys, s.Modified, s.Active}, nil
			})); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"gsa_files"}, []string{"id", "service_id", "name", "fsvid", "num1", "num2", "modified", "active"},
			pgx.CopyFromSlice(len(c.Files), func(i int) ([]any, error) {
				f := c.Files[i]
				return []any{f.ID, f.ServiceID, f.Name, f.FSVID, f.Num1, f.Num2, f.Modified, f.Active}, nil
			})); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"gsa_detection"}, []string{"id", "service_id", "keys", "modified"},
			pgx.CopyFromSlice(len(c.Detections), func(i int) ([]any, error) {
				d := c.Detections[i]
				return []any{d.ID, d.ServiceID, d.Keys, d.Modified}, nil
			})); err != nil {
			return err
		}
		_, err := tx.CopyFrom(ctx, pgx.Identifier{"gsa_visible_services"}, []string{"service_id", "product_id"},
			pgx.CopyFromSlice(len(c.Visible), func(i int) ([]any, error) {
				return []any{c.Visible[i].ServiceID, c.Visible[i].ProductID}, nil
			}))
		return err
	})
}

func (p *Postgres) GSAPutUserImage(ctx context.Context, img GSAUserImage) error {
	if img.Data == nil {
		img.Data = []byte{}
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO gsa_user_images (profileid, picnum, chaticon, fake_path, data) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (profileid, picnum, chaticon) DO UPDATE SET fake_path = EXCLUDED.fake_path, data = EXCLUDED.data`,
		img.ProfileID, img.PicNum, img.ChatIcon, img.FakePath, img.Data)
	return err
}

func (p *Postgres) GSAUserImage(ctx context.Context, fakePath string, chatIcon bool) ([]byte, error) {
	var data []byte
	err := p.pool.QueryRow(ctx, `SELECT data FROM gsa_user_images WHERE fake_path = $1 AND chaticon = $2 ORDER BY profileid, picnum LIMIT 1`,
		fakePath, chatIcon).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return data, err
}

func (p *Postgres) GSAPutUserFile(ctx context.Context, f GSAUserFile) error {
	if f.Data == nil {
		f.Data = []byte{}
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO gsa_user_files (profileid, filename, fake_path, data) VALUES ($1, $2, $3, $4)
		ON CONFLICT (profileid, filename) DO UPDATE SET fake_path = EXCLUDED.fake_path, data = EXCLUDED.data`,
		f.ProfileID, f.Name, f.FakePath, f.Data)
	return err
}

func (p *Postgres) GSAUserFile(ctx context.Context, fakePath string) ([]byte, error) {
	var data []byte
	err := p.pool.QueryRow(ctx, `SELECT data FROM gsa_user_files WHERE fake_path = $1 ORDER BY profileid, filename LIMIT 1`, fakePath).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return data, err
}

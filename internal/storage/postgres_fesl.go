package storage

import (
	"context"
	"time"
)

func (p *Postgres) FESLGameFeatures(ctx context.Context, userID int64, gameID int) ([]FESLGameFeature, error) {
	rows, err := p.pool.Query(ctx, `SELECT feature_id, status, expires_at, expiration_days, message
		FROM fesl_game_features WHERE userid = $1 AND gameid = $2 ORDER BY feature_id`, userID, gameID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FESLGameFeature
	for rows.Next() {
		f := FESLGameFeature{UserID: userID, GameID: gameID}
		if err := rows.Scan(&f.FeatureID, &f.Status, &f.ExpiresAt, &f.ExpirationDays, &f.Message); err != nil {
			return nil, err
		}
		if f.ExpiresAt != nil {
			t := f.ExpiresAt.UTC()
			f.ExpiresAt = &t
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (p *Postgres) SetFESLGameFeature(ctx context.Context, f FESLGameFeature) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO fesl_game_features
		(userid, gameid, feature_id, status, expires_at, expiration_days, message) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (userid, gameid, feature_id) DO UPDATE SET status = EXCLUDED.status,
		expires_at = EXCLUDED.expires_at, expiration_days = EXCLUDED.expiration_days, message = EXCLUDED.message`,
		f.UserID, f.GameID, f.FeatureID, f.Status, f.ExpiresAt, f.ExpirationDays, f.Message)
	return err
}

func (p *Postgres) DeleteFESLGameFeature(ctx context.Context, userID int64, gameID, featureID int) error {
	tag, err := p.pool.Exec(ctx, `DELETE FROM fesl_game_features WHERE userid = $1 AND gameid = $2 AND feature_id = $3`,
		userID, gameID, featureID)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNotFound
	}
	return err
}

func (p *Postgres) FESLInventory(ctx context.Context, q FESLInventoryQuery) ([]FESLInventoryItem, error) {
	if len(q.ObjectIDs) == 0 {
		return nil, nil
	}
	rows, err := p.pool.Query(ctx, `SELECT entitle_id, object_id, edition_no, date_entitled, use_count
		FROM fesl_object_inventory WHERE userid = $1 AND gameid = $2 AND domain = $3 AND subdomain = $4
		AND partition_key = $5 AND object_id = ANY($6) ORDER BY date_entitled, entitle_id`,
		q.UserID, q.GameID, q.Domain, q.Subdomain, q.Partition, q.ObjectIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FESLInventoryItem
	for rows.Next() {
		it := FESLInventoryItem{UserID: q.UserID, GameID: q.GameID, Domain: q.Domain, Subdomain: q.Subdomain, Partition: q.Partition}
		if err := rows.Scan(&it.EntitleID, &it.ObjectID, &it.EditionNo, &it.DateEntitled, &it.UseCount); err != nil {
			return nil, err
		}
		it.DateEntitled = it.DateEntitled.UTC()
		out = append(out, it)
	}
	return out, rows.Err()
}

func (p *Postgres) AddFESLInventoryItem(ctx context.Context, it FESLInventoryItem) error {
	if it.ObjectID == "" {
		return ErrInvalid
	}
	if it.DateEntitled.IsZero() {
		it.DateEntitled = time.Now()
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO fesl_object_inventory (userid, gameid, entitle_id, domain, subdomain,
		partition_key, object_id, edition_no, date_entitled, use_count) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		it.UserID, it.GameID, it.EntitleID, it.Domain, it.Subdomain, it.Partition, it.ObjectID, it.EditionNo,
		it.DateEntitled, it.UseCount)
	if _, ok := uniqueViolation(err); ok {
		return ErrConflict
	}
	return err
}

func (p *Postgres) DeleteFESLInventoryItem(ctx context.Context, userID int64, gameID int, entitleID int64) error {
	tag, err := p.pool.Exec(ctx, `DELETE FROM fesl_object_inventory WHERE userid = $1 AND gameid = $2 AND entitle_id = $3`,
		userID, gameID, entitleID)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNotFound
	}
	return err
}

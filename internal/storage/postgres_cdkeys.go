package storage

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// cdkeyLock is the pg_advisory_xact_lock class that serializes one profile's
// registrations ("cdky" in ASCII).
const cdkeyLock = 0x63646b79

const cdkeyColumns = `id, gameid, cdkey, cdkey_md5, inserted_by_user`

type cdkeyQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func cdkeyScan(row pgx.Row) (CDKey, error) {
	var k CDKey
	err := row.Scan(&k.ID, &k.GameID, &k.Key, &k.Hash, &k.InsertedByUser)
	if errors.Is(err, pgx.ErrNoRows) {
		return CDKey{}, ErrNotFound
	}
	return k, err
}

func cdkeyCreate(ctx context.Context, q cdkeyQuerier, gameID int, key string, byUser bool) (CDKey, error) {
	if err := cdkeyValidate(gameID, key); err != nil {
		return CDKey{}, err
	}
	k, err := cdkeyScan(q.QueryRow(ctx, `INSERT INTO cdkeys (gameid, cdkey, cdkey_md5, inserted_by_user)
		VALUES ($1, $2, $3, $4) ON CONFLICT (gameid, cdkey_md5) DO NOTHING RETURNING `+cdkeyColumns,
		gameID, key, CDKeyHash(key), byUser))
	if errors.Is(err, ErrNotFound) {
		return CDKey{}, ErrConflict
	}
	return k, err
}

func cdkeyFind(ctx context.Context, q cdkeyQuerier, gameID int, keyOrHash string) (CDKey, error) {
	return cdkeyScan(q.QueryRow(ctx, `SELECT `+cdkeyColumns+` FROM cdkeys
		WHERE gameid = $1 AND (cdkey = $2 OR cdkey_md5 = $3) ORDER BY id LIMIT 1`,
		gameID, keyOrHash, cdkeyNormalHash(keyOrHash)))
}

func cdkeyProfileKey(ctx context.Context, q cdkeyQuerier, gameID, profileID int) (CDKey, error) {
	return cdkeyScan(q.QueryRow(ctx, `SELECT k.id, k.gameid, k.cdkey, k.cdkey_md5, k.inserted_by_user
		FROM profile_cdkeys p JOIN cdkeys k ON k.id = p.cdkey_id
		WHERE p.profileid = $1 AND k.gameid = $2 ORDER BY p.id LIMIT 1`, profileID, gameID))
}

func cdkeyRule(ctx context.Context, q cdkeyQuerier, gameID int) (bool, error) {
	var fail bool
	err := q.QueryRow(ctx, `SELECT fail_if_not_found FROM cdkey_rules WHERE gameid = $1`, gameID).Scan(&fail)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return fail, err
}

func (p *Postgres) CreateCDKey(ctx context.Context, gameID int, key string, insertedByUser bool) (CDKey, error) {
	return cdkeyCreate(ctx, p.pool, gameID, key, insertedByUser)
}

func (p *Postgres) FindCDKey(ctx context.Context, gameID int, keyOrHash string) (CDKey, error) {
	return cdkeyFind(ctx, p.pool, gameID, keyOrHash)
}

func (p *Postgres) CDKeyByHash(ctx context.Context, gameID int, hash string) (CDKey, error) {
	return cdkeyScan(p.pool.QueryRow(ctx, `SELECT `+cdkeyColumns+` FROM cdkeys
		WHERE gameid = $1 AND cdkey_md5 = $2`, gameID, cdkeyNormalHash(hash)))
}

func (p *Postgres) DeleteCDKey(ctx context.Context, id int64) error {
	tag, err := p.pool.Exec(ctx, `DELETE FROM cdkeys WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (p *Postgres) CDKeyProfiles(ctx context.Context, cdkeyID int64) ([]int, error) {
	rows, err := p.pool.Query(ctx, `SELECT profileid FROM profile_cdkeys WHERE cdkey_id = $1 ORDER BY id`, cdkeyID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

func (p *Postgres) ProfileCDKey(ctx context.Context, gameID, profileID int) (CDKey, error) {
	return cdkeyProfileKey(ctx, p.pool, gameID, profileID)
}

func (p *Postgres) AssociateCDKey(ctx context.Context, gameID int, key string, profileID int) error {
	if err := cdkeyValidate(gameID, key); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, $2::integer)`, cdkeyLock, profileID); err != nil {
			return err
		}
		if _, err := cdkeyProfileKey(ctx, tx, gameID, profileID); err == nil {
			return ErrCDKeyAlreadySet
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		k, err := cdkeyFind(ctx, tx, gameID, key)
		if errors.Is(err, ErrNotFound) {
			fail, err := cdkeyRule(ctx, tx, gameID)
			if err != nil {
				return err
			}
			if fail {
				return ErrBadCDKey
			}
			if k, err = cdkeyCreate(ctx, tx, gameID, key, true); errors.Is(err, ErrConflict) {
				k, err = cdkeyFind(ctx, tx, gameID, key)
			}
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO profile_cdkeys (cdkey_id, profileid) VALUES ($1, $2)`, k.ID, profileID)
		return err
	})
}

func (p *Postgres) CDKeyRule(ctx context.Context, gameID int) (bool, error) {
	return cdkeyRule(ctx, p.pool, gameID)
}

func (p *Postgres) SetCDKeyRule(ctx context.Context, gameID int, failIfNotFound bool) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO cdkey_rules (gameid, fail_if_not_found) VALUES ($1, $2)
		ON CONFLICT (gameid) DO UPDATE SET fail_if_not_found = excluded.fail_if_not_found`, gameID, failIfNotFound)
	return err
}

func (p *Postgres) CDKeyValid(ctx context.Context, gameID int, keyOrHash string) (bool, error) {
	fail, err := cdkeyRule(ctx, p.pool, gameID)
	if err != nil || !fail {
		return err == nil, err
	}
	_, err = cdkeyFind(ctx, p.pool, gameID, keyOrHash)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (p *Postgres) ImportCDKey(ctx context.Context, k CDKey) (bool, error) {
	if k.ID <= 0 {
		return false, ErrInvalid
	}
	if err := cdkeyValidate(k.GameID, k.Key); err != nil {
		return false, err
	}
	if k.Hash == "" {
		k.Hash = CDKeyHash(k.Key)
	}
	var inserted bool
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO cdkeys (id, gameid, cdkey, cdkey_md5, inserted_by_user)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT (id) DO NOTHING`,
			k.ID, k.GameID, k.Key, cdkeyNormalHash(k.Hash), k.InsertedByUser)
		if _, ok := uniqueViolation(err); ok {
			return ErrConflict
		}
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		inserted = true
		return acctBumpIdentity(ctx, tx, "cdkeys")
	})
	return inserted && err == nil, err
}

func (p *Postgres) ImportProfileCDKey(ctx context.Context, id, cdkeyID int64, profileID int) (bool, error) {
	if id <= 0 {
		return false, ErrInvalid
	}
	var inserted bool
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO profile_cdkeys (id, cdkey_id, profileid) VALUES ($1, $2, $3)
			ON CONFLICT (id) DO NOTHING`, id, cdkeyID, profileID)
		if acctForeignKey(err) {
			return ErrNotFound
		}
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		inserted = true
		return acctBumpIdentity(ctx, tx, "profile_cdkeys")
	})
	return inserted && err == nil, err
}

package storage

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

const usermodeColumns = `id, channel_mask, host_mask, machine_id, comment, profile_id, mode_flags,
	game_id, expires_at, set_by_nick, set_by_host, set_by_pid, set_at`

func scanUsermode(row pgx.Row) (PeerchatUsermode, error) {
	var m PeerchatUsermode
	var expires *time.Time
	err := row.Scan(&m.ID, &m.ChannelMask, &m.HostMask, &m.MachineID, &m.Comment, &m.ProfileID,
		&m.ModeFlags, &m.GameID, &expires, &m.SetByNick, &m.SetByHost, &m.SetByPID, &m.SetAt)
	if expires != nil {
		m.ExpiresAt = expires.UTC()
	}
	m.SetAt = m.SetAt.UTC()
	return m, err
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (p *Postgres) CreatePeerchatUsermode(ctx context.Context, m PeerchatUsermode) (PeerchatUsermode, error) {
	m, err := normalizeUsermode(m)
	if err != nil {
		return m, err
	}
	row := p.pool.QueryRow(ctx, `INSERT INTO peerchat_usermodes (channel_mask, host_mask, machine_id,
		comment, profile_id, mode_flags, game_id, expires_at, set_by_nick, set_by_host, set_by_pid, set_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING `+usermodeColumns,
		m.ChannelMask, m.HostMask, m.MachineID, m.Comment, m.ProfileID, m.ModeFlags, m.GameID,
		nullTime(m.ExpiresAt), m.SetByNick, m.SetByHost, m.SetByPID, m.SetAt)
	return scanUsermode(row)
}

func (p *Postgres) PeerchatUsermodes(ctx context.Context, now time.Time) ([]PeerchatUsermode, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+usermodeColumns+` FROM peerchat_usermodes
		WHERE expires_at IS NULL OR expires_at > $1 ORDER BY id`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PeerchatUsermode{}
	for rows.Next() {
		m, err := scanUsermode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (p *Postgres) DeletePeerchatUsermode(ctx context.Context, id int64) (PeerchatUsermode, error) {
	m, err := scanUsermode(p.pool.QueryRow(ctx,
		`DELETE FROM peerchat_usermodes WHERE id = $1 RETURNING `+usermodeColumns, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return PeerchatUsermode{}, ErrNotFound
	}
	return m, err
}

const chanpropsColumns = `id, channel_mask, password, entry_msg, comment, topic, group_name, user_limit,
	mode_flags, only_owner, expires_at, set_by_nick, set_by_host, set_by_pid, set_at`

func scanChanprops(row pgx.Row) (PeerchatChanprops, error) {
	var c PeerchatChanprops
	var expires *time.Time
	err := row.Scan(&c.ID, &c.ChannelMask, &c.Password, &c.EntryMsg, &c.Comment, &c.Topic, &c.GroupName,
		&c.Limit, &c.ModeFlags, &c.OnlyOwner, &expires, &c.SetByNick, &c.SetByHost, &c.SetByPID, &c.SetAt)
	if expires != nil {
		c.ExpiresAt = expires.UTC()
	}
	c.SetAt = c.SetAt.UTC()
	return c, err
}

func (p *Postgres) SetPeerchatChanprops(ctx context.Context, c PeerchatChanprops) (PeerchatChanprops, error) {
	c, err := normalizeChanprops(c)
	if err != nil {
		return c, err
	}
	row := p.pool.QueryRow(ctx, `INSERT INTO peerchat_chanprops (channel_mask, password, entry_msg, comment,
		topic, group_name, user_limit, mode_flags, only_owner, expires_at, set_by_nick, set_by_host,
		set_by_pid, set_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (channel_mask) DO UPDATE SET password = EXCLUDED.password,
		entry_msg = EXCLUDED.entry_msg, comment = EXCLUDED.comment, topic = EXCLUDED.topic,
		group_name = EXCLUDED.group_name, user_limit = EXCLUDED.user_limit,
		mode_flags = EXCLUDED.mode_flags, only_owner = EXCLUDED.only_owner,
		expires_at = EXCLUDED.expires_at, set_by_nick = EXCLUDED.set_by_nick,
		set_by_host = EXCLUDED.set_by_host, set_by_pid = EXCLUDED.set_by_pid, set_at = EXCLUDED.set_at
		RETURNING `+chanpropsColumns,
		c.ChannelMask, c.Password, c.EntryMsg, c.Comment, c.Topic, c.GroupName, c.Limit, c.ModeFlags,
		c.OnlyOwner, nullTime(c.ExpiresAt), c.SetByNick, c.SetByHost, c.SetByPID, c.SetAt)
	return scanChanprops(row)
}

func (p *Postgres) PeerchatChanprops(ctx context.Context) ([]PeerchatChanprops, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+chanpropsColumns+` FROM peerchat_chanprops ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PeerchatChanprops{}
	for rows.Next() {
		c, err := scanChanprops(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (p *Postgres) DeletePeerchatChanprops(ctx context.Context, mask string) error {
	tag, err := p.pool.Exec(ctx, `DELETE FROM peerchat_chanprops WHERE channel_mask = lower($1)`, mask)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (p *Postgres) PeerchatOperFlags(ctx context.Context, profileID int) (int, error) {
	var flags int
	err := p.pool.QueryRow(ctx, `SELECT oper_flags FROM peerchat_opers WHERE profile_id = $1`, profileID).Scan(&flags)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return flags, err
}

func (p *Postgres) SetPeerchatOper(ctx context.Context, profileID, flags int) error {
	if profileID <= 0 {
		return ErrInvalid
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO peerchat_opers (profile_id, oper_flags) VALUES ($1, $2)
		ON CONFLICT (profile_id) DO UPDATE SET oper_flags = EXCLUDED.oper_flags, set_at = now()`, profileID, flags)
	return err
}

func (p *Postgres) DeletePeerchatOper(ctx context.Context, profileID int) error {
	tag, err := p.pool.Exec(ctx, `DELETE FROM peerchat_opers WHERE profile_id = $1`, profileID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (p *Postgres) ImportPeerchatUsermode(ctx context.Context, m PeerchatUsermode) (bool, error) {
	m, err := normalizeUsermode(m)
	if err != nil || m.ID <= 0 {
		return false, ErrInvalid
	}
	var inserted bool
	err = pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO peerchat_usermodes (id, channel_mask, host_mask, machine_id,
			comment, profile_id, mode_flags, game_id, expires_at, set_by_nick, set_by_host, set_by_pid, set_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) ON CONFLICT (id) DO NOTHING`,
			m.ID, m.ChannelMask, m.HostMask, m.MachineID, m.Comment, m.ProfileID, m.ModeFlags, m.GameID,
			nullTime(m.ExpiresAt), m.SetByNick, m.SetByHost, m.SetByPID, m.SetAt)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		inserted = true
		return acctBumpIdentity(ctx, tx, "peerchat_usermodes")
	})
	return inserted && err == nil, err
}

func (p *Postgres) ImportPeerchatChanprops(ctx context.Context, c PeerchatChanprops) (bool, error) {
	c, err := normalizeChanprops(c)
	if err != nil || c.ID <= 0 {
		return false, ErrInvalid
	}
	var inserted bool
	err = pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO peerchat_chanprops (id, channel_mask, password, entry_msg, comment,
			topic, group_name, user_limit, mode_flags, only_owner, expires_at, set_by_nick, set_by_host,
			set_by_pid, set_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			ON CONFLICT (id) DO NOTHING`,
			c.ID, c.ChannelMask, c.Password, c.EntryMsg, c.Comment, c.Topic, c.GroupName, c.Limit, c.ModeFlags,
			c.OnlyOwner, nullTime(c.ExpiresAt), c.SetByNick, c.SetByHost, c.SetByPID, c.SetAt)
		if _, ok := uniqueViolation(err); ok {
			return ErrConflict
		}
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		inserted = true
		return acctBumpIdentity(ctx, tx, "peerchat_chanprops")
	})
	return inserted && err == nil, err
}

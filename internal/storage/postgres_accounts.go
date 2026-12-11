package storage

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const acctUserColumns = `id, email, password_md5, password_enc, partnercode, publicmask, videocard1ram, videocard2ram, cpuspeed,
	cpubrandid, connectionid, connectionspeed, hasnetwork, email_verified, deleted, created_at`

func acctScanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.PasswordMD5, &u.PasswordEnc, &u.PartnerCode, &u.PublicMask, &u.VideoCard1RAM,
		&u.VideoCard2RAM, &u.CPUSpeed, &u.CPUBrandID, &u.ConnectionID, &u.ConnectionSpeed, &u.HasNetwork,
		&u.EmailVerified, &u.Deleted, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// acctBumpIdentity moves a table's identity past explicitly inserted IDs.
func acctBumpIdentity(ctx context.Context, tx pgx.Tx, table string) error {
	_, err := tx.Exec(ctx, `SELECT setval(pg_get_serial_sequence('`+table+`', 'id'),
		greatest((SELECT max(id) FROM `+table+`), 1))`)
	return err
}

func (p *Postgres) CreateUser(ctx context.Context, u User) (User, error) {
	u.Email = foldName(u.Email)
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	args := []any{u.Email, u.PasswordMD5, u.PartnerCode, u.PublicMask, u.VideoCard1RAM, u.VideoCard2RAM,
		u.CPUSpeed, u.CPUBrandID, u.ConnectionID, u.ConnectionSpeed, u.HasNetwork, u.EmailVerified, u.PasswordEnc}
	cols := `email, password_md5, partnercode, publicmask, videocard1ram, videocard2ram, cpuspeed, cpubrandid,
		connectionid, connectionspeed, hasnetwork, email_verified, password_enc`
	vals := `$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13`
	if u.ID != 0 {
		cols, vals, args = "id, "+cols, "$14, "+vals, append(args, u.ID)
	}
	row := tx.QueryRow(ctx, `INSERT INTO users (`+cols+`) VALUES (`+vals+`) RETURNING `+acctUserColumns, args...)
	out, err := acctScanUser(row)
	if _, ok := uniqueViolation(err); ok {
		return User{}, ErrConflict
	}
	if err != nil {
		return User{}, err
	}
	if u.ID != 0 {
		if err := acctBumpIdentity(ctx, tx, "users"); err != nil {
			return User{}, err
		}
	}
	return out, tx.Commit(ctx)
}

func (p *Postgres) UserByID(ctx context.Context, id int64) (User, error) {
	return acctScanUser(p.pool.QueryRow(ctx, `SELECT `+acctUserColumns+` FROM users WHERE id = $1 AND NOT deleted`, id))
}

func (p *Postgres) UserByEmail(ctx context.Context, email string, partner int) (User, error) {
	return acctScanUser(p.pool.QueryRow(ctx, `SELECT `+acctUserColumns+` FROM users
		WHERE email = $1 AND ($2 = -1 OR partnercode = $2) AND NOT deleted ORDER BY id LIMIT 1`,
		foldName(email), partner))
}

func (p *Postgres) UpdateUser(ctx context.Context, u User) error {
	tag, err := p.pool.Exec(ctx, `UPDATE users SET email = $2,
		password_md5 = CASE WHEN $3 = '' THEN password_md5 ELSE $3 END, publicmask = $4, videocard1ram = $5,
		videocard2ram = $6, cpuspeed = $7, cpubrandid = $8, connectionid = $9, connectionspeed = $10,
		hasnetwork = $11, email_verified = $12 WHERE id = $1 AND NOT deleted`,
		u.ID, foldName(u.Email), u.PasswordMD5, u.PublicMask, u.VideoCard1RAM, u.VideoCard2RAM, u.CPUSpeed,
		u.CPUBrandID, u.ConnectionID, u.ConnectionSpeed, u.HasNetwork, u.EmailVerified)
	if _, ok := uniqueViolation(err); ok {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) DeleteUser(ctx context.Context, id int64) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE users SET deleted = true WHERE id = $1 AND NOT deleted`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE profiles SET deleted = true WHERE userid = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const acctProfileColumns = `p.id, p.userid, p.partnercode, p.nick, p.uniquenick, p.namespaceid, p.firstname, p.lastname,
	p.homepage, p.icquin, p.zipcode, p.sex, p.pic, p.ooc, p.ind, p.inc, p.i1, p.o1, p.mar, p.chc, p.conn,
	p.birthday, p.lon, p.lat, p.aimname, p.countrycode, p.videocard1string, p.videocard2string, p.osstring,
	p.admin, p.deleted, p.created_at`

func acctScanProfile(row pgx.Row) (Profile, error) {
	var p Profile
	var birthday *time.Time
	err := row.Scan(&p.ID, &p.UserID, &p.PartnerCode, &p.Nick, &p.Uniquenick, &p.NamespaceID, &p.Firstname,
		&p.Lastname, &p.Homepage, &p.ICQUIN, &p.Zipcode, &p.Sex, &p.Pic, &p.Ooc, &p.Ind, &p.Inc, &p.I1, &p.O1,
		&p.Mar, &p.Chc, &p.Conn, &birthday, &p.Lon, &p.Lat, &p.AIMName, &p.CountryCode, &p.VideoCard1String,
		&p.VideoCard2String, &p.OSString, &p.Admin, &p.Deleted, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrNotFound
	}
	if birthday != nil {
		p.Birthday = Date{birthday.Year(), int(birthday.Month()), birthday.Day()}
	}
	return p, err
}

func acctBirthday(d Date) *time.Time {
	if !d.Valid() {
		return nil
	}
	t := time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC)
	return &t
}

// acctProfileArgs are the mutable columns, $2 to $29 after the ID or user.
func acctProfileArgs(p Profile) []any {
	return []any{p.Nick, p.Uniquenick, p.NamespaceID, p.Firstname, p.Lastname, p.Homepage, p.ICQUIN,
		p.Zipcode, p.Sex, p.Pic, p.Ooc, p.Ind, p.Inc, p.I1, p.O1, p.Mar, p.Chc, p.Conn, acctBirthday(p.Birthday),
		p.Lon, p.Lat, p.AIMName, p.CountryCode, p.VideoCard1String, p.VideoCard2String, p.OSString}
}

const acctProfileMutable = `nick, uniquenick, namespaceid, firstname, lastname, homepage, icquin, zipcode, sex, pic,
	ooc, ind, inc, i1, o1, mar, chc, conn, birthday, lon, lat, aimname, countrycode, videocard1string,
	videocard2string, osstring`

func (p *Postgres) CreateProfile(ctx context.Context, pr Profile) (Profile, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Profile{}, err
	}
	defer tx.Rollback(ctx)
	var partner int
	err = tx.QueryRow(ctx, `SELECT partnercode FROM users WHERE id = $1 AND NOT deleted`, pr.UserID).Scan(&partner)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrNotFound
	}
	if err != nil {
		return Profile{}, err
	}
	args := append([]any{pr.UserID, partner}, acctProfileArgs(pr)...)
	cols := "userid, partnercode, " + acctProfileMutable
	vals := "$1, $2"
	for i := 3; i <= len(args); i++ {
		vals += ", $" + strconv.Itoa(i)
	}
	if pr.ID != 0 {
		args = append(args, pr.ID)
		cols, vals = "id, "+cols, "$"+strconv.Itoa(len(args))+", "+vals
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO profiles (`+cols+`) VALUES (`+vals+`) RETURNING id`, args...).Scan(&id)
	if _, ok := uniqueViolation(err); ok {
		return Profile{}, ErrConflict
	}
	if err != nil {
		return Profile{}, err
	}
	if pr.ID != 0 {
		if err := acctBumpIdentity(ctx, tx, "profiles"); err != nil {
			return Profile{}, err
		}
	}
	out, err := acctScanProfile(tx.QueryRow(ctx, `SELECT `+acctProfileColumns+` FROM profiles p WHERE p.id = $1`, id))
	if err != nil {
		return Profile{}, err
	}
	return out, tx.Commit(ctx)
}

const acctLiveProfile = `NOT p.deleted AND EXISTS (SELECT 1 FROM users u WHERE u.id = p.userid AND NOT u.deleted)`

func (p *Postgres) ProfileByID(ctx context.Context, id int64) (Profile, error) {
	return acctScanProfile(p.pool.QueryRow(ctx, `SELECT `+acctProfileColumns+` FROM profiles p WHERE p.id = $1 AND `+
		acctLiveProfile, id))
}

func (p *Postgres) FindProfiles(ctx context.Context, q ProfileQuery) ([]Profile, error) {
	if !q.narrow() {
		return nil, ErrInvalid
	}
	limit := int64(q.Limit)
	if limit <= 0 {
		limit = 1 << 62
	}
	rows, err := p.pool.Query(ctx, `SELECT `+acctProfileColumns+` FROM profiles p WHERE `+acctLiveProfile+`
		AND ($1 = 0 OR p.userid = $1) AND ($2 = '' OR lower(p.nick) = lower($2))
		AND ($3 = '' OR lower(p.uniquenick) = lower($3)) AND ($4::integer[] IS NULL OR p.namespaceid = ANY($4))
		AND ($5 = -1 OR p.partnercode = $5)
		AND (NOT $7 OR (p.uniquenick <> '' AND strpos(lower(p.uniquenick), lower($8)) > 0)) ORDER BY p.id LIMIT $6`,
		q.UserID, q.Nick, q.Uniquenick, q.NamespaceIDs, q.PartnerCode, limit, q.SearchUniquenicks, q.UniquenickContains)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		pr, err := acctScanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, pr)
	}
	return out, rows.Err()
}

func (p *Postgres) UpdateProfile(ctx context.Context, pr Profile) error {
	args := append([]any{pr.ID}, acctProfileArgs(pr)...)
	set := ""
	for i, col := range strings.Split(strings.Join(strings.Fields(acctProfileMutable), ""), ",") {
		if i > 0 {
			set += ", "
		}
		set += col + " = $" + strconv.Itoa(i+2)
	}
	tag, err := p.pool.Exec(ctx, `UPDATE profiles p SET `+set+` WHERE p.id = $1 AND `+acctLiveProfile, args...)
	if _, ok := uniqueViolation(err); ok {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) DeleteProfile(ctx context.Context, id int64) error {
	tag, err := p.pool.Exec(ctx, `UPDATE profiles SET deleted = true WHERE id = $1 AND NOT deleted`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) acctAddPair(ctx context.Context, table string, from, to int64) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO `+table+` (from_profileid, to_profileid) VALUES ($1, $2)
		ON CONFLICT DO NOTHING`, from, to)
	if acctForeignKey(err) {
		return ErrNotFound
	}
	return err
}

func (p *Postgres) acctRemovePair(ctx context.Context, table string, from, to int64) (bool, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM `+table+` WHERE from_profileid = $1 AND to_profileid = $2`, from, to)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (p *Postgres) acctPairs(ctx context.Context, table string, id int64, reverse bool) ([]int64, error) {
	mine, other := "from_profileid", "to_profileid"
	if reverse {
		mine, other = other, mine
	}
	rows, err := p.pool.Query(ctx, `SELECT t.`+other+` FROM `+table+` t JOIN profiles p ON p.id = t.`+other+`
		WHERE t.`+mine+` = $1 AND `+acctLiveProfile+` ORDER BY 1`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func (p *Postgres) AddBuddy(ctx context.Context, from, to int64) error {
	return p.acctAddPair(ctx, "buddies", from, to)
}

func (p *Postgres) RemoveBuddy(ctx context.Context, from, to int64) (bool, error) {
	return p.acctRemovePair(ctx, "buddies", from, to)
}

func (p *Postgres) Buddies(ctx context.Context, from int64) ([]int64, error) {
	return p.acctPairs(ctx, "buddies", from, false)
}

func (p *Postgres) BuddiesOf(ctx context.Context, to int64) ([]int64, error) {
	return p.acctPairs(ctx, "buddies", to, true)
}

func (p *Postgres) AddBlock(ctx context.Context, from, to int64) error {
	return p.acctAddPair(ctx, "blocks", from, to)
}

func (p *Postgres) RemoveBlock(ctx context.Context, from, to int64) (bool, error) {
	return p.acctRemovePair(ctx, "blocks", from, to)
}

func (p *Postgres) Blocks(ctx context.Context, from int64) ([]int64, error) {
	return p.acctPairs(ctx, "blocks", from, false)
}

func (p *Postgres) BlockedBy(ctx context.Context, to int64) ([]int64, error) {
	return p.acctPairs(ctx, "blocks", to, true)
}

func (p *Postgres) AddBuddyRequest(ctx context.Context, r BuddyRequest) error {
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO buddy_requests (from_profileid, to_profileid, reason, created_at)
		VALUES ($1, $2, $3, $4) ON CONFLICT (from_profileid, to_profileid)
		DO UPDATE SET reason = excluded.reason, created_at = excluded.created_at`,
		r.From, r.To, r.Reason, r.CreatedAt)
	if acctForeignKey(err) {
		return ErrNotFound
	}
	return err
}

func (p *Postgres) TakeBuddyRequest(ctx context.Context, from, to int64, since time.Time) (bool, error) {
	var created time.Time
	err := p.pool.QueryRow(ctx, `DELETE FROM buddy_requests WHERE from_profileid = $1 AND to_profileid = $2
		RETURNING created_at`, from, to).Scan(&created)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !created.Before(since), nil
}

func (p *Postgres) BuddyRequests(ctx context.Context, to int64, since time.Time) ([]BuddyRequest, error) {
	rows, err := p.pool.Query(ctx, `SELECT from_profileid, to_profileid, reason, created_at FROM buddy_requests
		WHERE to_profileid = $1 AND created_at >= $2 ORDER BY created_at, from_profileid`, to, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (BuddyRequest, error) {
		var r BuddyRequest
		err := row.Scan(&r.From, &r.To, &r.Reason, &r.CreatedAt)
		return r, err
	})
}

func (p *Postgres) PruneBuddyRequests(ctx context.Context, before time.Time) (int64, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM buddy_requests WHERE created_at < $1`, before)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (p *Postgres) AddOfflineMessage(ctx context.Context, m OfflineMessage, limit int) (bool, error) {
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now()
	}
	tag, err := p.pool.Exec(ctx, `INSERT INTO offline_messages (from_profileid, to_profileid, msgtype, message, created_at)
		SELECT $1, $2, $3, $4, $5 WHERE (SELECT count(*) FROM offline_messages WHERE to_profileid = $2) < $6`,
		m.From, m.To, m.Type, m.Message, m.CreatedAt, limit)
	if acctForeignKey(err) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (p *Postgres) TakeOfflineMessages(ctx context.Context, to int64) ([]OfflineMessage, error) {
	rows, err := p.pool.Query(ctx, `DELETE FROM offline_messages WHERE to_profileid = $1
		RETURNING id, from_profileid, to_profileid, msgtype, message, created_at`, to)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (OfflineMessage, error) {
		var m OfflineMessage
		err := row.Scan(&m.ID, &m.From, &m.To, &m.Type, &m.Message, &m.CreatedAt)
		return m, err
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b OfflineMessage) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// acctForeignKey reports a reference to a missing profile.
func acctForeignKey(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

func (p *Postgres) AnyUsers(ctx context.Context) (bool, error) {
	var found bool
	err := p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&found)
	return found, err
}

func (p *Postgres) ImportUser(ctx context.Context, u User) (bool, error) {
	if u.ID <= 0 {
		return false, ErrInvalid
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO users (id, email, password_md5, partnercode, publicmask, videocard1ram,
		videocard2ram, cpuspeed, cpubrandid, connectionid, connectionspeed, hasnetwork, email_verified, deleted,
		created_at, password_enc) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14,
		coalesce($15, now()), $16) ON CONFLICT (id) DO NOTHING`,
		u.ID, foldName(u.Email), u.PasswordMD5, u.PartnerCode, u.PublicMask, u.VideoCard1RAM, u.VideoCard2RAM,
		u.CPUSpeed, u.CPUBrandID, u.ConnectionID, u.ConnectionSpeed, u.HasNetwork, u.EmailVerified, u.Deleted,
		nullTime(u.CreatedAt), u.PasswordEnc)
	if _, ok := uniqueViolation(err); ok {
		return false, ErrConflict
	}
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if err := acctBumpIdentity(ctx, tx, "users"); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (p *Postgres) ImportProfile(ctx context.Context, pr Profile) (bool, error) {
	if pr.ID <= 0 {
		return false, ErrInvalid
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var partner int
	err = tx.QueryRow(ctx, `SELECT partnercode FROM users WHERE id = $1`, pr.UserID).Scan(&partner)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	args := append([]any{pr.ID, pr.UserID, partner, pr.Admin, pr.Deleted, nullTime(pr.CreatedAt)},
		acctProfileArgs(pr)...)
	vals := "$1, $2, $3, $4, $5, coalesce($6, now())"
	for i := 7; i <= len(args); i++ {
		vals += ", $" + strconv.Itoa(i)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO profiles (id, userid, partnercode, admin, deleted, created_at, `+
		acctProfileMutable+`) VALUES (`+vals+`) ON CONFLICT (id) DO NOTHING`, args...)
	if _, ok := uniqueViolation(err); ok {
		return false, ErrConflict
	}
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if err := acctBumpIdentity(ctx, tx, "profiles"); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (p *Postgres) SetUserPasswordEnc(ctx context.Context, id int64, enc []byte) error {
	tag, err := p.pool.Exec(ctx, `UPDATE users SET password_enc = $2 WHERE id = $1 AND NOT deleted`, id, enc)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

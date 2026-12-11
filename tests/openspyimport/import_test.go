package openspyimport_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/openspyimport"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// stores is a Memory store and, with REOPENEDSPY_TEST_DATABASE_URL, a PostgreSQL
// store on a fresh schema.
func stores(t *testing.T) map[string]storage.Store {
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

// The GameTracker dump lists tables alphabetically, as mysqldump does, so
// buddies and persist rows come before the profiles they reference.
const gameTracker = `-- MySQL dump 10.13
/*!40101 SET NAMES utf8mb4 */;
CREATE TABLE ` + "`blocks`" + ` (` + "`id` int(11) NOT NULL AUTO_INCREMENT, `to_profileid` int(11), `from_profileid` int(11), PRIMARY KEY (`id`)" + `);
INSERT INTO ` + "`blocks`" + ` VALUES (1,10,11);
CREATE TABLE ` + "`buddies`" + ` (` + "`id` int(11), `to_profileid` int(11), `from_profileid` int(11)" + `);
INSERT INTO ` + "`buddies`" + ` VALUES (1,11,10),(2,11,10),(3,14,10),(4,NULL,10);
CREATE TABLE ` + "`persist_data`" + ` (` + "`id` int(11), `modified` timestamp NULL, `base64Data` blob, `persist_type` int(11), `data_index` int(11), `profileid` int(11), `gameid` int(11) NOT NULL" + `);
INSERT INTO ` + "`persist_data`" + ` VALUES (1,'2020-01-02 03:04:05',0x00FF10,1,0,10,77),(2,NULL,_binary 'a\0b',3,1,11,77),
(3,'2020-01-02 03:04:05',NULL,1,2,10,77),(4,'2020-01-02 03:04:05',0x01,1,0,14,77),(5,'2020-01-03 00:00:00',0x02,1,0,10,77);
CREATE TABLE ` + "`persist_keyed_data`" + ` (` + "`id` int(11), `key_name` text, `key_value` blob, `profileid` int(11), `gameid` int(11), `persist_type` int(11), `data_index` int(11), `modified` datetime" + `);
INSERT INTO ` + "`persist_keyed_data`" + ` VALUES (1,'score',_binary '42',10,77,1,0,'2021-05-06 07:08:09'),(2,'score','43',10,77,1,0,NULL),(3,'empty',NULL,10,77,1,0,NULL);
CREATE TABLE ` + "`profiles`" + ` (
  ` + "`id` int(11) NOT NULL AUTO_INCREMENT, `nick` varchar(31), `uniquenick` varchar(21), `firstname` varchar(31), `lastname` varchar(31)," + `
  ` + "`homepage` text, `birthday` date, `lon` decimal(10,0), `lat` decimal(10,0), `userid` int(11) NOT NULL, `namespaceid` int(11) NOT NULL DEFAULT '0'," + `
  ` + "`deleted` tinyint(1) NOT NULL DEFAULT '0', `admin` tinyint(1) NOT NULL DEFAULT '0', PRIMARY KEY (`id`), KEY `fk_user` (`userid`)" + `
);
INSERT INTO ` + "`profiles`" + ` VALUES (10,'Aria','aria','A','B',NULL,'1990-02-03',12,-7,1,1,0,1),
(11,'Bo \"the\" O\'Neil\\x','bo',NULL,NULL,'http://bo.invalid/','0000-00-00',NULL,NULL,2,1,0,0),
(12,'Aria10','aria',NULL,NULL,NULL,NULL,NULL,NULL,4,1,0,0),(13,'Copy','Aria',NULL,NULL,NULL,NULL,NULL,NULL,2,1,0,0),
(14,'NoUser','nouser',NULL,NULL,NULL,NULL,NULL,NULL,3,1,0,0),(15,'Gone','gone',NULL,NULL,NULL,NULL,NULL,NULL,5,1,0,0),
(16,'Ns0','x',NULL,NULL,NULL,NULL,NULL,NULL,1,0,0,0),(2957553,'Big',NULL,NULL,NULL,NULL,NULL,NULL,NULL,6,0,0,0);
CREATE TABLE ` + "`sessions`" + ` (` + "`id` int" + `);
INSERT INTO ` + "`sessions`" + ` VALUES (1);
CREATE TABLE ` + "`users`" + ` (
  ` + "`id` int(11) NOT NULL AUTO_INCREMENT, `email` varchar(51), `password` varchar(51), `videocard1ram` int(11)," + `
  ` + "`partnercode` int(11) NOT NULL DEFAULT '0', `publicmask` int unsigned NOT NULL DEFAULT '0', `email_verified` tinyint(1) NOT NULL DEFAULT '0'," + `
  ` + "`deleted` tinyint(1) NOT NULL DEFAULT '0', `lastip` text, PRIMARY KEY (`id`)" + `
);
INSERT INTO ` + "`users`" + ` VALUES (1,'Aria@Mail','pass1',64,0,255,1,0,'198.51.100.7'),(2,'bo@mail','p\'w\\d',NULL,0,0,0,0,NULL),
(3,'ARIA@mail','other',NULL,0,0,0,0,NULL),(4,'aria@mail','ten',NULL,10,0,0,0,NULL),(5,'gone@mail','gone',NULL,0,0,0,1,NULL),
(6,'nopw@mail',NULL,NULL,0,0,0,0,NULL),(7,'big@mail','x',NULL,0,4294967295,0,0,NULL);
`

func keyMaster() string {
	return `CREATE TABLE cdkeys (id int auto_increment PRIMARY KEY, cdkey text NOT NULL, cdkeyMD5Hash text NOT NULL,
	inserted_by_user tinyint(1) not null, gameid int not null);
INSERT INTO cdkeys VALUES (1,'KEY-ONE','` + strings.ToUpper(storage.CDKeyHash("KEY-ONE")) + `',0,99),(2,'KEY-TWO','',1,99),
(3,'KEY-ONE','` + storage.CDKeyHash("KEY-ONE") + `',0,99),(4,'KEY-ONE','` + storage.CDKeyHash("KEY-ONE") + `',0,98);
CREATE TABLE profile_cdkeys (id int auto_increment PRIMARY KEY, cdkey_id int not null, profileid int not null);
INSERT INTO profile_cdkeys VALUES (5,1,10),(3,1,11),(7,42,10);
CREATE TABLE cdkey_rules (id int auto_increment PRIMARY KEY, gameid int not null, fail_if_not_found tinyint(1) not null);
INSERT INTO cdkey_rules VALUES (1,99,1),(2,99,0);
`
}

const peerchat = "use Peerchat;\n" +
	"CREATE TABLE usermodes (id int auto_increment PRIMARY KEY, channelmask text NOT NULL, hostmask text NULL, comment text NULL,\n" +
	" machineid text NULL, profileid int NULL, modeflags int NOT NULL DEFAULT 0, gameid int NULL, expiresAt DATETIME NULL,\n" +
	" ircNick text NULL, setByHost text NULL, setByPid int NULL, setAt DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);\n" +
	"INSERT INTO `usermodes` VALUES (5,'#gsp!*','*@203.0.113.*','note',NULL,NULL,2,NULL,NULL,'opnick','192.0.2.1',10,'2020-01-01 00:00:00'),\n" +
	"(6,'#gsp!*',NULL,NULL,NULL,NULL,2,7,'2001-01-01 00:00:00',NULL,NULL,NULL,'2000-01-01 00:00:00'),\n" +
	"(8,'#x',NULL,NULL,'mid',42,4,-3,'2099-01-01 00:00:00',NULL,NULL,NULL,'2020-01-01 00:00:00');\n" +
	"CREATE TABLE Peerchat.chanprops (id int auto_increment PRIMARY KEY, channelmask text NOT NULL, password text NULL,\n" +
	" entrymsg text NULL, comment text NULL, topic text NULL, expiresAt DATETIME NULL, groupname text NULL, `limit` int NULL,\n" +
	" modeflags int NOT NULL DEFAULT 0, onlyOwner BIT NOT NULL DEFAULT 0, setByNick text NULL, setByPid INT NULL,\n" +
	" setByHost text NULL, setAt DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);\n" +
	"INSERT INTO `Peerchat`.`chanprops` VALUES (3,'#Chat','pw','hi',NULL,'topic',NULL,'grp',50,1,b'1','op',10,NULL,'2020-01-01 00:00:00'),\n" +
	"(4,'#chat',NULL,NULL,NULL,NULL,NULL,NULL,NULL,0,b'0',NULL,NULL,NULL,'2020-01-01 00:00:00');\n" +
	"CREATE TABLE globalopers (id int auto_increment PRIMARY KEY, profileid int NOT NULL, operflags int NOT NULL, setAt DATETIME);\n" +
	"INSERT INTO globalopers VALUES (1,10,255,'2020-01-01 00:00:00'),(2,10,1,NULL),(3,0,1,NULL);\n"

func writeDumps(t *testing.T) openspyimport.Options {
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		return path
	}
	return openspyimport.Options{
		GameTracker: write("GameTracker.sql", gameTracker),
		KeyMaster:   write("KeyMaster.sql", keyMaster()),
		Peerchat:    write("Peerchat.sql", peerchat),
		Now:         time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
}

func TestImport(t *testing.T) {
	for name, s := range stores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			opts := writeDumps(t)
			var report bytes.Buffer
			opts.Report = &report
			res, err := openspyimport.Import(ctx, s, opts)
			require.NoError(t, err)
			checkCounts(t, res, false)
			checkStored(t, s)

			out := report.String()
			for _, secret := range []string{"@mail", "Aria@", "pass1", "KEY-ONE", "KEY-TWO",
				storage.CDKeyHash("KEY-ONE"), "pw"} {
				assert.NotContains(t, out, secret)
			}
			assert.Contains(t, out, "gametracker.users")
			assert.Contains(t, out, "columns not read: lastip")
			assert.Contains(t, out, "gametracker: tables not imported (no place in ReOpenedSpy): sessions")

			// New rows get IDs above the imported ones.
			u, err := s.CreateUser(ctx, storage.User{Email: "new@mail", PasswordMD5: "x"})
			require.NoError(t, err)
			assert.Equal(t, int64(7), u.ID, "user 7 was skipped, so 6 is the highest")
			p, err := s.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: "new"})
			require.NoError(t, err)
			assert.Equal(t, int64(2957554), p.ID)

			// A second run refuses; with -allow-nonempty it finds every row present.
			_, err = openspyimport.Import(ctx, s, opts)
			require.ErrorIs(t, err, openspyimport.ErrNotEmpty)
			opts.AllowNonEmpty, opts.Report = true, nil
			again, err := openspyimport.Import(ctx, s, opts)
			require.NoError(t, err)
			users := again.Table("users")
			assert.Equal(t, 0, users.Imported)
			assert.Equal(t, 5, users.Present)
			assert.Equal(t, 6, again.Table("profiles").Present)
			assert.Equal(t, 2, again.Table("persist_keyed_data").Present)
			assert.Equal(t, 3, again.Table("cdkeys").Present)
			assert.Equal(t, 2, again.Table("profile_cdkeys").Present)
			assert.Equal(t, 2, again.Table("usermodes").Present)
			assert.Equal(t, 1, again.Table("chanprops").Present)
			checkStored(t, s)
		})
	}
}

func checkCounts(t *testing.T, res *openspyimport.Result, dry bool) {
	t.Helper()
	users := res.Table("users")
	assert.Equal(t, 7, users.Rows)
	assert.Equal(t, 5, users.Imported)
	assert.Equal(t, map[string]int{"email already used in the partner code": 1, "number out of range": 1}, users.Skipped)
	assert.Equal(t, map[string]int{"deleted (kept deleted)": 1, "no password (account locked)": 1}, users.Notes)
	assert.Equal(t, []string{"lastip"}, users.IgnoredColumns)

	profiles := res.Table("profiles")
	assert.Equal(t, 8, profiles.Rows)
	assert.Equal(t, 6, profiles.Imported)
	assert.Equal(t, map[string]int{"uniquenick already used in the namespace": 1, "user not imported": 1}, profiles.Skipped)
	assert.Equal(t, map[string]int{"deleted with its user": 1, "uniquenick dropped (namespace 0 has none)": 1}, profiles.Notes)

	assert.Equal(t, 1, res.Table("buddies").Imported)
	assert.Equal(t, map[string]int{"duplicate pair": 1, "profile not imported": 2}, res.Table("buddies").Skipped)
	assert.Equal(t, 1, res.Table("blocks").Imported)

	pd := res.Table("persist_data")
	assert.Equal(t, 2, pd.Imported)
	assert.Equal(t, map[string]int{"duplicate slot": 1, "empty data (ReOpenedSpy stores no empty slot)": 1,
		"profile not imported": 1}, pd.Skipped)
	assert.Equal(t, map[string]int{"no modification time (set to 1970-01-01)": 1}, pd.Notes)
	pkd := res.Table("persist_keyed_data")
	assert.Equal(t, 2, pkd.Imported)
	assert.Equal(t, map[string]int{"duplicate key": 1}, pkd.Skipped)

	cdkeys := res.Table("cdkeys")
	assert.Equal(t, 3, cdkeys.Imported)
	assert.Equal(t, map[string]int{"key already listed for the game": 1}, cdkeys.Skipped)
	assert.Equal(t, map[string]int{"hash computed from the key": 1}, cdkeys.Notes)
	assert.Equal(t, 2, res.Table("profile_cdkeys").Imported)
	assert.Equal(t, map[string]int{"cd key not imported": 1}, res.Table("profile_cdkeys").Skipped)
	assert.Equal(t, 1, res.Table("cdkey_rules").Imported)

	assert.Equal(t, 2, res.Table("usermodes").Imported)
	assert.Equal(t, map[string]int{"expired": 1}, res.Table("usermodes").Skipped)
	assert.Equal(t, 1, res.Table("chanprops").Imported)
	assert.Equal(t, map[string]int{"channel mask already has chanprops": 1}, res.Table("chanprops").Skipped)
	assert.Equal(t, 1, res.Table("globalopers").Imported)
	assert.Equal(t, map[string]int{"duplicate profile (the first is kept, as upstream read it)": 1,
		"invalid profile id": 1}, res.Table("globalopers").Skipped)

	assert.Equal(t, map[string][]string{"gametracker": {"sessions"}}, res.IgnoredTables)
	assert.Equal(t, dry, res.DryRun)
}

func checkStored(t *testing.T, s storage.Store) {
	t.Helper()
	ctx := context.Background()
	aria, err := s.UserByID(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, "aria@mail", aria.Email)
	assert.Equal(t, storage.CDKeyHash("pass1"), aria.PasswordMD5, "MD5 of the plaintext password")
	assert.Equal(t, 64, aria.VideoCard1RAM)
	assert.Equal(t, 255, aria.PublicMask)
	assert.True(t, aria.EmailVerified)
	bo, err := s.UserByID(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, storage.CDKeyHash(`p'w\d`), bo.PasswordMD5)
	ten, err := s.UserByEmail(ctx, "aria@mail", 10)
	require.NoError(t, err)
	assert.Equal(t, int64(4), ten.ID)
	_, err = s.UserByID(ctx, 3)
	require.ErrorIs(t, err, storage.ErrNotFound, "duplicate email skipped")
	_, err = s.UserByID(ctx, 5)
	require.ErrorIs(t, err, storage.ErrNotFound, "deleted")
	nopw, err := s.UserByID(ctx, 6)
	require.NoError(t, err)
	assert.Len(t, nopw.PasswordMD5, 32)
	assert.NotEqual(t, storage.CDKeyHash(""), nopw.PasswordMD5, "no password logs in")

	p, err := s.ProfileByID(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), p.UserID)
	assert.Equal(t, "aria", p.Uniquenick)
	assert.Equal(t, storage.Date{Year: 1990, Month: 2, Day: 3}, p.Birthday)
	assert.Equal(t, 12.0, p.Lon)
	assert.Equal(t, -7.0, p.Lat)
	assert.True(t, p.Admin)
	p, err = s.ProfileByID(ctx, 11)
	require.NoError(t, err)
	assert.Equal(t, `Bo "the" O'Neil\x`, p.Nick)
	assert.Equal(t, "http://bo.invalid/", p.Homepage)
	assert.Equal(t, storage.Date{}, p.Birthday)
	p, err = s.ProfileByID(ctx, 12)
	require.NoError(t, err)
	assert.Equal(t, 10, p.PartnerCode, "same uniquenick in another partner code")
	_, err = s.ProfileByID(ctx, 13)
	require.ErrorIs(t, err, storage.ErrNotFound)
	_, err = s.ProfileByID(ctx, 15)
	require.ErrorIs(t, err, storage.ErrNotFound)
	p, err = s.ProfileByID(ctx, 16)
	require.NoError(t, err)
	assert.Empty(t, p.Uniquenick)
	p, err = s.ProfileByID(ctx, 2957553)
	require.NoError(t, err)
	assert.Equal(t, int64(6), p.UserID)

	buddies, err := s.Buddies(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{11}, buddies)
	blocks, err := s.Blocks(ctx, 11)
	require.NoError(t, err)
	assert.Equal(t, []int64{10}, blocks)

	d, err := s.PersistData(ctx, storage.PersistKey{ProfileID: 10, GameID: 77, Type: 1, Index: 0}, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, []byte{0, 0xff, 0x10}, d.Data)
	assert.True(t, d.Modified.Equal(time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)))
	d, err = s.PersistData(ctx, storage.PersistKey{ProfileID: 11, GameID: 77, Type: 3, Index: 1}, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, []byte("a\x00b"), d.Data)
	assert.True(t, d.Modified.Equal(time.Unix(0, 0)))
	vals, err := s.PersistValues(ctx, storage.PersistKey{ProfileID: 10, GameID: 77, Type: 1, Index: 0}, nil, time.Time{})
	require.NoError(t, err)
	require.Len(t, vals, 2)
	assert.Equal(t, "empty", vals[0].Key)
	assert.Empty(t, vals[0].Value)
	assert.Equal(t, []byte("42"), vals[1].Value)
	assert.True(t, vals[1].Modified.Equal(time.Date(2021, 5, 6, 7, 8, 9, 0, time.UTC)))

	k, err := s.FindCDKey(ctx, 99, "KEY-ONE")
	require.NoError(t, err)
	assert.Equal(t, int64(1), k.ID)
	assert.Equal(t, storage.CDKeyHash("KEY-ONE"), k.Hash, "stored lowercase")
	owners, err := s.CDKeyProfiles(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, []int{11, 10}, owners, "registration IDs keep the owner first")
	k, err = s.CDKeyByHash(ctx, 99, storage.CDKeyHash("KEY-TWO"))
	require.NoError(t, err)
	assert.True(t, k.InsertedByUser)
	k, err = s.FindCDKey(ctx, 98, "KEY-ONE")
	require.NoError(t, err)
	assert.Equal(t, int64(4), k.ID)
	fail, err := s.CDKeyRule(ctx, 99)
	require.NoError(t, err)
	assert.True(t, fail)

	modes, err := s.PeerchatUsermodes(ctx, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Len(t, modes, 2)
	assert.Equal(t, int64(5), modes[0].ID)
	assert.Nil(t, modes[0].GameID)
	assert.Equal(t, "opnick", modes[0].SetByNick)
	assert.Equal(t, "*@203.0.113.*", modes[0].HostMask)
	assert.True(t, modes[0].SetAt.Equal(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)))
	require.NotNil(t, modes[1].GameID)
	assert.Equal(t, -3, *modes[1].GameID)
	assert.Equal(t, 42, modes[1].ProfileID)
	props, err := s.PeerchatChanprops(ctx)
	require.NoError(t, err)
	require.Len(t, props, 1)
	assert.Equal(t, int64(3), props[0].ID)
	assert.Equal(t, "#chat", props[0].ChannelMask)
	assert.True(t, props[0].OnlyOwner)
	assert.Equal(t, 50, props[0].Limit)
	flags, err := s.PeerchatOperFlags(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, 255, flags)
}

func TestDryRunWritesNothing(t *testing.T) {
	ctx := context.Background()
	opts := writeDumps(t)
	opts.DryRun = true
	var report bytes.Buffer
	opts.Report = &report
	mem := storage.NewMemory()
	res, err := openspyimport.Import(ctx, mem, opts)
	require.NoError(t, err)
	checkCounts(t, res, true)
	assert.Contains(t, report.String(), "dry run: nothing is written")
	found, err := mem.AnyUsers(ctx)
	require.NoError(t, err)
	assert.False(t, found)

	res, err = openspyimport.Import(ctx, nil, opts)
	require.NoError(t, err, "a dry run needs no store")
	checkCounts(t, res, true)
}

func TestRefusesNonEmptyStore(t *testing.T) {
	ctx := context.Background()
	mem := storage.NewMemory()
	_, err := mem.CreateUser(ctx, storage.User{Email: "zed@mail", PasswordMD5: "x"})
	require.NoError(t, err)
	_, err = openspyimport.Import(ctx, mem, writeDumps(t))
	require.ErrorIs(t, err, openspyimport.ErrNotEmpty)
	_, err = mem.ProfileByID(ctx, 10)
	require.ErrorIs(t, err, storage.ErrNotFound, "nothing written")

	// Allowed, the stored user 1 makes the dump's user 1 present; its
	// profiles still import, and the email clash of user 3 is reported.
	opts := writeDumps(t)
	opts.AllowNonEmpty = true
	res, err := openspyimport.Import(ctx, mem, opts)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Table("users").Present)
	zed, err := mem.UserByID(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, "zed@mail", zed.Email, "existing rows are left alone")
}

func TestDumpProblems(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.sql")
	require.NoError(t, os.WriteFile(path, []byte("CREATE TABLE users (id int, email text);\n"+
		"INSERT INTO users VALUES (1,'a@mail');\n"), 0o600))
	_, err := openspyimport.Import(ctx, storage.NewMemory(), openspyimport.Options{GameTracker: path})
	require.ErrorContains(t, err, "table users has no column password")

	require.NoError(t, os.WriteFile(path, []byte("INSERT INTO users VALUES (1,'unterminated);\n"), 0o600))
	mem := storage.NewMemory()
	good := writeDumps(t)
	_, err = openspyimport.Import(ctx, mem, openspyimport.Options{GameTracker: good.GameTracker, Peerchat: path})
	require.ErrorContains(t, err, "peerchat dump: line 1")
	found, err := mem.AnyUsers(ctx)
	require.NoError(t, err)
	assert.False(t, found, "every dump parses before anything is written")

	_, err = openspyimport.Import(ctx, mem, openspyimport.Options{})
	require.Error(t, err)

	res, err := openspyimport.Import(ctx, mem, openspyimport.Options{KeyMaster: good.GameTracker})
	require.NoError(t, err)
	assert.True(t, res.Table("cdkeys").Absent)
}

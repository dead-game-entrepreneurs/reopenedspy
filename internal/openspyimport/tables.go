package openspyimport

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// importer holds what earlier tables imported, so later rows can be checked
// against ReOpenedSpy's uniqueness rules and references without the store.
type importer struct {
	ctx   context.Context
	store Store // nil in a dry run
	now   time.Time
	seal  func(string) []byte

	users        map[int64]int // user ID -> partner code
	deletedUsers map[int64]bool
	emails       map[emailKey]bool // live users
	profiles     map[int64]bool
	uniquenicks  map[nickKey]bool // live profiles
	buddies      map[[2]int64]bool
	blocks       map[[2]int64]bool
	persist      map[storage.PersistKey]bool
	persistKeys  map[persistValueKey]bool
	cdkeys       map[int64]bool
	cdkeyHashes  map[cdkeyKey]bool
	links        map[int64]bool
	rules        map[int]bool
	usermodes    map[int64]bool
	chanprops    map[int64]bool
	masks        map[string]bool
	opers        map[int]bool
}

type emailKey struct {
	email   string
	partner int
}

type nickKey struct {
	namespace, partner int
	uniquenick         string
}

type persistValueKey struct {
	k   storage.PersistKey
	key string
}

type cdkeyKey struct {
	game int
	hash string
}

func newImporter(ctx context.Context, store Store, opts Options) *importer {
	return &importer{
		ctx: ctx, store: store, now: opts.Now, seal: opts.Seal,
		users: map[int64]int{}, deletedUsers: map[int64]bool{}, emails: map[emailKey]bool{},
		profiles: map[int64]bool{}, uniquenicks: map[nickKey]bool{}, buddies: map[[2]int64]bool{},
		blocks: map[[2]int64]bool{}, persist: map[storage.PersistKey]bool{},
		persistKeys: map[persistValueKey]bool{}, cdkeys: map[int64]bool{}, cdkeyHashes: map[cdkeyKey]bool{},
		links: map[int64]bool{}, rules: map[int]bool{}, usermodes: map[int64]bool{}, chanprops: map[int64]bool{},
		masks: map[string]bool{}, opers: map[int]bool{},
	}
}

// Column names follow sql/*.sql and Database/*DBContext.cs upstream; the
// extra ones are GP fields a live database may have added.
var gameTrackerTables = []spec{
	{table: "users", row: (*importer).user, required: []string{"id", "email", "password"},
		known: []string{"id", "email", "password", "videocard1ram", "videocard2ram", "cpuspeed", "cpubrandid",
			"connectionid", "connectionspeed", "hasnetwork", "partnercode", "publicmask", "email_verified",
			"deleted", "created_at"}},
	{table: "profiles", row: (*importer).profile, required: []string{"id", "userid"},
		known: []string{"id", "userid", "nick", "uniquenick", "namespaceid", "firstname", "lastname", "homepage",
			"icquin", "zipcode", "sex", "pic", "ooc", "ind", "inc", "i1", "o1", "mar", "chc", "conn", "birthday",
			"lon", "lat", "aimname", "countrycode", "videocard1string", "videocard2string", "osstring", "admin",
			"deleted", "created_at"}},
	{table: "buddies", row: (*importer).buddy, required: []string{"from_profileid", "to_profileid"},
		known: []string{"id", "from_profileid", "to_profileid"}},
	{table: "blocks", row: (*importer).block, required: []string{"from_profileid", "to_profileid"},
		known: []string{"id", "from_profileid", "to_profileid"}},
	{table: "persist_data", row: (*importer).persistData,
		required: []string{"profileid", "gameid", "persist_type", "data_index", "base64data"},
		known:    []string{"id", "profileid", "gameid", "persist_type", "data_index", "base64data", "modified"}},
	{table: "persist_keyed_data", row: (*importer).persistValue,
		required: []string{"profileid", "gameid", "persist_type", "data_index", "key_name", "key_value"},
		known: []string{"id", "profileid", "gameid", "persist_type", "data_index", "key_name", "key_value",
			"modified"}},
}

var keyMasterTables = []spec{
	{table: "cdkeys", row: (*importer).cdkey, required: []string{"id", "cdkey", "gameid"},
		known: []string{"id", "cdkey", "cdkeymd5hash", "inserted_by_user", "gameid"}},
	{table: "profile_cdkeys", row: (*importer).profileCDKey, required: []string{"id", "cdkey_id", "profileid"},
		known: []string{"id", "cdkey_id", "profileid"}},
	{table: "cdkey_rules", row: (*importer).cdkeyRule, required: []string{"gameid", "fail_if_not_found"},
		known: []string{"id", "gameid", "fail_if_not_found"}},
}

var peerchatTables = []spec{
	{table: "usermodes", row: (*importer).usermode, required: []string{"id", "channelmask"},
		known: []string{"id", "channelmask", "hostmask", "comment", "machineid", "profileid", "modeflags", "gameid",
			"expiresat", "ircnick", "setbynick", "setbyhost", "setbypid", "setat"}},
	{table: "chanprops", row: (*importer).chanprop, required: []string{"id", "channelmask"},
		known: []string{"id", "channelmask", "password", "entrymsg", "comment", "topic", "expiresat", "groupname",
			"limit", "modeflags", "onlyowner", "setbynick", "setbypid", "setbyhost", "setat"}},
	{table: "globalopers", row: (*importer).oper, required: []string{"profileid", "operflags"},
		known: []string{"id", "profileid", "operflags", "setat"}},
}

func (im *importer) hasUser(id int64) bool {
	_, ok := im.users[id]
	return ok
}

func md5Hex(b []byte) string {
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

// lockedPassword is a random hash no password produces, for upstream users
// without a password.
func lockedPassword() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (im *importer) user(r *rowReader, t *TableResult) error {
	u := storage.User{
		ID:          r.i64("id"),
		Email:       strings.ToLower(r.str("email")),
		PartnerCode: r.i32("partnercode"), PublicMask: r.i32("publicmask"),
		VideoCard1RAM: r.i32("videocard1ram"), VideoCard2RAM: r.i32("videocard2ram"),
		CPUSpeed: r.i32("cpuspeed"), CPUBrandID: r.i32("cpubrandid"), ConnectionID: r.i32("connectionid"),
		ConnectionSpeed: r.i32("connectionspeed"), HasNetwork: r.boolean("hasnetwork"),
		EmailVerified: r.boolean("email_verified"), Deleted: r.boolean("deleted"),
		CreatedAt: r.timestamp("created_at"),
	}
	switch key := (emailKey{u.Email, u.PartnerCode}); {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case u.ID <= 0:
		t.skip("invalid id")
		return nil
	case im.hasUser(u.ID):
		t.skip("duplicate id")
		return nil
	case !u.Deleted && im.emails[key]:
		t.skip("email already used in the partner code")
		return nil
	}
	var notes []string
	if pw := r.bytes("password"); len(pw) > 0 {
		u.PasswordMD5 = md5Hex(pw)
		if im.seal != nil {
			u.PasswordEnc = im.seal(string(pw))
		}
	} else {
		u.PasswordMD5 = lockedPassword()
		notes = append(notes, "no password (account locked)")
	}
	if u.Deleted {
		notes = append(notes, "deleted (kept deleted)")
	}
	ok, err := im.write(t, func() (bool, error) { return im.store.ImportUser(im.ctx, u) })
	if !ok || err != nil {
		return err
	}
	for _, n := range notes {
		t.note(n)
	}
	im.users[u.ID] = u.PartnerCode
	if u.Deleted {
		im.deletedUsers[u.ID] = true
	} else {
		im.emails[emailKey{u.Email, u.PartnerCode}] = true
	}
	return nil
}

func (im *importer) profile(r *rowReader, t *TableResult) error {
	p := storage.Profile{
		ID: r.i64("id"), UserID: r.i64("userid"), Nick: r.str("nick"), Uniquenick: r.str("uniquenick"),
		NamespaceID: r.i32("namespaceid"), Firstname: r.str("firstname"), Lastname: r.str("lastname"),
		Homepage: r.str("homepage"), ICQUIN: r.i32("icquin"), Zipcode: r.i32("zipcode"), Sex: r.i32("sex"),
		Pic: r.i32("pic"), Ooc: r.i32("ooc"), Ind: r.i32("ind"), Inc: r.i32("inc"), I1: r.i32("i1"),
		O1: r.i32("o1"), Mar: r.i32("mar"), Chc: r.i32("chc"), Conn: r.i32("conn"), Birthday: r.date("birthday"),
		Lon: r.float("lon"), Lat: r.float("lat"), AIMName: r.str("aimname"), CountryCode: r.str("countrycode"),
		VideoCard1String: r.str("videocard1string"), VideoCard2String: r.str("videocard2string"),
		OSString: r.str("osstring"), Admin: r.boolean("admin"), Deleted: r.boolean("deleted"),
		CreatedAt: r.timestamp("created_at"),
	}
	partner, userKnown := im.users[p.UserID]
	switch {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case p.ID <= 0:
		t.skip("invalid id")
		return nil
	case im.profiles[p.ID]:
		t.skip("duplicate id")
		return nil
	case !userKnown:
		t.skip("user not imported")
		return nil
	}
	var notes []string
	if im.deletedUsers[p.UserID] && !p.Deleted {
		p.Deleted = true
		notes = append(notes, "deleted with its user")
	} else if p.Deleted {
		notes = append(notes, "deleted (kept deleted)")
	}
	if p.NamespaceID == 0 && p.Uniquenick != "" {
		p.Uniquenick = ""
		notes = append(notes, "uniquenick dropped (namespace 0 has none)")
	}
	key := nickKey{p.NamespaceID, partner, strings.ToLower(p.Uniquenick)}
	live := !p.Deleted && p.Uniquenick != ""
	if live && im.uniquenicks[key] {
		t.skip("uniquenick already used in the namespace")
		return nil
	}
	ok, err := im.write(t, func() (bool, error) { return im.store.ImportProfile(im.ctx, p) })
	if !ok || err != nil {
		return err
	}
	for _, n := range notes {
		t.note(n)
	}
	im.profiles[p.ID] = true
	if live {
		im.uniquenicks[key] = true
	}
	return nil
}

func (im *importer) pair(r *rowReader, t *TableResult, seen map[[2]int64]bool,
	add func(ctx context.Context, from, to int64) error) error {
	from, to := r.i64("from_profileid"), r.i64("to_profileid")
	key := [2]int64{from, to}
	switch {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case !im.profiles[from] || !im.profiles[to]:
		t.skip("profile not imported")
		return nil
	case seen[key]:
		t.skip("duplicate pair")
		return nil
	}
	ok, err := im.write(t, func() (bool, error) { return true, add(im.ctx, from, to) })
	if ok {
		seen[key] = true
	}
	return err
}

func (im *importer) buddy(r *rowReader, t *TableResult) error {
	return im.pair(r, t, im.buddies, func(ctx context.Context, from, to int64) error {
		return im.store.AddBuddy(ctx, from, to)
	})
}

func (im *importer) block(r *rowReader, t *TableResult) error {
	return im.pair(r, t, im.blocks, func(ctx context.Context, from, to int64) error {
		return im.store.AddBlock(ctx, from, to)
	})
}

func persistKey(r *rowReader) (storage.PersistKey, int64) {
	pid := r.i64("profileid")
	return storage.PersistKey{ProfileID: int(pid), GameID: r.i32("gameid"), Type: r.i32("persist_type"),
		Index: r.i32("data_index")}, pid
}

// persistModified is the row's time; NULL becomes the Unix epoch, which
// only "modified since" queries leave out, as upstream's NULL was.
func persistModified(r *rowReader) (time.Time, string) {
	m := r.timestamp("modified")
	if m.IsZero() {
		return time.Unix(0, 0).UTC(), "no modification time (set to 1970-01-01)"
	}
	return m.Truncate(time.Second), ""
}

func (im *importer) persistData(r *rowReader, t *TableResult) error {
	k, pid := persistKey(r)
	data := r.bytes("base64data")
	modified, note := persistModified(r)
	switch {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case !im.profiles[pid]:
		t.skip("profile not imported")
		return nil
	case len(data) == 0:
		t.skip("empty data (ReOpenedSpy stores no empty slot)")
		return nil
	case im.persist[k]:
		t.skip("duplicate slot")
		return nil
	}
	d := storage.PersistData{Data: data, Modified: modified}
	ok, err := im.write(t, func() (bool, error) { return im.store.ImportPersistData(im.ctx, k, d) })
	if ok {
		im.persist[k] = true
		if note != "" {
			t.note(note)
		}
	}
	return err
}

func (im *importer) persistValue(r *rowReader, t *TableResult) error {
	k, pid := persistKey(r)
	name := r.str("key_name")
	value := r.bytes("key_value")
	modified, note := persistModified(r)
	key := persistValueKey{k, name}
	switch {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case !im.profiles[pid]:
		t.skip("profile not imported")
		return nil
	case r.isNull("key_name"):
		t.skip("no key name")
		return nil
	case im.persistKeys[key]:
		t.skip("duplicate key")
		return nil
	}
	v := storage.PersistValue{Key: name, Value: value, Modified: modified}
	ok, err := im.write(t, func() (bool, error) { return im.store.ImportPersistValue(im.ctx, k, v) })
	if ok {
		im.persistKeys[key] = true
		if note != "" {
			t.note(note)
		}
	}
	return err
}

func (im *importer) cdkey(r *rowReader, t *TableResult) error {
	k := storage.CDKey{ID: r.i64("id"), GameID: r.i32("gameid"), Key: r.str("cdkey"),
		Hash: strings.ToLower(strings.TrimSpace(r.str("cdkeymd5hash"))), InsertedByUser: r.boolean("inserted_by_user")}
	var notes []string
	if k.Hash == "" {
		k.Hash = storage.CDKeyHash(k.Key)
		notes = append(notes, "hash computed from the key")
	} else if k.Hash != storage.CDKeyHash(k.Key) {
		notes = append(notes, "stored hash is not the key's MD5 (kept)")
	}
	key := cdkeyKey{k.GameID, k.Hash}
	switch {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case k.ID <= 0:
		t.skip("invalid id")
		return nil
	case k.Key == "":
		t.skip("empty key")
		return nil
	case k.GameID < 0:
		t.skip("invalid game id")
		return nil
	case im.cdkeys[k.ID]:
		t.skip("duplicate id")
		return nil
	case im.cdkeyHashes[key]:
		t.skip("key already listed for the game")
		return nil
	}
	ok, err := im.write(t, func() (bool, error) { return im.store.ImportCDKey(im.ctx, k) })
	if !ok || err != nil {
		return err
	}
	for _, n := range notes {
		t.note(n)
	}
	im.cdkeys[k.ID] = true
	im.cdkeyHashes[key] = true
	return nil
}

func (im *importer) profileCDKey(r *rowReader, t *TableResult) error {
	id, keyID, pid := r.i64("id"), r.i64("cdkey_id"), r.i32("profileid")
	switch {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case id <= 0:
		t.skip("invalid id")
		return nil
	case im.links[id]:
		t.skip("duplicate id")
		return nil
	case !im.cdkeys[keyID]:
		t.skip("cd key not imported")
		return nil
	}
	ok, err := im.write(t, func() (bool, error) { return im.store.ImportProfileCDKey(im.ctx, id, keyID, pid) })
	if ok {
		im.links[id] = true
	}
	return err
}

func (im *importer) cdkeyRule(r *rowReader, t *TableResult) error {
	game, fail := r.i32("gameid"), r.boolean("fail_if_not_found")
	switch {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case im.rules[game]:
		t.skip("duplicate game (the first is kept, as upstream read it)")
		return nil
	}
	ok, err := im.write(t, func() (bool, error) { return true, im.store.SetCDKeyRule(im.ctx, game, fail) })
	if ok {
		im.rules[game] = true
	}
	return err
}

func (im *importer) expired(at time.Time) bool { return !at.IsZero() && !at.After(im.now) }

func (im *importer) usermode(r *rowReader, t *TableResult) error {
	nick := r.str("ircnick")
	if nick == "" {
		nick = r.str("setbynick")
	}
	m := storage.PeerchatUsermode{
		ID: r.i64("id"), ChannelMask: r.str("channelmask"), HostMask: r.str("hostmask"),
		MachineID: r.str("machineid"), Comment: r.str("comment"), ProfileID: r.i32("profileid"),
		ModeFlags: r.i32("modeflags"), GameID: r.optInt("gameid"), ExpiresAt: r.timestamp("expiresat"),
		SetByNick: nick, SetByHost: r.str("setbyhost"), SetByPID: r.i32("setbypid"), SetAt: r.timestamp("setat"),
	}
	switch {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case m.ID <= 0:
		t.skip("invalid id")
		return nil
	case m.ChannelMask == "":
		t.skip("empty channel mask")
		return nil
	case im.usermodes[m.ID]:
		t.skip("duplicate id")
		return nil
	case im.expired(m.ExpiresAt):
		t.skip("expired")
		return nil
	}
	ok, err := im.write(t, func() (bool, error) { return im.store.ImportPeerchatUsermode(im.ctx, m) })
	if ok {
		im.usermodes[m.ID] = true
	}
	return err
}

func (im *importer) chanprop(r *rowReader, t *TableResult) error {
	p := storage.PeerchatChanprops{
		ID: r.i64("id"), ChannelMask: r.str("channelmask"), Password: r.str("password"),
		EntryMsg: r.str("entrymsg"), Comment: r.str("comment"), Topic: r.str("topic"),
		GroupName: r.str("groupname"), Limit: r.i32("limit"), ModeFlags: r.i32("modeflags"),
		OnlyOwner: r.boolean("onlyowner"), ExpiresAt: r.timestamp("expiresat"), SetByNick: r.str("setbynick"),
		SetByHost: r.str("setbyhost"), SetByPID: r.i32("setbypid"), SetAt: r.timestamp("setat"),
	}
	mask := strings.ToLower(p.ChannelMask)
	switch {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case p.ID <= 0:
		t.skip("invalid id")
		return nil
	case mask == "":
		t.skip("empty channel mask")
		return nil
	case im.chanprops[p.ID]:
		t.skip("duplicate id")
		return nil
	case im.expired(p.ExpiresAt):
		t.skip("expired")
		return nil
	case im.masks[mask]:
		t.skip("channel mask already has chanprops")
		return nil
	}
	ok, err := im.write(t, func() (bool, error) { return im.store.ImportPeerchatChanprops(im.ctx, p) })
	if ok {
		im.chanprops[p.ID] = true
		im.masks[mask] = true
	}
	return err
}

func (im *importer) oper(r *rowReader, t *TableResult) error {
	pid, flags := r.i32("profileid"), r.i32("operflags")
	switch {
	case r.bad != "":
		t.skip(r.bad)
		return nil
	case pid <= 0:
		t.skip("invalid profile id")
		return nil
	case im.opers[pid]:
		t.skip("duplicate profile (the first is kept, as upstream read it)")
		return nil
	}
	ok, err := im.write(t, func() (bool, error) { return true, im.store.SetPeerchatOper(im.ctx, pid, flags) })
	if ok {
		im.opers[pid] = true
	}
	return err
}

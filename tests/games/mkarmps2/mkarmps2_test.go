package mkarmps2_test

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/mkarmps2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

type fixture struct {
	store     *storage.Memory
	proc      *snapstats.Processor
	site      *mkarmps2.Site
	a, b, c   int64
	now       time.Time
	challenge string // the gstats session challenge new snapshots are sent under
}

// passwords checks proofs as the server does: hex MD5 of the profile's
// password followed by the challenge (GenerateAuth).
type passwords map[int64]string

func (pw passwords) CheckProof(_ context.Context, pid int64, challenge, proof string) (bool, error) {
	p, ok := pw[pid]
	return ok && md5hex(p+challenge) == strings.ToLower(proof), nil
}

func md5hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// pw is a synthetic player's password; profiles without one cannot be proved.
func pw(pid int64) string { return "pw" + id(pid) }

// sign adds aut_0 for the snapshot's sender, as the game does.
func (f *fixture) sign(data map[string]string) {
	if _, ok := data["aut_0"]; ok || f.challenge == "" {
		return
	}
	sender := data["pid_0"]
	if data["sst"] == "2" {
		sender = data["pi"]
	}
	data["aut_0"] = md5hex("pw" + sender + f.challenge)
}

func setup(t *testing.T) *fixture {
	ctx := context.Background()
	f := &fixture{store: storage.NewMemory(), now: time.Date(2026, 12, 12, 1, 2, 3, 0, time.UTC), challenge: "ghijk"}
	for i, p := range []*int64{&f.a, &f.b, &f.c} {
		u, err := f.store.CreateUser(ctx, storage.User{Email: "synth-" + strconv.Itoa(i) + "@mail", PasswordMD5: "aa"})
		require.NoError(t, err)
		pr, err := f.store.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: "SYNTH" + strconv.Itoa(i), NamespaceID: 1})
		require.NoError(t, err)
		*p = pr.ID
	}
	known := passwords{f.a: pw(f.a), f.b: pw(f.b), f.c: pw(f.c)}
	f.proc = snapstats.New(nil, snapstats.Deps{Snapshots: f.store, Pages: f.store, Profiles: f.store, Persist: f.store},
		snapstats.Options{Rulesets: mkarmps2.Rulesets(known), Now: func() time.Time { return f.now }})
	f.site = mkarmps2.NewSite(nil, f.store, func() time.Time { return f.now })
	return f
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

// report is one player's match report as the game sends it (sst 1): player 0
// is the reporter, round wins r<round>w_<player> are from its side.
func (f *fixture) report(t *testing.T, game int, ugi string, me, them int64, myRounds, theirRounds string, extra map[string]string) int64 {
	t.Helper()
	d := map[string]string{
		"sst": "1", "gty": "0", "gvr": "84", "ugi": ugi, "gab": "0", "dsc": "0", "dct": "0", "dto": "1", "vio": "0",
		"pro": id(me), "pid_0": id(me), "player_0": "P" + id(me), "player_1": "P" + id(them),
		"pi_0": id(me), "pi_1": id(them), "pn_0": "P" + id(me), "pn_1": "P" + id(them), "pc_0": "TOWN", "pc_1": "CITY",
		"ps_0": "AA", "ps_1": "BB", "ch_0": "9", "ch_1": "48", "ft_0": "1", "ft_1": "1", "ctime_0": "0", "ctime_1": "0",
	}
	for r := range 3 {
		d["r"+strconv.Itoa(r)+"w_0"] = myRounds[r : r+1]
		d["r"+strconv.Itoa(r)+"w_1"] = theirRounds[r : r+1]
	}
	for k, v := range extra {
		if v == "" {
			delete(d, k)
		} else {
			d[k] = v
		}
	}
	return f.snapshot(t, game, d)
}

func (f *fixture) snapshot(t *testing.T, game int, data map[string]string) int64 {
	t.Helper()
	ctx := context.Background()
	f.sign(data)
	sid, err := f.store.CreateGameSnapshot(ctx, game, 0, "192.0.2.30:6500", f.challenge)
	require.NoError(t, err)
	require.NoError(t, f.store.AppendGameSnapshot(ctx, sid, storage.GameSnapshotUpdate{GameID: game, Data: data, Completed: true}))
	require.NoError(t, f.proc.ProcessSnapshot(ctx, sid))
	s, err := f.store.GameSnapshot(ctx, sid)
	require.NoError(t, err)
	require.True(t, s.Processed)
	return sid
}

// rec is a mode's counters and streaks without its result history.
func rec(m mkarmps2.Mode) mkarmps2.Mode {
	return mkarmps2.Mode{Wins: m.Wins, Losses: m.Losses, Streak: m.Streak, BestStreak: m.BestStreak, Disconnects: m.Disconnects, Fatalities: m.Fatalities}
}

func (f *fixture) page(t *testing.T, game int, pid int64) mkarmps2.Page {
	t.Helper()
	pg, err := f.store.PlayerProgress(context.Background(), game, pid, mkarmps2.PageKey)
	if err != nil {
		require.ErrorIs(t, err, storage.ErrNotFound)
		p, _ := mkarmps2.DecodePage(nil)
		return p
	}
	p, err := mkarmps2.DecodePage(pg.Data)
	require.NoError(t, err)
	return p
}

func TestMatchReportsCountOnce(t *testing.T) {
	f := setup(t)
	// Both players report the same match from their own side; a wins 2-1.
	f.report(t, mkarmps2.GameID, "-1350082946", f.a, f.b, "101", "010", nil)
	f.report(t, mkarmps2.GameID, "-1350082946", f.b, f.a, "010", "101", map[string]string{"pro": id(f.b)})
	a, b := f.page(t, mkarmps2.GameID, f.a), f.page(t, mkarmps2.GameID, f.b)
	require.Equal(t, mkarmps2.Mode{Wins: 1, Streak: 1, BestStreak: 1, Fatalities: 1}, rec(a.Modes[mkarmps2.Versus]))
	require.Equal(t, mkarmps2.Mode{Losses: 1, Streak: -1}, rec(b.Modes[mkarmps2.Versus]))
	require.Equal(t, "P"+id(f.a), a.Name)

	// The next match (the host's counter moves on): b wins without a fatality.
	f.report(t, mkarmps2.GameID, "-1350082945", f.b, f.a, "110", "000", map[string]string{"ft_0": "0", "ft_1": "0"})
	a, b = f.page(t, mkarmps2.GameID, f.a), f.page(t, mkarmps2.GameID, f.b)
	require.Equal(t, mkarmps2.Mode{Wins: 1, Losses: 1, Streak: -1, BestStreak: 1, Fatalities: 1}, rec(a.Modes[mkarmps2.Versus]))
	require.Equal(t, mkarmps2.Mode{Wins: 1, Losses: 1, Streak: 1, BestStreak: 1}, rec(b.Modes[mkarmps2.Versus]))

	// The same counter between another pair is another match.
	f.report(t, mkarmps2.GameID, "-1350082945", f.c, f.a, "110", "000", nil)
	require.Equal(t, 3, f.page(t, mkarmps2.GameID, f.a).Modes[mkarmps2.Versus].Games())
	require.Equal(t, 0, f.page(t, mkarmps2.PALGameID, f.a).Modes[mkarmps2.Versus].Games(), "PAL keeps its own stats")
}

func TestDisconnect(t *testing.T) {
	f := setup(t)
	// Only the player still connected reports; pro names the one who dropped.
	f.report(t, mkarmps2.GameID, "-1352004783", f.a, f.b, "000", "100", map[string]string{"dsc": "1", "dct": "1", "pro": id(f.b), "ft_0": "0", "ft_1": "0"})
	require.Equal(t, mkarmps2.Mode{Disconnects: 1}, rec(f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus]))
	require.Equal(t, mkarmps2.Mode{}, rec(f.page(t, mkarmps2.GameID, f.a).Modes[mkarmps2.Versus]), "no win for the player left")
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus].Games())

	// pro names whoever dropped, even the sender (observed in a desync, both
	// reports naming the same player); a pro that is no player blames the opponent.
	f.report(t, mkarmps2.GameID, "-1352004782", f.a, f.b, "000", "000", map[string]string{"dsc": "1", "pro": id(f.a)})
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.a).Modes[mkarmps2.Versus].Disconnects)
	f.report(t, mkarmps2.GameID, "-1352004781", f.a, f.b, "000", "000", map[string]string{"dsc": "1", "pro": "0"})
	require.Equal(t, 2, f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus].Disconnects)
}

// swapped is a report whose sender is listed second, as the game sometimes
// lists players (observed 2026-12-12): pi_0 is the opponent, pid_0 the sender.
func (f *fixture) swapped(t *testing.T, ugi string, sender, first int64, firstRounds, senderRounds string, extra map[string]string) {
	t.Helper()
	d := map[string]string{"sst": "1", "gty": "0", "ugi": ugi, "gab": "0", "dsc": "0", "dct": "0", "pro": id(first),
		"pid_0": id(sender), "pi_0": id(first), "pi_1": id(sender), "pn_0": "P" + id(first), "pn_1": "P" + id(sender),
		"ft_0": "0", "ft_1": "0"}
	for r := range 3 {
		d["r"+strconv.Itoa(r)+"w_0"] = firstRounds[r : r+1]
		d["r"+strconv.Itoa(r)+"w_1"] = senderRounds[r : r+1]
	}
	for k, v := range extra {
		d[k] = v
	}
	f.snapshot(t, mkarmps2.GameID, d)
}

func TestSenderInAnySlot(t *testing.T) {
	f := setup(t)
	// b's report lists a first; b won two rounds.
	f.swapped(t, "70", f.b, f.a, "100", "011", nil)
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus].Wins)
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.a).Modes[mkarmps2.Versus].Losses)

	// The desync seen in production: both reports list a first and name b in pro.
	f.swapped(t, "71", f.b, f.a, "000", "000", map[string]string{"dsc": "1", "dct": "1", "pro": id(f.b)})
	f.report(t, mkarmps2.GameID, "71", f.a, f.b, "000", "000", map[string]string{"dsc": "1", "dct": "1", "pro": id(f.b)})
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus].Disconnects, "counted once, against b")
	require.Zero(t, f.page(t, mkarmps2.GameID, f.a).Modes[mkarmps2.Versus].Disconnects)

	// Still only a player's own report: a stranger signing as c is not counted.
	f.swapped(t, "72", f.c, f.a, "100", "011", map[string]string{"pi_1": id(f.b), "aut_0": md5hex(pw(f.c) + f.challenge)})
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus].Wins)
}

func TestReportsNotCounted(t *testing.T) {
	f := setup(t)
	f.report(t, mkarmps2.GameID, "1", f.a, f.b, "000", "000", nil)                                 // no winner
	f.report(t, mkarmps2.GameID, "2", f.a, f.b, "110", "000", map[string]string{"gab": "1"})       // aborted
	f.report(t, mkarmps2.GameID, "3", f.a, f.b, "110", "000", map[string]string{"pid_0": id(f.c)}) // sent by someone else
	f.report(t, mkarmps2.GameID, "4", f.a, f.b, "110", "000", map[string]string{"gty": "7"})       // unknown game type
	f.report(t, mkarmps2.GameID, "5", f.a, f.b, "110", "000", map[string]string{"pi_1": "999999"}) // opponent without a profile
	require.Equal(t, mkarmps2.Mode{}, rec(f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus]))
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.a).Modes[mkarmps2.Versus].Wins, "only the last, against a missing profile, counts for a")
}

func TestMotorKombat(t *testing.T) {
	f := setup(t)
	race := map[string]string{
		"sst": "1", "gty": "1", "ugi": "77", "gab": "0", "dsc": "0", "dct": "0", "pro": "0", "pid_0": id(f.b),
		"pi_0": id(f.b), "pi_1": id(f.a), "pi_2": id(f.c), "pp_0": "1", "pp_1": "0", "pp_2": "2",
	}
	f.snapshot(t, mkarmps2.GameID, race)
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.a).Modes[mkarmps2.Motor].Wins)
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Motor].Losses)
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.c).Modes[mkarmps2.Motor].Losses)

	aborted := map[string]string{"sst": "1", "gty": "1", "ugi": "78", "gab": "1", "pid_0": id(f.a), "pi_0": id(f.a), "pi_1": id(f.b), "pp_0": "-1", "pp_1": "-1"}
	f.snapshot(t, mkarmps2.GameID, aborted)
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.a).Modes[mkarmps2.Motor].Games())
}

func TestProfileSnapshot(t *testing.T) {
	f := setup(t)
	f.snapshot(t, mkarmps2.GameID, map[string]string{"sst": "2", "gvr": "84", "pi": id(f.a), "pn": "SCORPION", "pc": "OUTWORLD",
		"ps": "NY", "pdm": "2", "pdd": "7", "pdy": "1990", "dui": "00", "player_0": "SCORPION"})
	p := f.page(t, mkarmps2.GameID, f.a)
	require.Equal(t, "SCORPION", p.Name)
	require.Equal(t, "OUTWORLD", p.City)
	require.Equal(t, [3]int{2, 7, 1990}, p.DOB)
	require.WithinDuration(t, time.Now(), time.Unix(p.Updated, 0), time.Minute, "when the snapshot completed")
}

// node is an XML element for assertions.
type node struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Children []node     `xml:",any"`
}

func (n node) attr(k string) string {
	for _, a := range n.Attrs {
		if a.Name.Local == k {
			return a.Value
		}
	}
	return "<missing>"
}

func (n node) all(name string) []node {
	var out []node
	for _, c := range n.Children {
		if c.XMLName.Local == name {
			out = append(out, c)
		}
	}
	return out
}

func (f *fixture) get(t *testing.T, path string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://gamestats.gamespy.com"+path, nil)
	rec := httptest.NewRecorder()
	f.site.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func (f *fixture) doc(t *testing.T, path string) node {
	t.Helper()
	code, body := f.get(t, path)
	require.Equal(t, http.StatusOK, code, path)
	var n node
	require.NoError(t, xml.Unmarshal([]byte(body), &n), body)
	return n
}

func TestPlayerStats(t *testing.T) {
	f := setup(t)
	f.snapshot(t, mkarmps2.GameID, map[string]string{"sst": "2", "pi": id(f.a), "pn": "SCORPION", "pc": "OUTWORLD", "ps": "NY", "pdm": "2", "pdd": "7", "pdy": "1990"})
	f.report(t, mkarmps2.GameID, "10", f.a, f.b, "110", "000", nil)
	f.report(t, mkarmps2.GameID, "11", f.a, f.b, "011", "100", nil)
	f.report(t, mkarmps2.GameID, "12", f.c, f.a, "110", "000", nil)

	p := f.doc(t, "/mkarmps2/GetPlayerStats.asp?profile_id="+id(f.a)+"&lang=eng")
	require.Equal(t, "PLAYER", p.XMLName.Local)
	require.Equal(t, id(f.a), p.attr("profile_id"), "the game finds the PLAYER by its own profile_id")
	require.Regexp(t, `^[A-Z][a-z]{2}\.\d{1,2}, \d{4} \d{1,2}:\d{2}[ap]m UTC$`, p.attr("profile_last_updated"))
	require.Equal(t, "OUTWORLD", p.attr("city"))
	require.Equal(t, "1990", p.attr("player_dob_year"))
	require.Equal(t, "11", p.attr("time_month"), "month from 0")
	require.Equal(t, "126", p.attr("time_year"), "year minus 1900")
	stats := p.all("GAME_STATS")
	require.Len(t, stats, 2)
	vs := stats[0]
	require.Equal(t, []string{"0", "1", "1", "2", "1", "-1", "0"},
		[]string{vs.attr("game_type"), vs.attr("rank"), vs.attr("position"), vs.attr("wins"), vs.attr("losses"), vs.attr("streak"), vs.attr("disconnects")})
	require.Equal(t, "-1", stats[1].attr("rank"), "unranked in Motor Kombat")
	require.Equal(t, "-1", stats[1].attr("position"), "shown as N/A")
	own := p.all("STATS")
	require.Len(t, own, 2)
	require.Equal(t, "1", own[0].attr("page_type"))
	rows := own[0].all("ENTRY")
	require.Len(t, rows, 1, "the player's own ranking row")
	require.Equal(t, []string{"1", "P" + id(f.a), "2", "1", "L 1", "0"}, // a's own proved report may rename a
		[]string{rows[0].attr("column_1"), rows[0].attr("column_2"), rows[0].attr("column_3"), rows[0].attr("column_4"), rows[0].attr("column_5"), rows[0].attr("column_6")})
	require.Empty(t, own[1].all("ENTRY"))

	unknown := f.doc(t, "/mkarmps2/GetPlayerStats.asp?profile_id=4242&lang=eng")
	require.Equal(t, "4242", unknown.attr("profile_id"))
	require.Equal(t, "-1", unknown.all("GAME_STATS")[0].attr("rank"))
	require.Equal(t, "1980", unknown.attr("player_dob_year"), "no reported birth date: upstream's stub date")
}

func TestRankings(t *testing.T) {
	f := setup(t)
	f.report(t, mkarmps2.GameID, "20", f.a, f.b, "110", "000", nil)
	f.report(t, mkarmps2.GameID, "21", f.a, f.c, "110", "000", map[string]string{"ft_0": "0"})
	f.report(t, mkarmps2.GameID, "22", f.b, f.c, "110", "000", nil)

	online := f.doc(t, "/mkarmps2/GetOnlineStats.asp?lang=eng")
	pages := online.all("STATS")
	require.Len(t, pages, 2)
	require.Equal(t, []string{"1", "0", "TOP KOMBATANTS", "Rank", "Kombatant", "Discon."},
		[]string{pages[0].attr("page_type"), pages[0].attr("game_type"), pages[0].attr("column_0"), pages[0].attr("column_1"), pages[0].attr("column_2"), pages[0].attr("column_6")})
	var order []string
	for _, e := range pages[0].all("ENTRY") {
		order = append(order, e.attr("column_1")+":"+e.attr("column_2")+":"+e.attr("column_3"))
	}
	require.Equal(t, []string{"1:P" + id(f.a) + ":2", "2:P" + id(f.b) + ":1", "3:P" + id(f.c) + ":0"}, order)
	require.Equal(t, "1", pages[1].attr("game_type"))
	require.Empty(t, pages[1].all("ENTRY"))

	hof := f.doc(t, "/mkarmps2/GetHOFStats.asp?lang=eng")
	var titles []string
	for _, p := range hof.all("STATS") {
		titles = append(titles, p.attr("page_type")+":"+p.attr("game_type")+":"+p.attr("column_0"))
	}
	require.Equal(t, []string{"0:0:MOST WINS", "0:0:BEST STREAK", "0:0:MOST FATALITIES", "0:1:MOST RACE WINS", "0:1:BEST RACE STREAK"}, titles)
	fatal := hof.all("STATS")[2].all("ENTRY")
	require.Len(t, fatal, 2)
	require.Equal(t, "P"+id(f.a), fatal[0].attr("column_2"))
	require.Equal(t, "1", fatal[0].attr("column_3"))
}

func TestServerInfoAndNews(t *testing.T) {
	f := setup(t)
	info := f.doc(t, "/mkarmps2/GetServerInfo.asp?title_id=x&local_id=0&lang=eng")
	require.Equal(t, "SERVER_INFO", info.XMLName.Local)
	require.Equal(t, "13", info.attr("online_eligible_age"))
	require.Empty(t, info.all("LOCAL_INFO"), "content_directory stays empty")

	// After server info the game loads base URL + string_table (empty here):
	// it needs a parseable document, or online login fails.
	for _, folder := range []string{"/mkarmps2/", "/mkarmpalps2/"} {
		table := f.doc(t, folder)
		require.Equal(t, "STRINGS", table.XMLName.Local, folder)
		require.Empty(t, table.Children)
	}

	// With an empty content_directory the game asks for "//news/news.html".
	for _, path := range []string{"/mkarmps2//news/news.html", "/mkarmps2/news/news.html"} {
		idx := f.doc(t, path)
		require.Equal(t, "NEWS", idx.XMLName.Local)
		require.Equal(t, "10", idx.attr("articles"), "the game looks the index up by articles=\"10\"")
		arts := idx.all("ARTICLE")
		require.Len(t, arts, 1)
		require.Equal(t, []string{"WELCOME, KOMBATANT", "12/12/26", "msg0.txt"}, []string{arts[0].attr("subject"), arts[0].attr("date"), arts[0].attr("file")})
	}
	code, body := f.get(t, "/mkarmps2/news/msg0.txt")
	require.Equal(t, http.StatusOK, code)
	require.True(t, strings.HasPrefix(body, "WELCOME, KOMBATANT\n"))

	ctx := context.Background()
	m, err := f.store.AddNews(ctx, storage.NewsMessage{GameID: mkarmps2.GameID, Published: f.now, Body: "TOURNAMENT\nFriday — be there."})
	require.NoError(t, err)
	_, err = f.store.AddNews(ctx, storage.NewsMessage{GameID: mkarmps2.PALGameID, Published: f.now, Body: "PAL ONLY"})
	require.NoError(t, err)
	arts := f.doc(t, "/mkarmps2//news/news.html").all("ARTICLE")
	require.Len(t, arts, 1, "stored news replaces the welcome")
	require.Equal(t, "msg"+id(m.ID)+".txt", arts[0].attr("file"))
	code, body = f.get(t, "/mkarmps2/news/msg"+id(m.ID)+".txt")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "TOURNAMENT\nFriday ? be there.", body, "8-bit text; other characters become ?")
	code, _ = f.get(t, "/mkarmpalps2/news/msg"+id(m.ID)+".txt")
	require.Equal(t, http.StatusNotFound, code, "another game's message")
	require.Equal(t, "PAL ONLY", f.doc(t, "/mkarmpalps2//news/news.html").all("ARTICLE")[0].attr("subject"))

	// Headlines are Latin-1: 19 characters, one byte each.
	_, err = f.store.AddNews(ctx, storage.NewsMessage{GameID: mkarmps2.PALGameID, Published: f.now.Add(time.Hour), Body: strings.Repeat("\u00a3", 20)})
	require.NoError(t, err)
	_, raw := f.get(t, "/mkarmpalps2//news/news.html")
	require.Contains(t, raw, `subject="`+strings.Repeat("\xa3", 19)+`"`)

	for _, path := range []string{"/mkarmps2/nope.asp", "/mkarmps2/news/msgx.txt", "/other/GetServerInfo.asp"} {
		code, body := f.get(t, path)
		require.Equal(t, http.StatusNotFound, code, path)
		require.Empty(t, body, "an empty 404, as OpenSpy's site")
	}
	rec := httptest.NewRecorder()
	f.site.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gamestats.gamespy.com/mkarmps2/GetServerInfo.asp", nil))
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestPageJSONKeepsProcessorKeys(t *testing.T) {
	f := setup(t)
	f.report(t, mkarmps2.GameID, "30", f.a, f.b, "110", "000", nil)
	pg, err := f.store.PlayerProgress(context.Background(), mkarmps2.GameID, f.a, mkarmps2.PageKey)
	require.NoError(t, err)
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(pg.Data, &raw))
	require.Contains(t, raw, "snapstats_applied")
	require.Contains(t, raw, "matches")
}

// round is a match report as Rules sees it, at an explicit time.
func round(at time.Time, host int, me, them int64, mine, theirs string) snapstats.Round {
	r := snapstats.Round{GameID: mkarmps2.GameID, HostProfileID: host, Time: at, Game: map[string]string{
		"sst": "1", "gty": "0", "ugi": strconv.FormatInt(at.Unix(), 10), "gab": "0", "dsc": "0", "dct": "0", "pro": id(me)}}
	p0 := snapstats.Player{Index: 0, Keys: map[string]string{"pid": id(me), "pi": id(me), "pn": "P" + id(me), "ft": "0"}}
	p1 := snapstats.Player{Index: 1, Keys: map[string]string{"pi": id(them), "pn": "P" + id(them), "ft": "0"}}
	for k := range 3 {
		p0.Keys["r"+strconv.Itoa(k)+"w"] = mine[k : k+1]
		p1.Keys["r"+strconv.Itoa(k)+"w"] = theirs[k : k+1]
	}
	r.Players = []snapstats.Player{p0, p1}
	if host != 0 {
		r.Challenge = "ghijk" // only snapshots with a challenge record a proved host
	}
	return r
}

func apply(t *testing.T, page json.RawMessage, r snapstats.Round, pid int64) json.RawMessage {
	t.Helper()
	for _, p := range mkarmps2.NewRules(nil).Players(r) {
		if p.ProfileID == pid {
			out, err := mkarmps2.NewRules(nil).Add(page, r, p)
			require.NoError(t, err)
			return out
		}
	}
	return page
}

func TestStreaksFollowMatchTime(t *testing.T) {
	base := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	// Two wins then a loss, applied loss first, then the wins in reverse.
	var page json.RawMessage
	page = apply(t, page, round(base.Add(3*time.Minute), 0, 1, 2, "000", "110"), 1)
	page = apply(t, page, round(base.Add(2*time.Minute), 0, 1, 2, "110", "000"), 1)
	page = apply(t, page, round(base.Add(1*time.Minute), 0, 1, 2, "110", "000"), 1)
	p, err := mkarmps2.DecodePage(page)
	require.NoError(t, err)
	require.Equal(t, mkarmps2.Mode{Wins: 2, Losses: 1, Streak: -1, BestStreak: 2}, rec(p.Modes[mkarmps2.Versus]), "as if played in order")
	require.Equal(t, base.Add(3*time.Minute).Unix(), p.Updated, "the newest match, not the last processed")

	// Past the history window the oldest results fold into the base streaks.
	page = nil
	for i := range 70 {
		page = apply(t, page, round(base.Add(time.Duration(i)*time.Minute), 0, 1, 2, "110", "000"), 1)
	}
	p, _ = mkarmps2.DecodePage(page)
	m := p.Modes[mkarmps2.Versus]
	require.Len(t, m.Recent, 64)
	require.Equal(t, 70, m.Streak)
	require.Equal(t, 70, m.BestStreak)
}

func TestVerifiedSender(t *testing.T) {
	at := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	require.True(t, mkarmps2.NewRules(nil).Accept(round(at, 1, 1, 2, "110", "000")), "the session's own profile")
	require.False(t, mkarmps2.NewRules(nil).Accept(round(at, 3, 1, 2, "110", "000")), "a session proving profile 3 cannot report for 1")
	require.True(t, mkarmps2.NewRules(nil).Accept(round(at, 0, 1, 2, "110", "000")), "no proved profile: unverified, accepted")

	prof := func(host int, city string) snapstats.Round {
		r := snapstats.Round{GameID: mkarmps2.GameID, HostProfileID: host, Time: at,
			Game: map[string]string{"sst": "2", "pi": "1", "pn": "P1", "pc": city, "ps": "NY", "pdm": "2", "pdd": "7", "pdy": "1990"}}
		if host != 0 {
			r.Challenge = "ghijk"
		}
		return r
	}
	require.False(t, mkarmps2.NewRules(nil).Accept(prof(3, "X")), "another profile's snapshot from a proved session")
	page := apply(t, nil, prof(0, "FIRST"), 1)
	page = apply(t, page, prof(0, "FORGED"), 1)
	p, _ := mkarmps2.DecodePage(page)
	require.Equal(t, "FIRST", p.City, "an unverified snapshot cannot change a set profile")
	page = apply(t, page, prof(1, "MOVED"), 1)
	p, _ = mkarmps2.DecodePage(page)
	require.Equal(t, "MOVED", p.City, "the verified owner can")

	// An unverified match report only fills an empty name.
	r := round(at, 0, 2, 1, "110", "000")
	r.Players[1].Keys["pn"] = "RENAMED"
	page = apply(t, page, r, 1)
	p, _ = mkarmps2.DecodePage(page)
	require.Equal(t, "P1", p.Name)
}

func TestClipKeepsUTF8(t *testing.T) {
	f := setup(t)
	for name, want := range map[string]string{
		"123456789012345678\u00e9": "123456789012345678",  // 20 bytes: the 2-byte character is dropped whole
		"1234567890123456789":      "1234567890123456789", // exactly 19 bytes
		"12345678901234567890":     "1234567890123456789", // 20 ASCII bytes
	} {
		f.snapshot(t, mkarmps2.GameID, map[string]string{"sst": "2", "pi": id(f.c), "pn": name})
		f.report(t, mkarmps2.GameID, "9"+strconv.Itoa(len(name)), f.c, f.a, "110", "000", map[string]string{"pn_0": name})
		online := f.doc(t, "/mkarmps2/GetOnlineStats.asp?lang=eng")
		var got string
		for _, e := range online.all("STATS")[0].all("ENTRY") {
			if e.attr("column_1") == "1" {
				got = e.attr("column_2")
			}
		}
		require.Equal(t, want, got, name)
		require.True(t, utf8.ValidString(got))
		ctx := context.Background()
		require.NoError(t, f.store.UpdatePlayerProgress(ctx, mkarmps2.GameID, f.c, mkarmps2.PageKey, func(json.RawMessage) (json.RawMessage, error) {
			return json.Marshal(mkarmps2.Page{})
		}))
	}
}

func TestProofs(t *testing.T) {
	f := setup(t)
	signedBy := func(pid int64) string { return md5hex(pw(pid) + f.challenge) }

	f.report(t, mkarmps2.GameID, "40", f.a, f.b, "110", "000", map[string]string{"aut_0": signedBy(f.b)})
	f.report(t, mkarmps2.GameID, "41", f.a, f.b, "110", "000", map[string]string{"aut_0": " "})
	f.report(t, mkarmps2.GameID, "42", f.a, f.b, "110", "000", map[string]string{"aut_0": strings.ToUpper(md5hex("wrong" + f.challenge))})
	require.Zero(t, f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus].Games(), "a's report signed by b, unsigned, or with the wrong password")

	f.report(t, mkarmps2.GameID, "43", f.a, f.b, "110", "000", map[string]string{"aut_0": strings.ToUpper(signedBy(f.a))})
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus].Losses, "a's own proof, in any case, counts for both")

	// A profile without a stored password cannot be proved.
	u, err := f.store.CreateUser(context.Background(), storage.User{Email: "synth-x@mail", PasswordMD5: "aa"})
	require.NoError(t, err)
	stranger, err := f.store.CreateProfile(context.Background(), storage.Profile{UserID: u.ID, Nick: "STRANGER", NamespaceID: 1})
	require.NoError(t, err)
	f.report(t, mkarmps2.GameID, "44", stranger.ID, f.b, "110", "000", nil)
	require.Equal(t, 1, f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus].Games())

	// A proved profile snapshot changes an established profile; a forged one cannot.
	prof := func(city string, extra map[string]string) map[string]string {
		d := map[string]string{"sst": "2", "pi": id(f.c), "pn": "P" + id(f.c), "pc": city, "ps": "NY", "pdm": "1", "pdd": "2", "pdy": "1990"}
		for k, v := range extra {
			d[k] = v
		}
		return d
	}
	f.snapshot(t, mkarmps2.GameID, prof("FIRST", nil))
	f.snapshot(t, mkarmps2.GameID, prof("FORGED", map[string]string{"aut_0": signedBy(f.a)}))
	require.Equal(t, "FIRST", f.page(t, mkarmps2.GameID, f.c).City)
	f.snapshot(t, mkarmps2.GameID, prof("MOVED", nil))
	require.Equal(t, "MOVED", f.page(t, mkarmps2.GameID, f.c).City, "the owner's proved snapshot")

	// Snapshots stored before challenges were kept count, unverified.
	f.challenge = ""
	f.report(t, mkarmps2.GameID, "45", f.a, f.b, "110", "000", map[string]string{"aut_0": "0123"})
	require.Equal(t, 2, f.page(t, mkarmps2.GameID, f.b).Modes[mkarmps2.Versus].Losses)
	f.snapshot(t, mkarmps2.GameID, prof("LEGACY", nil))
	require.Equal(t, "MOVED", f.page(t, mkarmps2.GameID, f.c).City, "an unverified snapshot cannot change a set profile")

	// An older snapshot's host profile may come from getpid, unproved: it
	// does not make the sender verified.
	ctx := context.Background()
	sid, err := f.store.CreateGameSnapshot(ctx, mkarmps2.GameID, int(f.c), "192.0.2.30:6500", "")
	require.NoError(t, err)
	require.NoError(t, f.store.AppendGameSnapshot(ctx, sid, storage.GameSnapshotUpdate{GameID: mkarmps2.GameID, Data: prof("GETPID", nil), Completed: true}))
	require.NoError(t, f.proc.ProcessSnapshot(ctx, sid))
	require.Equal(t, "MOVED", f.page(t, mkarmps2.GameID, f.c).City)
}

func TestProofsOff(t *testing.T) {
	r := round(time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC), 0, 1, 2, "110", "000")
	r.Challenge = "ghijk"
	v, err := mkarmps2.NewRules(nil).Verify(context.Background(), r)
	require.NoError(t, err)
	require.Equal(t, snapstats.Unchecked, v, "no checker (REOPENEDSPY_MKA_PROOFS=false): unverified, counted")
	v, err = mkarmps2.NewRules(passwords{}).Verify(context.Background(), r)
	require.NoError(t, err)
	require.Equal(t, snapstats.Rejected, v)
}

func TestLobbyKeys(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	lobby := mkarmps2.NewLobbyKeys(nil, f.store, 0)
	require.NoError(t, lobby.Refresh(ctx))
	require.Nil(t, lobby.ChannelKeys(mkarmps2.GameID, int(f.a)), "no page, no overlay: the client's own keys stand")

	f.report(t, mkarmps2.GameID, "50", f.a, f.b, "110", "000", nil)
	require.NoError(t, lobby.Refresh(ctx))
	a := lobby.ChannelKeys(mkarmps2.GameID, int(f.a))
	require.Equal(t, map[string]string{
		"b_0_0": "1", "b_0_1": "1", "b_0_2": "1", "b_0_3": "0", "b_0_4": "1", "b_0_5": "0", // rank, position, W, L, streak, disconnects
		"b_1_0": "-1", "b_1_1": "-1", "b_1_2": "0", "b_1_3": "0", "b_1_4": "0", "b_1_5": "0", // unranked: N/A
	}, a)
	b := lobby.ChannelKeys(mkarmps2.GameID, int(f.b))
	require.Equal(t, []string{"2", "2", "0", "1", "-1", "0"},
		[]string{b["b_0_0"], b["b_0_1"], b["b_0_2"], b["b_0_3"], b["b_0_4"], b["b_0_5"]})
	require.Nil(t, lobby.ChannelKeys(mkarmps2.PALGameID, int(f.a)), "PAL is its own game")

	// The same numbers GetPlayerStats sends.
	gs := f.doc(t, "/mkarmps2/GetPlayerStats.asp?profile_id="+id(f.b)).all("GAME_STATS")[0]
	for i, name := range mkarmps2.GameStatsNames {
		require.Equal(t, gs.attr(name), b["b_0_"+strconv.Itoa(i)], name)
	}
}

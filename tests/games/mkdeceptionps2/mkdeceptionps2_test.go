package mkdeceptionps2_test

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

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/kombat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/mkarmps2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/mkdeceptionps2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

type fixture struct {
	store     *storage.Memory
	proc      *snapstats.Processor
	site      *kombat.Site
	a, b      int64
	now       time.Time
	challenge string
}

// passwords checks proofs as the server does: hex MD5 of the profile's
// password followed by the challenge.
type passwords map[int64]string

func (pw passwords) CheckProof(_ context.Context, pid int64, challenge, proof string) (bool, error) {
	p, ok := pw[pid]
	return ok && md5hex(p+challenge) == strings.ToLower(proof), nil
}

func md5hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

func setup(t *testing.T) *fixture {
	ctx := context.Background()
	f := &fixture{store: storage.NewMemory(), now: time.Date(2026, 12, 12, 1, 2, 3, 0, time.UTC), challenge: "ghijk"}
	for i, p := range []*int64{&f.a, &f.b} {
		u, err := f.store.CreateUser(ctx, storage.User{Email: "synth-" + strconv.Itoa(i) + "@mail", PasswordMD5: "aa"})
		require.NoError(t, err)
		pr, err := f.store.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: "SYNTH" + strconv.Itoa(i), NamespaceID: 1})
		require.NoError(t, err)
		*p = pr.ID
	}
	known := passwords{f.a: "pw" + id(f.a), f.b: "pw" + id(f.b)}
	f.proc = snapstats.New(nil, snapstats.Deps{Snapshots: f.store, Pages: f.store, Profiles: f.store, Persist: f.store},
		snapstats.Options{Rulesets: mkdeceptionps2.Rulesets(known), Now: func() time.Time { return f.now }})
	f.site = mkdeceptionps2.NewSite(nil, f.store, func() time.Time { return f.now })
	return f
}

// report is one console's match report (0x409000): its own player is
// player 0. rounds sets round_<r>_<key>_<n> from two strings of 0/1 per round.
func report(ugi string, gameType int, me, them int64, key, mine, theirs string, extra map[string]string) map[string]string {
	d := map[string]string{
		"snapshot_type": "1", "game_ver": "98", "gamever": "1.0", "unique_game_id": ugi,
		"game_aborted": "0", "disconnect": "0", "disconnect_type": "0", "profile_aborted": "0",
		"game_type": strconv.Itoa(gameType), "game_round_max": "3", "game_round": "2", "violence": strconv.Itoa(gameType),
		"deathtraps_on": "1", "pid_0": id(me), "player_0": "P" + id(me), "dnas_unique_id_0": "00",
		"profile_id_0": id(me), "player_name_0": "P" + id(me), "player_city_0": "TOWN", "player_state_0": "AA",
		"profile_id_1": id(them), "player_name_1": "P" + id(them), "player_city_1": "CITY", "player_state_1": "BB",
		"fatality_0": "0", "fatality_1": "0", "character_0": "3", "character_1": "7",
	}
	for r := range len(mine) {
		d["round_"+strconv.Itoa(r)+"_"+key+"_0"] = mine[r : r+1]
		d["round_"+strconv.Itoa(r)+"_"+key+"_1"] = theirs[r : r+1]
	}
	for k, v := range extra {
		d[k] = v
	}
	return d
}

// profile is a profile snapshot as observed on 2026-12-12 (synthetic values).
func profile(pid int64, city string) map[string]string {
	return map[string]string{
		"snapshot_type": "2", "game_ver": "98", "profile_id": id(pid), "pid_0": id(pid), "player_0": "P" + id(pid),
		"player_name": "P" + id(pid), "player_city": city, "player_state": "NA", "ctime_0": "0",
		"player_dob_month": "4", "player_dob_day": "19", "player_dob_year": "1975", "dnas_unique_id": "00",
	}
}

func (f *fixture) send(t *testing.T, game int, data map[string]string) {
	t.Helper()
	ctx := context.Background()
	if _, ok := data["auth_0"]; !ok {
		data["auth_0"] = md5hex("pw" + data["pid_0"] + f.challenge)
	}
	sid, err := f.store.CreateGameSnapshot(ctx, game, 0, "192.0.2.30:6500", f.challenge)
	require.NoError(t, err)
	require.NoError(t, f.store.AppendGameSnapshot(ctx, sid, storage.GameSnapshotUpdate{GameID: game, Data: data, Completed: true}))
	require.NoError(t, f.proc.ProcessSnapshot(ctx, sid))
}

func (f *fixture) page(t *testing.T, pid int64) kombat.Page {
	t.Helper()
	pg, err := f.store.PlayerProgress(context.Background(), mkdeceptionps2.GameID, pid, kombat.PageKey)
	var raw []byte
	if err == nil {
		raw = pg.Data
	} else {
		require.ErrorIs(t, err, storage.ErrNotFound)
	}
	p, err := kombat.DecodePage(raw, mkdeceptionps2.GameTypes)
	require.NoError(t, err)
	return p
}

func counts(m kombat.Mode) [4]int { return [4]int{m.Wins, m.Losses, m.Disconnects, m.Fatalities} }

func TestVersusCountsOnce(t *testing.T) {
	f := setup(t)
	// Both consoles report the same match, each with itself first.
	f.send(t, mkdeceptionps2.GameID, report("7001", mkdeceptionps2.Versus, f.a, f.b, "round_winner", "101", "010", map[string]string{"fatality_0": "1", "fatality_1": "1"}))
	f.send(t, mkdeceptionps2.GameID, report("7001", mkdeceptionps2.Versus, f.b, f.a, "round_winner", "010", "101", map[string]string{"fatality_0": "1", "fatality_1": "1"}))
	require.Equal(t, [4]int{1, 0, 0, 1}, counts(f.page(t, f.a).Modes[mkdeceptionps2.Versus]))
	require.Equal(t, [4]int{0, 1, 0, 0}, counts(f.page(t, f.b).Modes[mkdeceptionps2.Versus]))
	require.Equal(t, "P"+id(f.a), f.page(t, f.a).Name)

	f.send(t, mkdeceptionps2.GameID, report("7002", mkdeceptionps2.Versus, f.b, f.a, "round_winner", "110", "000", nil))
	require.Equal(t, [4]int{1, 1, 0, 0}, counts(f.page(t, f.b).Modes[mkdeceptionps2.Versus]))
	require.Equal(t, -1, f.page(t, f.a).Modes[mkdeceptionps2.Versus].Streak)
}

func TestPuzzleAndChess(t *testing.T) {
	f := setup(t)
	f.send(t, mkdeceptionps2.GameID, report("8001", mkdeceptionps2.Puzzle, f.a, f.b, "alive", "011", "100", nil))
	require.Equal(t, [4]int{1, 0, 0, 0}, counts(f.page(t, f.a).Modes[mkdeceptionps2.Puzzle]), "alive in more rounds wins")
	require.Equal(t, [4]int{0, 1, 0, 0}, counts(f.page(t, f.b).Modes[mkdeceptionps2.Puzzle]))

	f.send(t, mkdeceptionps2.GameID, report("8002", mkdeceptionps2.Chess, f.a, f.b, "chess_score", "0", "1", nil))
	require.Equal(t, [4]int{1, 0, 0, 0}, counts(f.page(t, f.b).Modes[mkdeceptionps2.Chess]), "the winner's chess score is 1")
	require.Equal(t, [4]int{0, 1, 0, 0}, counts(f.page(t, f.a).Modes[mkdeceptionps2.Chess]))
	require.Zero(t, f.page(t, f.a).Modes[mkdeceptionps2.Versus].Games())
}

func TestQuitAndLostConnection(t *testing.T) {
	f := setup(t)
	// The game names the player who left; the other gets nothing.
	f.send(t, mkdeceptionps2.GameID, report("9001", mkdeceptionps2.Versus, f.a, f.b, "round_winner", "000", "100",
		map[string]string{"game_aborted": "1", "profile_aborted": id(f.b)}))
	require.Equal(t, [4]int{0, 0, 1, 0}, counts(f.page(t, f.b).Modes[mkdeceptionps2.Versus]))
	require.Zero(t, f.page(t, f.a).Modes[mkdeceptionps2.Versus].Games())

	// A lost connection names nobody and counts for no one.
	f.send(t, mkdeceptionps2.GameID, report("9002", mkdeceptionps2.Versus, f.a, f.b, "round_winner", "100", "000",
		map[string]string{"disconnect": "1", "disconnect_type": "1"}))
	f.send(t, mkdeceptionps2.GameID, report("9003", mkdeceptionps2.Versus, f.a, f.b, "round_winner", "100", "000",
		map[string]string{"game_aborted": "1", "profile_aborted": "12345"}))
	require.Equal(t, 1, f.page(t, f.b).Modes[mkdeceptionps2.Versus].Games())
	require.Zero(t, f.page(t, f.a).Modes[mkdeceptionps2.Versus].Games())
}

func TestProfileAndProofs(t *testing.T) {
	f := setup(t)
	f.send(t, mkdeceptionps2.GameID, profile(f.a, "ABC"))
	p := f.page(t, f.a)
	require.Equal(t, "ABC", p.City)
	require.Equal(t, [3]int{4, 19, 1975}, p.DOB)

	forged := profile(f.a, "FORGED")
	forged["auth_0"] = md5hex("pw" + id(f.b) + f.challenge)
	f.send(t, mkdeceptionps2.GameID, forged)
	require.Equal(t, "ABC", f.page(t, f.a).City)

	other := profile(f.a, "OTHER")
	other["pid_0"] = id(f.b) // b's console cannot send a's profile
	f.send(t, mkdeceptionps2.GameID, other)
	require.Equal(t, "ABC", f.page(t, f.a).City)

	f.send(t, mkdeceptionps2.GameID, report("7100", mkdeceptionps2.Versus, f.a, f.b, "round_winner", "110", "000",
		map[string]string{"auth_0": md5hex("wrong" + f.challenge)}))
	require.Zero(t, f.page(t, f.b).Modes[mkdeceptionps2.Versus].Games(), "a wrong proof counts for nobody")
}

func TestIsMatch(t *testing.T) {
	rules := mkdeceptionps2.NewRules(nil)
	round := func(d map[string]string) snapstats.Round {
		r, ok := snapstats.ParseRound(storage.GameSnapshot{Updates: []storage.GameSnapshotUpdate{{Data: d, Completed: true}}})
		require.True(t, ok)
		return r
	}
	require.False(t, rules.IsMatch(round(profile(5, "ABC"))), "the profile sent at sign-in is no match")
	require.True(t, rules.IsMatch(round(report("1", 0, 5, 6, "round_winner", "000", "000", map[string]string{"disconnect": "1"}))),
		"a lost connection still means the pair connected")

	// The processor answers for NAT negotiation; games without rules count every snapshot.
	f := setup(t)
	snap := func(game int, d map[string]string) storage.GameSnapshot {
		return storage.GameSnapshot{GameID: game, Updates: []storage.GameSnapshotUpdate{{Data: d, Completed: true}}}
	}
	require.False(t, f.proc.IsMatch(snap(mkdeceptionps2.GameID, profile(5, "ABC"))))
	require.True(t, f.proc.IsMatch(snap(mkdeceptionps2.PALGameID, report("2", 1, 5, 6, "alive", "1", "0", nil))))
	require.True(t, f.proc.IsMatch(snap(1, profile(5, "ABC"))))
}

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

func (f *fixture) doc(t *testing.T, path string) node {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://gamestats.gamespy.com"+path, nil)
	rec := httptest.NewRecorder()
	f.site.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, path)
	var n node
	require.NoError(t, xml.Unmarshal(rec.Body.Bytes(), &n), rec.Body.String())
	return n
}

func TestSite(t *testing.T) {
	f := setup(t)
	f.send(t, mkdeceptionps2.GameID, profile(f.a, "ABC"))
	f.send(t, mkdeceptionps2.GameID, report("7200", mkdeceptionps2.Chess, f.a, f.b, "chess_score", "1", "0", nil))

	p := f.doc(t, "/mkdeceptionps2/GetPlayerStats.asp?profile_id="+id(f.a))
	require.Equal(t, id(f.a), p.attr("profile_id"))
	require.Equal(t, "ABC", p.attr("city"))
	gs := p.all("GAME_STATS")
	require.Len(t, gs, 3)
	require.Equal(t, []string{"1", "1", "1", "0", "1", "0"},
		[]string{gs[2].attr("rank"), gs[2].attr("position"), gs[2].attr("wins"), gs[2].attr("losses"), gs[2].attr("streak"), gs[2].attr("disconnects")})
	require.Equal(t, "-1", gs[0].attr("rank"), "unranked in Versus")

	hof := f.doc(t, "/mkdeceptionps2/GetHOFStats.asp?lang=eng")
	require.Len(t, hof.all("STATS"), 7)
	online := f.doc(t, "/mkdeceptionps2/GetOnlineStats.asp?lang=eng").all("STATS")
	require.Len(t, online, 3)
	require.Equal(t, "TOP KOMBATANTS", online[2].attr("column_0"))
	require.Len(t, online[2].all("ENTRY"), 2)

	news := f.doc(t, "/mkdeceptionps2/news/news.html")
	require.Equal(t, "10", news.attr("articles"))
	require.Equal(t, "WELCOME, KOMBATANT", news.all("ARTICLE")[0].attr("subject"))

	pal := f.doc(t, "/mkdeceppalps2/GetPlayerStats.asp?profile_id="+id(f.a))
	require.Equal(t, "0", pal.all("GAME_STATS")[2].attr("wins"), "PAL keeps its own stats")
}

func TestLobbyKeysServeEveryGame(t *testing.T) {
	f := setup(t)
	f.send(t, mkdeceptionps2.GameID, report("7300", mkdeceptionps2.Puzzle, f.a, f.b, "alive", "110", "001", nil))
	// An Armageddon record for the same profile: one overlay serves both games.
	ctx := context.Background()
	require.NoError(t, f.store.PutPlayerProgress(ctx, storage.PlayerProgressPage{GameID: mkarmps2.GameID, ProfileID: f.a,
		PageKey: kombat.PageKey, Data: json.RawMessage(`{"modes":[{"wins":0,"losses":2,"streak":-2,"recent":[{"t":1,"o":"l"},{"t":2,"o":"l"}]},{}]}`)}))
	lobby := kombat.NewLobbyKeys(nil, f.store, 0, mkarmps2.Game, mkdeceptionps2.Game)
	require.NoError(t, lobby.Refresh(ctx))
	keys := lobby.ChannelKeys(mkdeceptionps2.GameID, int(f.a))
	require.Equal(t, "1", keys["b_1_2"], "puzzle wins")
	require.Equal(t, "-1", keys["b_2_0"], "unranked in chess")
	require.Len(t, keys, 18)
	mka := lobby.ChannelKeys(mkarmps2.GameID, int(f.a))
	require.Len(t, mka, 12, "Armageddon has two modes")
	require.Equal(t, []string{"1", "1", "0", "2", "-2"}, []string{mka["b_0_0"], mka["b_0_1"], mka["b_0_2"], mka["b_0_3"], mka["b_0_4"]})
	require.Equal(t, "0", keys["b_0_3"], "each game keeps its own record")
}

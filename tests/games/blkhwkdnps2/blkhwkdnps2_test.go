package blkhwkdnps2_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/blkhwkdnps2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gamestats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/service/web/webtest"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

type fixture struct {
	store      *storage.Memory
	a, b, c    int64
	url        string
	processor  *snapstats.Processor
	handler    http.Handler
	afterHours time.Time
}

func setup(t *testing.T) *fixture {
	ctx := context.Background()
	f := &fixture{store: storage.NewMemory()}
	profile := func(email, nick, unique string) int64 {
		u, err := f.store.CreateUser(ctx, storage.User{Email: email, PasswordMD5: "aa"})
		require.NoError(t, err)
		p, err := f.store.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: nick, Uniquenick: unique, NamespaceID: 1})
		require.NoError(t, err)
		return p.ID
	}
	f.a = profile("synth-a@mail", "a-nick", "SynthA")
	f.b = profile("synth-b@mail", "SynthB", "")
	f.c = profile("synth-c@mail", "c-nick", "Pipe|Name^x")
	f.afterHours = time.Now().Add(7 * time.Hour)
	f.processor = snapstats.New(nil, snapstats.Deps{Snapshots: f.store, Pages: f.store, Profiles: f.store, Persist: f.store},
		snapstats.Options{Rulesets: blkhwkdnps2.Rulesets(), Now: func() time.Time { return f.afterHours }})
	pages := map[string]http.Handler{}
	for _, site := range blkhwkdnps2.Sites {
		pages[site.Path] = blkhwkdnps2.NewLeaderboard(nil, f.store, site)
	}
	f.handler = gamestats.New(servicetest.Runtime(t, "web", nil), f.store, gamestats.Options{Pages: pages})
	f.url = webtest.Serve(t, f.handler)
	return f
}

// snapshot stores a snapshot of game with one update (gstats KeyMap output).
func (f *fixture) snapshot(t *testing.T, game int, data map[string]string, done bool) int64 {
	ctx := context.Background()
	id, err := f.store.CreateGameSnapshot(ctx, game, int(f.a), "192.0.2.10:3658", "")
	require.NoError(t, err)
	require.NoError(t, f.store.AppendGameSnapshot(ctx, id, storage.GameSnapshotUpdate{ProfileID: int(f.a), GameID: game, Data: data, Completed: done}))
	return id
}

// totals reads a profile's totals page.
func (f *fixture) totals(t *testing.T, game int, pid int64) blkhwkdnps2.Totals {
	page, err := f.store.PlayerProgress(context.Background(), game, pid, blkhwkdnps2.PageKey)
	require.NoError(t, err)
	var got blkhwkdnps2.Totals
	require.NoError(t, json.Unmarshal(page.Data, &got))
	return got
}

// rankSlot reads a profile's rank slot as the game does (type 2, index 0).
func (f *fixture) rankSlot(t *testing.T, game int, pid int64) string {
	d, err := f.store.PersistData(context.Background(), storage.PersistKey{ProfileID: int(pid), GameID: game, Type: 2, Index: 0}, time.Time{})
	require.NoError(t, err)
	return string(d.Data)
}

// round is a synthetic ranked team round as the host's snapshot sends it
// (keys with a zero value are left out, as the game does).
func (f *fixture) round() map[string]string {
	return map[string]string{
		"statsver": "1", "gamever": "1.02", "dedicated": "0", "maxplayers": "16", "gametype": "CTF", "mapname": "synth",
		"score_t0": "10", "score_t1": "5", "roundtime": "600", "numplayers": "4",
		"pid_0": fmt.Sprint(f.a), "auth_0": "0123456789abcdef0123456789abcdef", "t0time_0": "600", "med_sp_0": "3", "med_tm_0": "300",
		"m16_k_0": "5", "m16_d_0": "2", "m16_s_0": "1", "m16_f_0": "100", "m16_h_0": "40", "m16_t_0": "300", "knf_k_0": "1",
		"flag_c_0": "2", "flag_s_0": "1",
		"pid_1": fmt.Sprint(f.b), "auth_1": "x", "t1time_1": "600", "cqb_sp_1": "4", "cqb_tm_1": "400", "tks_1": "1",
		"m16_k_1": "3", "m16_d_1": "4", "m16_f_1": "50", "m16_h_1": "10", "m16_t_1": "400",
		"pid_2": fmt.Sprint(f.c), "auth_2": "x", "t0time_2": "300", "sni_sp_2": "1", "sni_tm_2": "200",
		"m24_k_2": "2", "m24_s_2": "2", "m24_f_2": "4", "m24_h_2": "3", "m24_t_2": "200",
		"pid_3": "999999", "m16_k_3": "9",
	}
}

func (f *fixture) get(t *testing.T, path string) string {
	t.Helper()
	res := webtest.Do(t, http.MethodGet, f.url+path, "")
	require.Equal(t, http.StatusOK, res.Status, path)
	return res.Body
}

func TestProcessorTotals(t *testing.T) {
	ctx := context.Background()
	f := setup(t)
	f.snapshot(t, blkhwkdnps2.TeamSabreGameID, f.round(), true)
	f.snapshot(t, blkhwkdnps2.TeamSabreGameID, map[string]string{"pid_0": fmt.Sprint(f.a), "m16_k_0": "50"}, false)
	n, err := f.processor.ProcessPending(ctx, blkhwkdnps2.TeamSabreGameID)
	require.NoError(t, err)
	require.Equal(t, 1, n, "the unfinished snapshot is dropped, not applied")
	n, err = f.processor.ProcessPending(ctx, blkhwkdnps2.TeamSabreGameID)
	require.NoError(t, err)
	require.Zero(t, n)
	_, err = f.store.PlayerProgress(ctx, blkhwkdnps2.TeamSabreGameID, 999999, blkhwkdnps2.PageKey)
	require.ErrorIs(t, err, storage.ErrNotFound, "players without a profile are skipped")

	got := f.totals(t, blkhwkdnps2.TeamSabreGameID, f.a)
	require.Equal(t, map[string]*blkhwkdnps2.Mode{"ctf": {Rounds: 1, Won: 1, Kills: 6, FlagsCaptured: 2, FlagsSaved: 1}}, got.Modes)
	require.Len(t, got.Medals, 1, "6 kills: the first infantry badge (5)")
	require.Equal(t, 1, got.Medals["ib"].Level)
	require.InDelta(t, time.Now().Unix(), got.Medals["ib"].Time, 60)
	got.Modes, got.Medals = nil, nil
	require.Equal(t, blkhwkdnps2.Totals{Rounds: 1, Won: 1, Connected: 600, Spawns: [4]int{3}, Alive: [4]float64{300},
		FlagsCaptured: 2, FlagsSaved: 1, Weapons: map[string]*blkhwkdnps2.Weapon{
			"m16": {Kills: 5, Deaths: 2, Headshots: 1, Fired: 100, Hits: 40, Time: 300}, "knf": {Kills: 1}}}, got)
	require.Equal(t, 180, got.Merit(), "18 merit events at 10 points")
	require.Equal(t, 2, got.Rank(), "101-350: Private First Class")
}

func TestRankSlot(t *testing.T) {
	ctx := context.Background()
	f := setup(t)
	id := f.snapshot(t, blkhwkdnps2.TeamSabreGameID, f.round(), true)
	s, err := f.store.GameSnapshot(ctx, id)
	require.NoError(t, err)
	f.processor.SnapshotCompleted(ctx, s)
	require.NoError(t, f.processor.ProcessSnapshot(ctx, id))
	require.NoError(t, f.processor.ProcessSnapshot(ctx, id), "a processed snapshot is not applied twice")
	require.Equal(t, 1, f.totals(t, blkhwkdnps2.TeamSabreGameID, f.a).Rounds)

	slot := f.rankSlot(t, blkhwkdnps2.TeamSabreGameID, f.a)
	ib := f.totals(t, blkhwkdnps2.TeamSabreGameID, f.a).Medals["ib"].Time
	want := `\overallrank\2\overallmerit\180\tdm_rank\0\tdm_merit\0\ctf_rank\2\ctf_merit\180` +
		`\tkoth_rank\0\tkoth_merit\0\aad_rank\0\aad_merit\0\fb_rank\0\fb_merit\0\ffa_rank\0\ffa_merit\0` +
		`\tag_rank\0\tag_merit\0\ttag_rank\0\ttag_merit\0\dsc\0\dsc_time\0\hgm\0\hgm_time\0\sm\0\sm_time\0` +
		`\ib\1\ib_time\` + fmt.Sprint(ib) + `\bs\0\bs_time\0\ss\0\ss_time\0\hm\0\hm_time\0\cmb\0\cmb_time\0` +
		`\ph\0\ph_time\0\dssm\0\dssm_time\0\aam\0\aam_time\0\dc\0\dc_time\0\msm\0\msm_time\0\dc2\0\dc2_time\0` + "\x00"
	require.Equal(t, want, slot)
	_, err = f.store.PersistData(ctx, storage.PersistKey{ProfileID: 999999, GameID: blkhwkdnps2.TeamSabreGameID, Type: 2}, time.Time{})
	require.ErrorIs(t, err, storage.ErrNotFound)
}

func TestSyncSavesMigratedMedalsOnce(t *testing.T) {
	ctx := context.Background()
	f := setup(t)
	id := f.snapshot(t, blkhwkdnps2.TeamSabreGameID, f.round(), true)
	require.NoError(t, f.processor.ProcessSnapshot(ctx, id))
	// A page from before medals: the same totals, none awarded.
	old := f.totals(t, blkhwkdnps2.TeamSabreGameID, f.a)
	old.Medals = nil
	require.NoError(t, f.store.UpdatePlayerProgress(ctx, blkhwkdnps2.TeamSabreGameID, f.a, blkhwkdnps2.PageKey, func(json.RawMessage) (json.RawMessage, error) {
		return json.Marshal(old)
	}))

	require.NoError(t, f.processor.SyncPersist(ctx, blkhwkdnps2.TeamSabreGameID))
	ib := f.totals(t, blkhwkdnps2.TeamSabreGameID, f.a).Medals["ib"]
	require.NotNil(t, ib, "saved to the page")
	require.Equal(t, f.afterHours.Unix(), ib.Time)
	slot := f.rankSlot(t, blkhwkdnps2.TeamSabreGameID, f.a)

	f.afterHours = f.afterHours.Add(time.Hour)
	require.NoError(t, f.processor.SyncPersist(ctx, blkhwkdnps2.TeamSabreGameID))
	require.Equal(t, ib.Time, f.totals(t, blkhwkdnps2.TeamSabreGameID, f.a).Medals["ib"].Time, "a restart keeps the award date")
	require.Equal(t, slot, f.rankSlot(t, blkhwkdnps2.TeamSabreGameID, f.a))
}

// parseSlot reads the rank slot as the client's parser (0x38a160) does:
// strstr for the key, then strtol past it; medal counts search "<key>\\"
// and skip just that, the others skip one byte more.
func parseSlot(t *testing.T, data string, key string) int {
	t.Helper()
	require.True(t, strings.HasSuffix(data, "\x00"), "the game rejects a slot not ended by NUL")
	i := strings.Index(data, key)
	require.GreaterOrEqual(t, i, 0, key)
	skip := len(key) + 1
	if strings.HasSuffix(key, `\`) {
		skip = len(key)
	}
	rest := data[i+skip:]
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	v, err := strconv.Atoi(rest[:n])
	require.NoError(t, err, key)
	return v
}

func TestRankSlotAsTheGameReadsIt(t *testing.T) {
	tot := blkhwkdnps2.Totals{Rounds: 120, Won: 100, PSPCaptures: 60, FlagsSaved: 80, Connected: 6 * 3600,
		Modes:   map[string]*blkhwkdnps2.Mode{"ttag": {Kills: 400}, "tag": {Kills: 7}},
		Medals:  map[string]*blkhwkdnps2.Medal{"sm": {Level: 2, Time: 11}, "dssm": {Level: 2, Time: 22}, "msm": {Level: 3, Time: 33}},
		Weapons: map[string]*blkhwkdnps2.Weapon{"m16": {Kills: 2600}}}
	data := string(tot.RankSlotData())
	// Keys that contain others must not be found first: tag in ttag, sm in dssm and msm.
	require.Equal(t, 70, parseSlot(t, data, "tag_merit"))
	require.Equal(t, 4000, parseSlot(t, data, "ttag_merit"))
	require.Equal(t, 2, parseSlot(t, data, `sm\`))
	require.Equal(t, 11, parseSlot(t, data, "sm_time"))
	require.Equal(t, 22, parseSlot(t, data, "dssm_time"))
	require.Equal(t, 33, parseSlot(t, data, "msm_time"))
	require.Equal(t, tot.Rank(), parseSlot(t, data, `overallrank\`))
	require.Equal(t, 11, tot.Rank(), "merit 10*(2600 + 5*100 + 2*60 + 80) = 33000: rank index 11, shown as 12")
}

func TestLeaderboard(t *testing.T) {
	ctx := context.Background()
	f := setup(t)
	const ts = "/blkhwkdntsps2/bhdts_score2.asp?version=1&region=0"
	require.Equal(t, "BHDTSScore|", f.get(t, ts+"&sortcol=53&offset=0&numrows=50"), "an empty leaderboard is the header alone")

	f.snapshot(t, blkhwkdnps2.TeamSabreGameID, f.round(), true)
	_, err := f.processor.ProcessPending(ctx, blkhwkdnps2.TeamSabreGameID)
	require.NoError(t, err)
	a, b, c := fmt.Sprint(f.a), fmt.Sprint(f.b), fmt.Sprint(f.c)

	// Merit, 10 points each: A 6 kills + 3*2 flags captured + 1 saved + 5 for the win; C 2 + 5; B 3 - 2 for a teamkill.
	require.Equal(t, "BHDTSScore|1|1|SynthA|"+a+"|180|^2|2|Pipe_Name_x|"+c+"|70|^3|3|SynthB|"+b+"|10|^",
		f.get(t, ts+"&sortcol=53&offset=0&numrows=50"))
	require.Equal(t, "BHDTSScore|2|2|Pipe_Name_x|"+c+"|70|^", f.get(t, ts+"&sortcol=53&offset=1&numrows=1"))
	require.Equal(t, "BHDTSScore|", f.get(t, ts+"&sortcol=53&offset=3&numrows=50"))
	require.Equal(t, "BHDTSScore|1|1|SynthA|"+a+"|2|^2|2|SynthB|"+b+"|1|^3|3|Pipe_Name_x|"+c+"|1|^",
		f.get(t, ts+"&sortcol=54&offset=0&numrows=50"), "rank indexes (the game shows them plus one); ties by profile ID")

	// Own position and friends: &p= lists, absolute positions.
	require.Equal(t, "BHDTSScore|3|3|SynthB|"+b+"|10|^", f.get(t, ts+"&sortcol=53&p="+b))
	require.Equal(t, "BHDTSScore|2|2|Pipe_Name_x|"+c+"|70|^3|3|SynthB|"+b+"|10|^", f.get(t, ts+"&sortcol=53&p="+b+"&p="+c))
	require.Equal(t, "BHDTSScore|", f.get(t, ts+"&sortcol=53&p=999999"))

	// Shots per kill: ascending, players without kills left out; A and B tie at 16.667.
	require.Equal(t, "BHDTSScore|1|1|Pipe_Name_x|"+c+"|2|^2|2|SynthA|"+a+"|16.667|^3|3|SynthB|"+b+"|16.667|^",
		f.get(t, ts+"&sortcol=11&offset=0&numrows=50&sortorder=asc&ignorezero=1"))
	// Time connected (seconds) and a weapon's accuracy (percent).
	require.Equal(t, "BHDTSScore|1|1|SynthA|"+a+"|600|^2|2|SynthB|"+b+"|600|^3|3|Pipe_Name_x|"+c+"|300|^",
		f.get(t, ts+"&sortcol=0&offset=0&numrows=50"))
	require.Equal(t, "BHDTSScore|1|1|SynthA|"+a+"|40|^2|2|SynthB|"+b+"|20|^",
		f.get(t, ts+"&sortcol=7&offset=0&numrows=50&weapon=m16&ignorezero=1"))
	require.Equal(t, "BHDTSScore|1|1|Pipe_Name_x|"+c+"|2|^",
		f.get(t, ts+"&sortcol=14&offset=0&numrows=50&weapon=m24&ignorezero=1"), "headshots")
	require.Equal(t, "BHDTSScore|", f.get(t, ts+"&sortcol=60&offset=0&numrows=50&ignorezero=1"), "bomb stats are never sent")
	require.Equal(t, "BHDTSScore|", f.get(t, ts+"&sortcol=65&offset=0&numrows=50"))

	// The base game keeps its own totals and header.
	const bhd = "/blkhwkdnps2/bhd_score2.asp?version=1&region=0"
	require.Equal(t, "BHDScore|", f.get(t, bhd+"&sortcol=53&offset=0&numrows=50"))
	f.snapshot(t, blkhwkdnps2.GameID, map[string]string{"pid_0": a, "t1time_0": "120", "m16_k_0": "4"}, true)
	_, err = f.processor.ProcessPending(ctx, blkhwkdnps2.GameID)
	require.NoError(t, err)
	require.Equal(t, "BHDScore|1|1|SynthA|"+a+"|40|^", f.get(t, bhd+"&sortcol=53&offset=0&numrows=50"))
	require.Equal(t, "BHDScore|1|1|SynthA|"+a+"|2|^", f.get(t, bhd+"&sortcol=7&offset=0&numrows=50&ignorezero=1"), "kills per minute")
	require.Equal(t, "BHDScore|", f.get(t, bhd+"&sortcol=55&offset=0&numrows=50"), "the base game has 55 columns")

	require.Equal(t, http.StatusNotFound, webtest.Do(t, http.MethodGet, f.url+"/blkhwkdnps2/other.asp", "").Status)
}

func TestParseSnapshotFromGamedata(t *testing.T) {
	// The host's snapshot as \updgame\ gamedata: \x01 for backslashes, an
	// empty player_<n>, keys of zero-valued stats left out.
	data := gstats.KeyMap("\x01statsver\x011\x01gametype\x01TKOTH\x01score_t0\x014\x01pid_0\x0142\x01auth_0\x01ab\x01player_0\x01" +
		"\x01t1time_0\x01300\x01flag_s_0\x012\x01zone_t_0\x0190\x01zone_k_0\x011\x01frgg_k_0\x013\x01frgg_t_0\x0110\x01numplayers\x011")
	r, ok := snapstats.ParseRound(storage.GameSnapshot{Updates: []storage.GameSnapshotUpdate{{Data: data, Completed: true}}})
	require.True(t, ok)
	require.Equal(t, map[string]string{"statsver": "1", "gametype": "TKOTH", "score_t0": "4", "numplayers": "1"}, r.Game)
	require.Len(t, r.Players, 1)
	require.Equal(t, int64(42), r.Players[0].ProfileID)
	require.Equal(t, blkhwkdnps2.Totals{Rounds: 1, Lost: 1, Connected: 300, FlagsSaved: 2,
		ZoneTime: 90, ZoneKills: 1, Weapons: map[string]*blkhwkdnps2.Weapon{"frgg": {Kills: 3, Time: 10}},
		Modes: map[string]*blkhwkdnps2.Mode{"tkoth": {Rounds: 1, Kills: 3, FlagsSaved: 2, ZoneKills: 1}}},
		blkhwkdnps2.RoundTotals(r, r.Players[0]))
}

func TestLeaderboardRoute(t *testing.T) {
	f := setup(t)
	mux := web.NewMux(nil, web.DefaultRoutes(web.Handlers{GameStats: f.handler.(web.Prefixed)})...)
	for _, host := range []string{"gamestats.gamespy.com", "blkhwkdntsps2.gamestats.gamespy.com"} {
		req := httptest.NewRequest(http.MethodGet, "http://gamestats.gamespy.com/blkhwkdntsps2/bhdts_score2.asp?version=1&region=0&sortcol=53&offset=0&numrows=50", nil)
		req.Host = host
		req.Header.Set("User-Agent", "GameSpyHTTP/1.0")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, host)
		require.Equal(t, "BHDTSScore|", rec.Body.String(), host)
	}
}

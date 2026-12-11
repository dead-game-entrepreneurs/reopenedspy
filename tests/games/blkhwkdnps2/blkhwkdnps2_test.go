package blkhwkdnps2_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/blkhwkdnps2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gstats"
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
	processor  *blkhwkdnps2.Processor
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
	f.processor = blkhwkdnps2.NewProcessor(nil, blkhwkdnps2.ProcessorDeps{Snapshots: f.store, Pages: f.store, Profiles: f.store},
		blkhwkdnps2.ProcessorOptions{Now: func() time.Time { return f.afterHours }})
	pages := map[string]http.Handler{}
	for _, site := range blkhwkdnps2.Sites {
		pages[site.Path] = blkhwkdnps2.NewLeaderboard(nil, f.store, site)
	}
	f.handler = gamestats.New(servicetest.Runtime(t, "web", nil), f.store, gamestats.Options{Pages: pages})
	f.url = webtest.Serve(t, f.handler)
	return f
}

// snapshot stores a snapshot of game with one update (gstats KeyMap output).
func (f *fixture) snapshot(t *testing.T, game int, data map[string]string, done bool) {
	ctx := context.Background()
	id, err := f.store.CreateGameSnapshot(ctx, game, int(f.a), "192.0.2.10:3658")
	require.NoError(t, err)
	require.NoError(t, f.store.AppendGameSnapshot(ctx, id, storage.GameSnapshotUpdate{ProfileID: int(f.a), GameID: game, Data: data, Completed: done}))
}

// round is a synthetic ranked team round as the host's snapshot sends it
// (keys with a zero value are left out, as the game does).
func (f *fixture) round() map[string]string {
	return map[string]string{
		"statsver": "1", "gamever": "1.02", "dedicated": "0", "maxplayers": "16", "gametype": "1", "mapname": "synth",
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

	page, err := f.store.PlayerProgress(ctx, blkhwkdnps2.TeamSabreGameID, f.a, blkhwkdnps2.PageKey)
	require.NoError(t, err)
	var got blkhwkdnps2.Totals
	require.NoError(t, json.Unmarshal(page.Data, &got))
	require.Equal(t, blkhwkdnps2.Totals{Rounds: 1, Won: 1, Connected: 600, Spawns: [4]int{3}, Alive: [4]float64{300},
		FlagsCaptured: 2, FlagsSaved: 1, Weapons: map[string]*blkhwkdnps2.Weapon{
			"m16": {Kills: 5, Deaths: 2, Headshots: 1, Fired: 100, Hits: 40, Time: 300}, "knf": {Kills: 1}}}, got)
	require.Equal(t, 18, got.Merit())
	require.Zero(t, got.Rank())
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

	// Merit: A 6 kills + 3*2 flags captured + 1 saved + 5 for the win; C 2 + 5; B 3 - 2 for a teamkill.
	require.Equal(t, "BHDTSScore|1|1|SynthA|"+a+"|18|^2|2|Pipe_Name_x|"+c+"|7|^3|3|SynthB|"+b+"|1|^",
		f.get(t, ts+"&sortcol=53&offset=0&numrows=50"))
	require.Equal(t, "BHDTSScore|2|2|Pipe_Name_x|"+c+"|7|^", f.get(t, ts+"&sortcol=53&offset=1&numrows=1"))
	require.Equal(t, "BHDTSScore|", f.get(t, ts+"&sortcol=53&offset=3&numrows=50"))
	require.Equal(t, "BHDTSScore|1|1|SynthA|"+a+"|0|^2|2|SynthB|"+b+"|0|^3|3|Pipe_Name_x|"+c+"|0|^",
		f.get(t, ts+"&sortcol=54&offset=0&numrows=50"), "rank indexes (the game shows them plus one); ties by profile ID")

	// Own position and friends: &p= lists, absolute positions.
	require.Equal(t, "BHDTSScore|3|3|SynthB|"+b+"|1|^", f.get(t, ts+"&sortcol=53&p="+b))
	require.Equal(t, "BHDTSScore|2|2|Pipe_Name_x|"+c+"|7|^3|3|SynthB|"+b+"|1|^", f.get(t, ts+"&sortcol=53&p="+b+"&p="+c))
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
	require.Equal(t, "BHDScore|1|1|SynthA|"+a+"|4|^", f.get(t, bhd+"&sortcol=53&offset=0&numrows=50"))
	require.Equal(t, "BHDScore|1|1|SynthA|"+a+"|2|^", f.get(t, bhd+"&sortcol=7&offset=0&numrows=50&ignorezero=1"), "kills per minute")
	require.Equal(t, "BHDScore|", f.get(t, bhd+"&sortcol=55&offset=0&numrows=50"), "the base game has 55 columns")

	require.Equal(t, http.StatusNotFound, webtest.Do(t, http.MethodGet, f.url+"/blkhwkdnps2/other.asp", "").Status)
}

func TestParseSnapshotFromGamedata(t *testing.T) {
	// The host's snapshot as \updgame\ gamedata: \x01 for backslashes, an
	// empty player_<n>, keys of zero-valued stats left out.
	data := gstats.KeyMap("\x01statsver\x011\x01gametype\x013\x01score_t0\x014\x01pid_0\x0142\x01auth_0\x01ab\x01player_0\x01" +
		"\x01t1time_0\x01300\x01flag_s_0\x012\x01zone_t_0\x0190\x01zone_k_0\x011\x01frgg_k_0\x013\x01frgg_t_0\x0110\x01numplayers\x011")
	rounds := blkhwkdnps2.ParseSnapshot(data)
	require.Len(t, rounds, 1)
	require.Equal(t, blkhwkdnps2.Round{ProfileID: 42, Totals: blkhwkdnps2.Totals{Rounds: 1, Lost: 1, Connected: 300, FlagsSaved: 2,
		ZoneTime: 90, ZoneKills: 1, Weapons: map[string]*blkhwkdnps2.Weapon{"frgg": {Kills: 3, Time: 10}}}}, rounds[0])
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

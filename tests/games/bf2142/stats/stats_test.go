package stats_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/bf2142/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/jsvalue"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/service/web/webtest"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

type snapshots struct {
	pending   []stats.Snapshot
	processed []string
}

func (s *snapshots) PendingSnapshots(ctx context.Context, gameID, limit int) ([]stats.Snapshot, error) {
	var out []stats.Snapshot
	for _, p := range s.pending {
		if p.GameID == gameID && len(out) < limit {
			out = append(out, p)
		}
	}
	s.pending = nil
	return out, nil
}

func (s *snapshots) MarkSnapshotProcessed(ctx context.Context, id string) error {
	s.processed = append(s.processed, id)
	return nil
}

// round is a synthetic two-player snapshot.
func round(score string) map[string]string {
	return map[string]string{
		"gm": "1", "win": "2", "mapend": "1797012000.5", "mapname": "synth_map", "hostname": "Synth Server",
		"pid_0": "11", "nick_0": "Synth", "t_0": "2", "gsco_0": score, "klls_0": "4", "dths_0": "2", "tac_0": "30", "cs_0": "5",
		"ttp_0": "600", "toth_0": "10", "tots_0": "40", "tt_0": "600", "vkls-12_0": "3", "vdths-12_0": "1", "wbf-3_0": "8", "wbh-3_0": "2",
		"pid_1": "12", "nick_1": "Other", "t_1": "1", "gsco_1": "5", "tots_1": "0", "tt_1": "0",
		"unknownkey_0": "1",
	}
}

func page(t *testing.T, store storage.Sake, pid int64, key string) *jsvalue.Object {
	p, err := store.PlayerProgress(context.Background(), stats.GameID, pid, key)
	require.NoError(t, err, key)
	v, err := jsvalue.Decode(p.Data)
	require.NoError(t, err)
	o, _ := v.(*jsvalue.Object)
	return o
}

func num(o *jsvalue.Object, k string) any { v, _ := o.Get(k); return v }

func TestProcessor(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemory()
	snaps := &snapshots{pending: []stats.Snapshot{{ID: "s1", GameID: stats.GameID, Updates: []stats.SnapshotUpdate{{Complete: true, Data: round("20")}}}}}
	p := stats.NewProcessor(servicetest.Logger(), stats.ProcessorDeps{Snapshots: snaps, Pages: store}, stats.ProcessorOptions{})
	n, err := p.ProcessPending(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, []string{"s1"}, snaps.processed)

	info := page(t, store, 11, stats.BasePage)
	end := time.Unix(1797012000, 0).UTC()
	day := float64(time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC).Unix())
	for k, want := range map[string]any{
		"gsco": 20.0, "klls": 4.0, "vkls-12": 3.0, "pid": 11.0, "nick": "Synth", "bp-1": 1.0, "ent-1": 0.0,
		"win": 1.0, "attp-1": 1.0, "csgpm-1": 30.0, "ctgpm-1": 5.0, "kgpm-1": 1.0, "bksgpm-1": 20.0, "brs": 20.0,
		"acdt": day, "lgdt": day, "kdr": 2.0, "ovaccu": 0.25, "vkdr-12": 3.0, "waccu-3": 0.25, "wlr": 0.0, "wkdr-3": 0.0, "wdths-3": 0.0,
	} {
		require.Equal(t, want, num(info, k), k)
	}
	_, hasLos := info.Get("los")
	require.False(t, hasLos)
	other := page(t, store, 12, stats.BasePage)
	require.Equal(t, 1.0, num(other, "los"))
	require.Equal(t, 1.0, num(other, "attp-0"))

	base := page(t, store, 11, stats.BasePage+"_base")
	require.Equal(t, "cpt", base.Keys()[0], "pages keep player_info's key order (increments first)")
	_, hasVeh := base.Get("vkls-12")
	require.False(t, hasVeh)
	veh := page(t, store, 11, stats.BasePage+"_veh")
	require.Equal(t, 3.0, num(veh, "vkls-12"))
	require.Equal(t, 3.0, num(veh, "vkdr-12"))

	// A second round the same day: totals add up and the progress entry is replaced.
	snaps.pending = []stats.Snapshot{{ID: "s2", GameID: stats.GameID, Updates: []stats.SnapshotUpdate{{Complete: true, Data: round("10")}}}}
	_, err = p.ProcessPending(ctx)
	require.NoError(t, err)
	info = page(t, store, 11, stats.BasePage)
	require.Equal(t, 30.0, num(info, "gsco"))
	require.Equal(t, 20.0, num(info, "brs"), "best round score keeps the maximum")
	require.Equal(t, 2.0, num(info, "win"))
	prog, err := store.PlayerProgress(ctx, stats.GameID, 11, "player_progress_score")
	require.NoError(t, err)
	require.JSONEq(t, `[{"score":30,"date":`+jsvalue.Number(day)+`}]`, string(prog.Data))
	prog, err = store.PlayerProgress(ctx, stats.GameID, 11, "player_progress_wl")
	require.NoError(t, err)
	require.JSONEq(t, `[{"wins":2,"date":`+jsvalue.Number(day)+`}]`, string(prog.Data))
}

func TestBody(t *testing.T) {
	body := stats.Body([]any{
		[]any{jsvalue.NewObject("asof", "1700000000", "pid", 11.0)},
		[]any{jsvalue.NewObject("a", "x"), jsvalue.NewObject("a", 0.5, "b", "é")},
		[]any{jsvalue.NewObject("award", nil, "level", nil)},
		[]any{},
	})
	require.Equal(t, "O\nH\tasof\tpid\t\nD\t1700000000\t11\t\nH\ta\tb\t\nD\tx\t0\t\nD\t0.5\té\t\nH\taward\tlevel\t\n$\t44\t$", body)
	require.Equal(t, "", stats.Body([]any{[]any{}}))
}

type profiles map[int64]stats.Profile

func (p profiles) ProfileByID(ctx context.Context, id int64) (stats.Profile, bool, error) {
	v, ok := p[id]
	return v, ok, nil
}

func (p profiles) SearchProfiles(ctx context.Context, sub string, ns, pc, limit int) ([]stats.Profile, error) {
	var out []stats.Profile
	for _, id := range []int64{11, 12} {
		if strings.Contains(p[id].UniqueNick, sub) {
			out = append(out, p[id])
		}
	}
	return out, nil
}

func authFor(pid uint32) string {
	block := make([]byte, 16)
	binary.LittleEndian.PutUint32(block[8:], pid)
	return url.QueryEscape(stats.EncryptAuth(block))
}

func TestStella(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemory()
	rt := servicetest.Runtime(t, "web", nil)
	rt.Now = func() time.Time { return time.Unix(1797012000, 0) }
	prof := profiles{11: {ID: 11, UserID: 21, UniqueNick: "Synth"}, 12: {ID: 12, UserID: 22, UniqueNick: "Other", CountryCode: "DE"}}
	site := stats.NewStella(rt, stats.StellaDeps{Profiles: prof, Sessions: webtest.Sessions{"0123456789abcdef01234567": {11, 21}}, Store: store}, stats.StellaOptions{})
	u := webtest.Serve(t, site)
	get := func(path string) string {
		res := webtest.Do(t, http.MethodGet, u+path, "")
		require.Equal(t, http.StatusOK, res.Status)
		return res.Body
	}
	put := func(pid int64, key, data string) {
		require.NoError(t, store.PutPlayerProgress(ctx, storage.PlayerProgressPage{GameID: stats.GameID, ProfileID: pid, PageKey: key, Data: json.RawMessage(data)}))
	}
	auth := authFor(11)

	require.Equal(t, "E\t404\n$\t4\t$\n", get("/nothing.aspx"))
	require.Equal(t, "", get("/"))
	require.Equal(t, "E\t999\n$\t4\t$\n", get("/getrankinfo.aspx"), "no profile without auth")
	require.Equal(t, "E\t999\n$\t4\t$\n", get("/getrankinfo.aspx?auth=abc"))
	require.Equal(t, "O\nH\tasof\tpid\tnick\t\nD\t1797012000\t11\tSynth\t\nH\tresult\t\nD\tOK\t\n$\t41\t$", get("/getrankinfo.aspx?auth="+auth))

	require.Equal(t, "E\t104\n$\t4\t$\n", get("/getplayerinfo.aspx?auth="+auth), "no data")
	put(11, "player_info", `{"pid":11,"nick":"Synth","subaccount":"Sub","gsco":20}`)
	body := get("/getplayerinfo.aspx?auth=" + auth)
	require.True(t, strings.HasPrefix(body, "O\nH\tasof\tcb\t\nD\t1797012000\tclient\t\nH\tnick\tsubaccount\tpid\tgsco\t\nD\tSynth\tSub\t11\t20\t\nH\tUnlockID\t\nD\t115\t\n"), body)

	put(11, "player_progress_score", `[{"score":30,"date":1797033600}]`)
	require.Equal(t, "O\nH\tasof\tpid\t\nD\t1797012000\t11\t\nH\tscore\tdate\t\nD\t30\t1797033600\t\n$\t45\t$", get("/getplayerprogress.aspx?mode=score&auth="+auth))
	require.Equal(t, "E\t104\n$\t4\t$\n", get("/getplayerprogress.aspx?mode=ttp&auth="+auth))

	require.NoError(t, store.PutLeaderboard(ctx, storage.Leaderboard{GameID: stats.GameID, BaseKey: "overallscore",
		Data: json.RawMessage(`[{"pid":12,"nick":"Other","score":50},{"pid":11,"nick":"Synth","score":20},{"pid":13,"nick":"Third","score":1}]`)}))
	body = get("/getleaderboard.aspx?type=overallscore&pos=2&after=1&auth=" + auth)
	require.True(t, strings.HasPrefix(body, "O\nH\tsize\tasof\t\nD\t3\t1797012000\t\nH\tpid\tnick\tscore\t\nD\t11\tSynth\t20\t\nH\tpid\tnick\tscore\t\nD\t11\tSynth\t20\t\n$"), body)
	body = get("/getleaderboard.aspx?type=overallscore&buddiesFilter=12,13&auth=" + auth)
	require.Contains(t, body, "H\tsize\tasof\t\nD\t2\t")
	require.Contains(t, body, "D\t12\tOther\t50\t\nD\t13\tThird\t1\t\n")
	body = get("/getleaderboard.aspx?type=kills&auth=" + auth)
	require.Contains(t, body, "H\tpid\tnick\tplayerrank\tcountrycode\trank\tVet\t\nD\t11\tSynth\t0\tUS\t0\t0\t\n", "a player off the board")

	require.Equal(t, "", get("/getbackendinfo.aspx?auth="+auth), "no settings document")
	require.NoError(t, store.PutLeaderboard(ctx, storage.Leaderboard{GameID: stats.GameID, BaseKey: "settings",
		Data: json.RawMessage(`[{"scores":[{"rank":1,"minScore":40}],"awards":[{"awardKey":"100_1","rules":["1,2,3,4"]}]}]`)}))
	body = get("/getbackendinfo.aspx?auth=" + auth)
	require.Contains(t, body, "D\tswiffHost.setLatestGameVersion 1.10.112"+".0\nrankSettings.setRank 1 40\nrankSettings.save\nrankSettings.setRank 1 40\nrankSettings.save\nawards.setData 100_1 \"1,2,3,4\"\n\t\n")

	require.Contains(t, get("/clearranknotification.aspx?auth="+auth), "D\tOK\t")
	require.Equal(t, "0", num(page(t, store, 11, "player_info"), "rnkcg"))

	body = get("/validateplayer.aspx?auth=" + authFor(11) + "&gsa=0123456789abcdef01234567&pid=11&SoldierNick=Synth")
	require.Contains(t, body, "D\t11\tSynth\t11\t1797012000\t\nH\tresult\t\nD\tOk\t")
	body = get("/validateplayer.aspx?auth=" + authFor(11) + "&pid=11&SoldierNick=AVeryLongSoldierNickname")
	require.Contains(t, body, "D\t0\tINVALID AVeryLongSoldie\t11\t1797012000\t\nH\tresult\t\nD\tInvalidAuthProfileID\t")
	require.Equal(t, "E\t104\n$\t4\t$\n", get("/validateplayer.aspx?auth="+authFor(11)+"&gsa=ffffffffffffffffffffffff&pid=11&SoldierNick=Synth"))

	body = get("/playersearch.aspx?nick=Oth&auth=" + auth)
	require.Contains(t, body, "H\tsearchpattern\t\nD\t*\t\nH\tpid\tnick\t\nD\t12\tOther\t\n")
	require.Contains(t, get("/getunlocksinfo.aspx"), "O\nH\tasof\tpid\tnick\t\nH\tAvCred\t", "an undefined first value (asof) drops the row")
	require.Equal(t, "<?xml version=\"1.0\"?>\n<newsticker><newsitem><p>This is a newsticker line</p></newsitem></newsticker>", get("/BF2142ticker/English.xml"))
	require.Contains(t, get("/getawardsinfo.aspx?auth="+auth), "H\taward\tlevel\twhen\tfirst\t\n$")
}

package gamestats_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gamestats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/service/web/webtest"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

func TestTHPS(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemory()
	url := webtest.Serve(t, gamestats.New(servicetest.Runtime(t, "web", nil), store, gamestats.Options{}))
	res := webtest.Do(t, http.MethodGet, url+"/thug/hs_at.txt", "")
	require.Equal(t, http.StatusOK, res.Status)
	require.Empty(t, res.Body, "no document yet")

	doc := `{"high_scores_alltime":{"School":[{"score":1000,"rating":5,"nick":"Synth"},{"score":900,"nick":"Other"}],"Mall":[]},` +
		`"high_scores_recent":{"Mall":[{"score":1.5,"rating":2,"nick":"Synth"}]}}`
	require.NoError(t, store.PutLeaderboard(ctx, storage.Leaderboard{GameID: 706, Data: json.RawMessage(doc), Modified: time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC)}))
	res = webtest.Do(t, http.MethodGet, url+"/thug/hs_at.txt", "")
	require.Equal(t, "Level:School\n1000:5:Synth\n900:undefined:Other\nLevel:Mall\n", res.Body)
	res = webtest.Do(t, http.MethodGet, url+"/thug/hs_mo.txt", "")
	require.Equal(t, "0/9/2026\nLevel:Mall\n1.5:2:Synth\n", res.Body, "months count from zero as in JavaScript")
	res = webtest.Do(t, http.MethodGet, url+"/thug/bc_at.txt", "")
	require.Equal(t, http.StatusInternalServerError, res.Status)

	for pid, data := range map[int64]string{11: `{"rating":10,"highscore":500,"last_name":"Synth"}`, 12: `{"rating":20,"highscore":700,"last_name":"Other"}`, 13: `{}`} {
		require.NoError(t, store.PutPlayerProgress(ctx, storage.PlayerProgressPage{GameID: 706, ProfileID: pid, PageKey: "stats", Data: json.RawMessage(data)}))
	}
	res = webtest.Do(t, http.MethodGet, url+"/thug/ratings.txt", "")
	require.Equal(t, "700:20:Other\n500:10:Synth\nundefined:undefined:undefined\n", res.Body)
	require.Equal(t, http.StatusNotFound, webtest.Do(t, http.MethodGet, url+"/thug/other.txt", "").Status)
}

func TestMK(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemory()
	rt := servicetest.Runtime(t, "web", nil)
	rt.Now = func() time.Time { return time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC) }
	url := webtest.Serve(t, gamestats.New(rt, store, gamestats.Options{}))
	doc := `{"HOFStats":{"tagName":"HOF_STATS","rootAttributes":{"date":1,"version":"r10"},"pages":[` +
		`{"page_type":2,"game_type":0,"columns":["Versus Top Leader","name","wins"],"sorts":[null,"1"],"entries":[{"name":"Synth & Co","wins":3}]}]}}`
	require.NoError(t, store.PutLeaderboard(ctx, storage.Leaderboard{GameID: 986, Data: json.RawMessage(doc)}))
	res := webtest.Do(t, http.MethodGet, url+"/mkdeceptionps2/GetHOFStats.asp", "")
	require.Equal(t, "<?xml version=\"1.0\"?>\n"+`<HOF_STATS date="1" version="r10"><STATS page_type="2" game_type="0" column_0="Versus Top Leader" `+
		`column_1="name" column_2="wins"><SORTS column_1="1"/><ENTRY column_1="Synth &amp; Co" column_2="3"/></STATS></HOF_STATS>`, res.Body)
	res = webtest.Do(t, http.MethodGet, url+"/mkarmps2/GetServerInfo.asp", "")
	require.Equal(t, "<?xml version=\"1.0\"?>\n"+`<SERVER_INFO time_month="11" time_day="10" time_year="126" online_eligible_age="13" voice_eligible_age="13"/>`, res.Body)
	res = webtest.Do(t, http.MethodGet, url+"/mkarmps2/news/news.html", "")
	require.Equal(t, gamestats.DefaultNewsIndex, res.Body)
	res = webtest.Do(t, http.MethodGet, url+"/mkarmps2/GetOnlineStats.asp", "")
	require.Equal(t, http.StatusInternalServerError, res.Status)
}

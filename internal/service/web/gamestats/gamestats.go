// Package gamestats serves the stats text and XML files of Tony Hawk's and
// Mortal Kombat titles, ported from OpenSpy os-gamestats-web, and games' own pages.
package gamestats

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/jsvalue"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Store is the storage the site reads (storage.Sake satisfies it).
type Store interface {
	Leaderboard(ctx context.Context, gameID int, baseKey string) (storage.Leaderboard, error)
	PlayerProgressPages(ctx context.Context, gameID int, pageKey string) ([]storage.PlayerProgressPage, error)
}

// THPSSite serves Prefix{hs_at,bc_at,hs_mo,bc_mo,ratings}.txt for a game.
type THPSSite struct {
	Prefix       string
	GameID       int
	RatingsLimit int
}

// MKSite serves /Prefix/Get*.asp and news for a game.
type MKSite struct {
	Prefix string
	GameID int
}

// Upstream's site table (Main.js); the Armageddon prefixes used the
// Deception game ID there ("UPDATE LATER").
var (
	UpstreamTHPS = []THPSSite{
		{"thug/", 706, 20}, {"thug2/", 917, 20}, {"thps7ps2/web/thaw_", 1128, 20},
		{"thugpc/", 1005, 20}, {"thug2pc/", 1003, 20}, {"thawpc/web/thaw_", 1307, 20},
	}
	UpstreamMK = []MKSite{
		{"mkdeceptionps2", 986}, {"mkarmps2", 986}, {"mkdeceppalps2", 986}, {"mkarmpalps2", 986},
	}
)

// DefaultNewsIndex is the MK news index (upstream's).
const DefaultNewsIndex = `<NEWS articles="1"><ARTICLE subject="test" date="10/04/04" file="news_file_1.txt"/></NEWS>`

// Options configure the site.
type Options struct {
	// THPS and MK default to UpstreamTHPS and UpstreamMK when both are nil.
	THPS []THPSSite
	MK   []MKSite
	// NewsIndex and NewsFile are the MK news (news.html, news_file_1.txt).
	NewsIndex, NewsFile string
	// Pages are games' own GET pages by exact path (internal/games).
	Pages map[string]http.Handler
}

// Service is the stats site handler; it implements web.Prefixed.
type Service struct {
	rt     *service.Runtime
	store  Store
	opts   Options
	routes map[string]http.HandlerFunc
}

// New returns the site.
func New(rt *service.Runtime, store Store, opts Options) *Service {
	if opts.THPS == nil && opts.MK == nil {
		opts.THPS, opts.MK = UpstreamTHPS, UpstreamMK
	}
	if opts.NewsIndex == "" {
		opts.NewsIndex = DefaultNewsIndex
	}
	if opts.NewsFile == "" {
		opts.NewsFile = "Welcome to online play!"
	}
	s := &Service{rt: rt, store: store, opts: opts, routes: map[string]http.HandlerFunc{}}
	for _, site := range opts.THPS {
		p := "/" + site.Prefix
		s.routes[p+"hs_at.txt"] = s.levelStats(site, "high_scores_alltime", false)
		s.routes[p+"bc_at.txt"] = s.levelStats(site, "best_combos_alltime", false)
		s.routes[p+"hs_mo.txt"] = s.levelStats(site, "high_scores_recent", true)
		s.routes[p+"bc_mo.txt"] = s.levelStats(site, "best_combos_recent", true)
		s.routes[p+"ratings.txt"] = s.topRatings(site)
	}
	for _, site := range opts.MK {
		p := "/" + site.Prefix + "/"
		s.routes[p+"GetHOFStats.asp"] = s.mkStats(site, "HOFStats")
		s.routes[p+"GetOnlineStats.asp"] = s.mkStats(site, "OnlineStats")
		s.routes[p+"GetServerInfo.asp"] = s.serverInfo
		s.routes[p+"GetPlayerStats.asp"] = s.playerStats
		s.routes[p+"news/news.html"] = s.text(opts.NewsIndex)
		s.routes[p+"news/news_file_1.txt"] = s.text(opts.NewsFile)
	}
	for path, h := range opts.Pages {
		s.routes[path] = h.ServeHTTP
	}
	return s
}

// Prefixes are the paths the site owns on the shared hosts.
func (s *Service) Prefixes() []string {
	var out []string
	for _, site := range s.opts.THPS {
		out = append(out, "/"+site.Prefix)
	}
	for _, site := range s.opts.MK {
		out = append(out, "/"+site.Prefix+"/")
	}
	for path := range s.opts.Pages {
		out = append(out, path)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := s.routes[r.URL.Path]
	if h == nil || r.Method != http.MethodGet {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.rt.Log.Debug("gamestats request", "ip", web.ClientIP(r), "path", r.URL.Path)
	h(w, r)
}

func (s *Service) text(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(body))
	}
}

func (s *Service) fail(w http.ResponseWriter, r *http.Request, err error) {
	s.rt.Log.Warn("gamestats request failed", "ip", web.ClientIP(r), "path", r.URL.Path, "err", err.Error())
	w.WriteHeader(http.StatusInternalServerError)
}

var errShape = errors.New("gamestats: unexpected leaderboard shape")

func (s *Service) document(ctx context.Context, gameID int) (*jsvalue.Object, time.Time, error) {
	lb, err := s.store.Leaderboard(ctx, gameID, "")
	if err != nil {
		return nil, time.Time{}, err
	}
	data, err := jsvalue.DecodeObject(lb.Data)
	if err != nil {
		return nil, time.Time{}, err
	}
	return data, lb.Modified, nil
}

// levelStats prints "Level:<name>" and score:rating:nick lines (THPSLeaderboards.js).
func (s *Service) levelStats(site THPSSite, entry string, withDate bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, modified, err := s.document(r.Context(), site.GameID)
		if errors.Is(err, storage.ErrNotFound) {
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		levels, ok := jsvalue.Get(data, entry).(*jsvalue.Object)
		if !ok {
			s.fail(w, r, errShape)
			return
		}
		var b strings.Builder
		if withDate {
			m := modified.UTC()
			b.WriteString(strconv.Itoa(int(m.Month())-1) + "/" + strconv.Itoa(m.Day()) + "/" + strconv.Itoa(m.Year()) + "\n")
		}
		for _, level := range levels.Keys() {
			players, ok := jsvalue.Get(levels, level).([]any)
			if !ok {
				s.fail(w, r, errShape)
				return
			}
			b.WriteString("Level:" + level + "\n")
			for _, p := range players {
				b.WriteString(jsvalue.String(jsvalue.Get(p, "score")) + ":" + jsvalue.String(jsvalue.Get(p, "rating")) + ":" +
					jsvalue.String(jsvalue.Get(p, "nick")) + "\n")
			}
		}
		w.Write([]byte(b.String()))
	}
}

// topRatings prints highscore:rating:last_name of the best-rated pages.
func (s *Service) topRatings(site THPSSite) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pages, err := s.store.PlayerProgressPages(r.Context(), site.GameID, "")
		if err != nil {
			s.fail(w, r, err)
			return
		}
		docs := make([]*jsvalue.Object, 0, len(pages))
		for _, p := range pages {
			o, err := jsvalue.DecodeObject(p.Data)
			if err != nil || o == nil {
				o = jsvalue.NewObject()
			}
			docs = append(docs, o)
		}
		slices.SortStableFunc(docs, func(a, b *jsvalue.Object) int {
			return -compareBSON(jsvalue.Get(a, "rating"), jsvalue.Get(b, "rating"))
		})
		var out strings.Builder
		for _, d := range docs[:min(site.RatingsLimit, len(docs))] {
			out.WriteString(jsvalue.String(jsvalue.Get(d, "highscore")) + ":" + jsvalue.String(jsvalue.Get(d, "rating")) + ":" +
				jsvalue.String(jsvalue.Get(d, "last_name")) + "\n")
		}
		w.Write([]byte(out.String()))
	}
}

// compareBSON orders values as MongoDB sorts them (type, then value).
func compareBSON(a, b any) int {
	rank := func(v any) int {
		switch v.(type) {
		case nil:
			return 1
		case float64:
			return 2
		case string:
			return 3
		case *jsvalue.Object:
			return 4
		case []any:
			return 5
		case bool:
			return 8
		}
		return 1 // undefined sorts as null
	}
	ra, rb := rank(a), rank(b)
	if ra != rb {
		return ra - rb
	}
	switch x := a.(type) {
	case float64:
		y := b.(float64)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
	case string:
		return strings.Compare(x, b.(string))
	case bool:
		y := b.(bool)
		if x != y {
			if !x {
				return -1
			}
			return 1
		}
	}
	return 0
}

// mkStats writes a stats document (MK_PS2/StatsFormatter.js).
func (s *Service) mkStats(site MKSite, entry string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, _, err := s.document(r.Context(), site.GameID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		stats, ok := jsvalue.Get(data, entry).(*jsvalue.Object)
		if !ok {
			s.fail(w, r, errShape)
			return
		}
		tag, _ := jsvalue.Get(stats, "tagName").(string)
		rootAttrs, _ := jsvalue.Get(stats, "rootAttributes").(*jsvalue.Object)
		pages, _ := jsvalue.Get(stats, "pages").([]any)
		if tag == "" {
			s.fail(w, r, errShape)
			return
		}
		root := &jsvalue.XMLElement{Name: tag}
		for _, k := range rootAttrs.Keys() {
			root.Attr(k, jsvalue.String(jsvalue.Get(rootAttrs, k)))
		}
		for _, pv := range pages {
			page, ok := pv.(*jsvalue.Object)
			if !ok {
				s.fail(w, r, errShape)
				return
			}
			el := root.Add("STATS")
			for _, k := range page.Keys() {
				if k != "entries" && k != "columns" && k != "sorts" {
					el.Attr(k, jsvalue.String(jsvalue.Get(page, k)))
				}
			}
			columns, _ := jsvalue.Get(page, "columns").([]any)
			for i, c := range columns {
				el.Attr("column_"+strconv.Itoa(i), jsvalue.String(c))
			}
			if sorts, ok := jsvalue.Get(page, "sorts").([]any); ok {
				se := el.Add("SORTS")
				for i, c := range sorts {
					if c != nil {
						se.Attr("column_"+strconv.Itoa(i), jsvalue.String(c))
					}
				}
			}
			entries, _ := jsvalue.Get(page, "entries").([]any)
			for _, e := range entries {
				ee := el.Add("ENTRY")
				for j := 1; j < len(columns); j++ {
					ee.Attr("column_"+strconv.Itoa(j), jsvalue.String(jsvalue.Get(e, jsvalue.String(columns[j]))))
				}
			}
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Write([]byte(root.Document()))
	}
}

func dateAttrs(e *jsvalue.XMLElement, now time.Time) {
	e.Attr("time_month", strconv.Itoa(int(now.Month())-1))
	e.Attr("time_day", strconv.Itoa(now.Day()))
	e.Attr("time_year", strconv.Itoa(now.Year()-1900))
}

func (s *Service) serverInfo(w http.ResponseWriter, r *http.Request) {
	root := &jsvalue.XMLElement{Name: "SERVER_INFO"}
	dateAttrs(root, s.rt.Now().UTC())
	root.Attr("online_eligible_age", "13").Attr("voice_eligible_age", "13")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Write([]byte(root.Document()))
}

// playerStats is upstream's fixed stub player (GetPlayerStats.js).
func (s *Service) playerStats(w http.ResponseWriter, r *http.Request) {
	root := &jsvalue.XMLElement{Name: "PLAYER"}
	root.Attr("profile_id", "10000").Attr("profile_last_update", "Oct.2, 2012 11:31pm EST").Attr("player_name", "StubName")
	root.Attr("city", "StubCity").Attr("state", "CA")
	root.Attr("player_dob_month", "1").Attr("player_dob_day", "1").Attr("player_dob_year", "1980")
	dateAttrs(root, s.rt.Now().UTC())
	root.Attr("online_eligible_age", "13").Attr("voice_eligible_age", "13")
	gs := root.Add("GAME_STATS")
	for _, kv := range [][2]string{{"game_type", "0"}, {"rank", "999"}, {"position", "5000"}, {"wins", "0"}, {"losses", "0"},
		{"streak", "-1"}, {"disconnects", "1"}, {"total_games", "1"}, {"best_streak", "1"}} {
		gs.Attr(kv[0], kv[1])
	}
	st := root.Add("STATS").Attr("page_type", "1").Attr("game_type", "1")
	st.Attr("column_0", "First Column").Attr("column_1", "Second Column").Attr("column_3", "Third Column")
	st.Add("ENTRY").Attr("column_0", "First Column").Attr("column_1", "Second Column").Attr("column_3", "Third Column")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Write([]byte(root.Document()))
}

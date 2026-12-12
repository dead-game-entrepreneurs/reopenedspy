package mkarmps2

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/jsvalue"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Prefixes are the games' folders on gamestats.gamespy.com, by game ID.
var Prefixes = map[string]int{"/mkarmps2/": GameID, "/mkarmpalps2/": PALGameID}

// Welcome is served to a game with no stored news.
var Welcome = storage.NewsMessage{
	Published: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
	Body: "WELCOME, KOMBATANT\n" +
		"Mortal Kombat: Armageddon is online again, revived by Dead Game Entrepreneurs.\n\n" +
		"Every finished match counts toward your rank, wins and streak, in Versus Kombat and Motor Kombat. " +
		"Disconnects are counted too.",
}

// Limits read from the client (docs/games/mkarmps2/README.md#stats-site).
const (
	maxNews    = 10  // <NEWS articles="10">
	maxField   = 19  // STATS values and titles are copied into 20-byte fields
	maxRanking = 100 // rows per ranking page
	eligible   = "13"
)

// SiteStore is what the site reads (storage.Store satisfies it).
type SiteStore interface {
	PlayerProgressPages(ctx context.Context, gameID int, pageKey string) ([]storage.PlayerProgressPage, error)
	NewsMessages(ctx context.Context, gameID int) ([]storage.NewsMessage, error)
	NewsMessage(ctx context.Context, gameID int, id int64) (storage.NewsMessage, error)
}

// Site serves both games' folders:
//
//	(the folder itself)                     an empty string table
//	GetServerInfo.asp                       time and age limits
//	GetPlayerStats.asp?profile_id=N         a profile's stats and own ranking rows
//	GetOnlineStats.asp, GetHOFStats.asp     ranking and hall of fame pages
//	/news/news.html (and //news/news.html)  the news index
//	news/msg<id>.txt                        a news body (msg0: Welcome)
type Site struct {
	log   *slog.Logger
	store SiteStore
	now   func() time.Time
}

// NewSite returns the site; now defaults to time.Now.
func NewSite(log *slog.Logger, store SiteStore, now func() time.Time) *Site {
	if log == nil {
		log = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &Site{log: log, store: store, now: now}
}

// PrefixList is Prefixes' keys, for the web route.
func PrefixList() []string {
	out := make([]string, 0, len(Prefixes))
	for p := range Prefixes {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

func (s *Site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	gameID, rest := 0, ""
	for p, id := range Prefixes {
		if after, ok := strings.CutPrefix(r.URL.Path, p); ok {
			gameID, rest = id, after
		}
	}
	if gameID == 0 || r.Method != http.MethodGet {
		notFound(w)
		return
	}
	s.log.Debug("mkarmps2 request", "ip", web.ClientIP(r), "path", r.URL.Path, "game_id", gameID)
	ctx := r.Context()
	var body []byte
	var err error
	ctype := "application/xml; charset=utf-8"
	switch {
	case rest == "":
		// The game's string table: base URL plus LOCAL_INFO string_table, which
		// we leave empty, so the folder itself (README.md#getserverinfoasp).
		body = []byte(localization)
	case strings.EqualFold(rest, "GetServerInfo.asp"):
		body = []byte(s.serverInfo().Document())
	case strings.EqualFold(rest, "GetPlayerStats.asp"):
		var doc *jsvalue.XMLElement
		if doc, err = s.playerStats(ctx, gameID, profileID(r.URL.Query().Get("profile_id"))); err == nil {
			body = []byte(doc.Document())
		}
	case strings.EqualFold(rest, "GetOnlineStats.asp"), strings.EqualFold(rest, "GetHOFStats.asp"):
		var doc *jsvalue.XMLElement
		if doc, err = s.rankings(ctx, gameID, strings.EqualFold(rest, "GetHOFStats.asp")); err == nil {
			body = []byte(doc.Document())
		}
	case rest == "news/news.html" || rest == "/news/news.html":
		var doc *jsvalue.XMLElement
		if doc, err = s.newsIndex(ctx, gameID); err == nil {
			body = []byte(doc.Document())
		}
		ctype = "text/html; charset=iso-8859-1"
	case strings.HasPrefix(rest, "news/msg") && strings.HasSuffix(rest, ".txt"):
		id, convErr := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(rest, "news/msg"), ".txt"), 10, 64)
		if convErr != nil || id < 0 {
			notFound(w)
			return
		}
		body, err = s.newsBody(ctx, gameID, id)
		ctype = "text/plain; charset=iso-8859-1"
	default:
		notFound(w)
		return
	}
	if errors.Is(err, storage.ErrNotFound) {
		notFound(w)
		return
	}
	if err != nil {
		s.log.Error("mkarmps2 request failed", "ip", web.ClientIP(r), "path", r.URL.Path, "game_id", gameID, "err", err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Write(body)
}

// localization is an empty string table: the game reads STRING id/value
// children (0x3cac20) and fails its online login on an error or empty body.
const localization = `<?xml version="1.0"?>` + "\n" + `<STRINGS></STRINGS>`

// notFound answers 404 with no body, as OpenSpy's stub site did.
func notFound(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }

// dateAttrs are the server date as the game reads it: month from 0, year
// minus 1900 (GetServerInfo.js upstream).
func dateAttrs(e *jsvalue.XMLElement, now time.Time) {
	e.Attr("time_month", strconv.Itoa(int(now.Month())-1))
	e.Attr("time_day", strconv.Itoa(now.Day()))
	e.Attr("time_year", strconv.Itoa(now.Year()-1900))
}

// serverInfo has no LOCAL_INFO, so the game's content_directory stays empty
// and it asks for "<prefix>/news/news.html" (a double slash).
func (s *Site) serverInfo() *jsvalue.XMLElement {
	root := &jsvalue.XMLElement{Name: "SERVER_INFO"}
	dateAttrs(root, s.now().UTC())
	root.Attr("online_eligible_age", eligible).Attr("voice_eligible_age", eligible)
	return root
}

// Standing is a profile's place in one game type's ranking.
type Standing struct {
	ProfileID int64
	Name      string
	Mode      Mode
	Place     int // from 1
}

// Rankings orders every profile with a counted match in each game type: most
// wins, then fewest losses, then fewest disconnects, then lowest profile ID.
func Rankings(pages []storage.PlayerProgressPage) (map[int64]Page, [GameTypes][]Standing, error) {
	byID := map[int64]Page{}
	var out [GameTypes][]Standing
	for _, pg := range pages {
		p, err := DecodePage(pg.Data)
		if err != nil {
			return nil, out, err
		}
		byID[pg.ProfileID] = p
		for gt := range GameTypes {
			if p.Modes[gt].Games() > 0 {
				out[gt] = append(out[gt], Standing{ProfileID: pg.ProfileID, Name: p.Name, Mode: p.Modes[gt]})
			}
		}
	}
	for gt := range out {
		slices.SortFunc(out[gt], func(a, b Standing) int {
			return cmp.Or(cmp.Compare(b.Mode.Wins, a.Mode.Wins), cmp.Compare(a.Mode.Losses, b.Mode.Losses),
				cmp.Compare(a.Mode.Disconnects, b.Mode.Disconnects), cmp.Compare(a.ProfileID, b.ProfileID))
		})
		for i := range out[gt] {
			out[gt][i].Place = i + 1
		}
	}
	return byID, out, nil
}

func (s *Site) standings(ctx context.Context, gameID int) (map[int64]Page, [GameTypes][]Standing, error) {
	pages, err := s.store.PlayerProgressPages(ctx, gameID, PageKey)
	if err != nil {
		return nil, [GameTypes][]Standing{}, err
	}
	return Rankings(pages)
}

// clip cuts v to maxField bytes without splitting a UTF-8 character.
func clip(v string) string {
	if len(v) <= maxField {
		return v
	}
	n := maxField
	for n > 0 && !utf8.RuneStart(v[n]) {
		n--
	}
	return v[:n]
}

// streak is how the game itself prints one (0x3d6ec0): "W 3", "L 2", "0".
func streak(n int) string {
	switch {
	case n > 0:
		return "W " + strconv.Itoa(n)
	case n < 0:
		return "L " + strconv.Itoa(-n)
	}
	return "0"
}

var modeNames = [GameTypes]string{"VERSUS KOMBAT", "MOTOR KOMBAT"}

// rankingColumns are a ranking page's headers and one standing's row.
var rankingColumns = []string{"Rank", "Kombatant", "Wins", "Losses", "Streak", "Discon."}

func rankingRow(st Standing) []string {
	return []string{strconv.Itoa(st.Place), st.Name, strconv.Itoa(st.Mode.Wins), strconv.Itoa(st.Mode.Losses),
		streak(st.Mode.Streak), strconv.Itoa(st.Mode.Disconnects)}
}

// statsPage writes one STATS table: column_0 is its title, column_1.. its
// headers, and each ENTRY its values (parser 0x3467d0).
func statsPage(parent *jsvalue.XMLElement, pageType, gameType int, title string, headers []string, rows [][]string) {
	el := parent.Add("STATS").Attr("page_type", strconv.Itoa(pageType)).Attr("game_type", strconv.Itoa(gameType))
	el.Attr("column_0", clip(title))
	for i, h := range headers {
		el.Attr("column_"+strconv.Itoa(i+1), clip(h))
	}
	for _, row := range rows {
		e := el.Add("ENTRY")
		for i, v := range row {
			e.Attr("column_"+strconv.Itoa(i+1), clip(v))
		}
	}
}

// rankings is GetOnlineStats (page type 1, the ladder per game type, to which
// the game appends the player's own row) or GetHOFStats (page type 0 leaders).
func (s *Site) rankings(ctx context.Context, gameID int, hof bool) (*jsvalue.XMLElement, error) {
	_, standings, err := s.standings(ctx, gameID)
	if err != nil {
		return nil, err
	}
	if !hof {
		root := &jsvalue.XMLElement{Name: "OnlineStats"}
		for gt := range GameTypes {
			var rows [][]string
			for _, st := range standings[gt][:min(len(standings[gt]), maxRanking)] {
				rows = append(rows, rankingRow(st))
			}
			statsPage(root, 1, gt, "TOP KOMBATANTS", rankingColumns, rows)
		}
		return root, nil
	}
	root := &jsvalue.XMLElement{Name: "HOFStats"}
	leaders := func(gt int, title, header string, value func(Mode) int) {
		list := slices.Clone(standings[gt])
		list = slices.DeleteFunc(list, func(st Standing) bool { return value(st.Mode) <= 0 })
		slices.SortStableFunc(list, func(a, b Standing) int { return cmp.Compare(value(b.Mode), value(a.Mode)) })
		var rows [][]string
		for i, st := range list[:min(len(list), maxRanking)] {
			rows = append(rows, []string{strconv.Itoa(i + 1), st.Name, strconv.Itoa(value(st.Mode))})
		}
		statsPage(root, 0, gt, title, []string{"Rank", "Kombatant", header}, rows)
	}
	leaders(Versus, "MOST WINS", "Wins", func(m Mode) int { return m.Wins })
	leaders(Versus, "BEST STREAK", "Streak", func(m Mode) int { return m.BestStreak })
	leaders(Versus, "MOST FATALITIES", "Fatalities", func(m Mode) int { return m.Fatalities })
	leaders(Motor, "MOST RACE WINS", "Wins", func(m Mode) int { return m.Wins })
	leaders(Motor, "BEST RACE STREAK", "Streak", func(m Mode) int { return m.BestStreak })
	return root, nil
}

// GameStatsNames are GAME_STATS' attributes in the order the client reads
// them (table 0x5e6150) and publishes them as lobby keys b_<type>_<i>.
var GameStatsNames = [6]string{"rank", "position", "wins", "losses", "streak", "disconnects"}

// gameStats are a standing's GAME_STATS values, in GameStatsNames order.
func gameStats(st Standing) [6]string {
	m := st.Mode
	return [6]string{strconv.Itoa(st.Place), strconv.Itoa(st.Place), strconv.Itoa(m.Wins), strconv.Itoa(m.Losses),
		strconv.Itoa(m.Streak), strconv.Itoa(m.Disconnects)}
}

// playerStats is GetPlayerStats: the PLAYER the game looks up by its own
// profile_id (0x3caf60), GAME_STATS per game type (rank, position, wins,
// losses, streak, disconnects), and its own ranking row per game type.
// An unranked profile has rank and position -1, which the game shows as N/A.
func (s *Site) playerStats(ctx context.Context, gameID int, pid int64) (*jsvalue.XMLElement, error) {
	pages, standings, err := s.standings(ctx, gameID)
	if err != nil {
		return nil, err
	}
	page := pages[pid]
	root := &jsvalue.XMLElement{Name: "PLAYER"}
	root.Attr("profile_id", strconv.FormatInt(pid, 10))
	updated := ""
	if page.Updated > 0 {
		updated = time.Unix(page.Updated, 0).UTC().Format("Jan.2, 2006 3:04pm") + " UTC"
	}
	root.Attr("profile_last_updated", updated).Attr("player_name", page.Name)
	root.Attr("city", page.City).Attr("state", page.State)
	dob := page.DOB
	if dob[0] < 1 || dob[0] > 12 || dob[1] < 1 || dob[1] > 31 || dob[2] < 1900 {
		dob = [3]int{1, 1, 1980} // upstream's stub date, which the game has accepted
	}
	root.Attr("player_dob_month", strconv.Itoa(dob[0])).Attr("player_dob_day", strconv.Itoa(dob[1])).
		Attr("player_dob_year", strconv.Itoa(dob[2]))
	dateAttrs(root, s.now().UTC())
	root.Attr("online_eligible_age", eligible).Attr("voice_eligible_age", eligible)
	for gt := range GameTypes {
		st := Standing{ProfileID: pid, Name: page.Name, Mode: page.Modes[gt], Place: -1}
		if i := slices.IndexFunc(standings[gt], func(x Standing) bool { return x.ProfileID == pid }); i >= 0 {
			st = standings[gt][i]
		}
		m := st.Mode
		gs := root.Add("GAME_STATS").Attr("game_type", strconv.Itoa(gt))
		for i, v := range gameStats(st) {
			gs.Attr(GameStatsNames[i], v)
		}
		gs.Attr("total_games", strconv.Itoa(m.Games())).Attr("best_streak", strconv.Itoa(m.BestStreak))
		var rows [][]string
		if st.Place > 0 {
			rows = append(rows, rankingRow(st))
		}
		statsPage(root, 1, gt, modeNames[gt], rankingColumns, rows)
	}
	return root, nil
}

func (s *Site) news(ctx context.Context, gameID int) ([]storage.NewsMessage, error) {
	msgs, err := s.store.NewsMessages(ctx, gameID)
	if err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		return []storage.NewsMessage{Welcome}, nil // ID 0
	}
	return msgs[:min(len(msgs), maxNews)], nil
}

// headline is the first line, cut to maxField characters before it becomes
// Latin-1 (one byte each), so clip's UTF-8 rule never sees it.
func headline(body string) string {
	h, _, _ := strings.Cut(body, "\n")
	r := []rune(strings.TrimSpace(h))
	return latin1(string(r[:min(len(r), maxField)]))
}

// newsIndex lists the newest messages. The game finds the index by its
// attribute articles="10" exactly (0x349aa0), whatever the count.
func (s *Site) newsIndex(ctx context.Context, gameID int) (*jsvalue.XMLElement, error) {
	msgs, err := s.news(ctx, gameID)
	if err != nil {
		return nil, err
	}
	root := &jsvalue.XMLElement{Name: "NEWS"}
	root.Attr("articles", strconv.Itoa(maxNews))
	for _, m := range msgs {
		root.Add("ARTICLE").Attr("subject", headline(m.Body)).Attr("date", m.Published.Format("01/02/06")).
			Attr("file", "msg"+strconv.FormatInt(m.ID, 10)+".txt")
	}
	return root, nil
}

func (s *Site) newsBody(ctx context.Context, gameID int, id int64) ([]byte, error) {
	if id == 0 {
		return []byte(latin1(Welcome.Body)), nil
	}
	m, err := s.store.NewsMessage(ctx, gameID, id)
	if err != nil {
		return nil, err
	}
	return []byte(latin1(m.Body)), nil
}

// latin1 is s as 8-bit text, the only kind the game reads; other characters
// become '?'.
func latin1(s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			r = '?'
		}
		b = append(b, byte(r))
	}
	return string(b)
}

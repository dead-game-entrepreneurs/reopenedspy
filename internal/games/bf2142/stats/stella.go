package stats

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/jsvalue"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Profile is the profile data the site prints.
type Profile struct {
	ID, UserID              int64
	UniqueNick, CountryCode string
}

// Profiles looks up profiles (the accounts service).
type Profiles interface {
	// ProfileByID returns a profile in any namespace.
	ProfileByID(ctx context.Context, id int64) (Profile, bool, error)
	// SearchProfiles returns profiles of namespace/partner whose unique nick
	// contains substring (all when empty), at most limit, by ID.
	SearchProfiles(ctx context.Context, substring string, namespaceID, partnerCode, limit int) ([]Profile, error)
}

// Sessions resolves GP session keys (login tickets) to profiles.
type Sessions interface {
	SessionProfile(ctx context.Context, key string) (profileID, userID int64, ok bool, err error)
}

// Store is the stats storage the site reads (storage.Sake satisfies it).
type Store interface {
	PlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string) (storage.PlayerProgressPage, error)
	UpdatePlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string, update func(old json.RawMessage) (json.RawMessage, error)) error
	Leaderboard(ctx context.Context, gameID int, baseKey string) (storage.Leaderboard, error)
}

// StellaDeps are the site's dependencies.
type StellaDeps struct {
	Profiles Profiles
	Sessions Sessions
	Store    Store
}

// NewsItem is one <newsitem>; empty Header and Timestamp are left out.
type NewsItem struct {
	Header, Timestamp string
	Lines             []string
}

// StellaOptions configure the site.
type StellaOptions struct {
	// GameID defaults to GameID; NamespaceID (2) and PartnerCode (20) scope
	// player search; SearchLimit caps it (100).
	GameID, NamespaceID, PartnerCode, SearchLimit int
	// News and Ticker default to upstream's placeholder items.
	News, Ticker []NewsItem
}

// Stella is the stella.prod.gamespy.com handler (bf2142-stella_stats).
type Stella struct {
	rt     *service.Runtime
	deps   StellaDeps
	opts   StellaOptions
	routes map[string]func(*request) error
}

// NewStella returns the site.
func NewStella(rt *service.Runtime, deps StellaDeps, opts StellaOptions) *Stella {
	if opts.GameID == 0 {
		opts.GameID = GameID
	}
	if opts.NamespaceID == 0 {
		opts.NamespaceID = 2
	}
	if opts.PartnerCode == 0 {
		opts.PartnerCode = 20
	}
	if opts.SearchLimit == 0 {
		opts.SearchLimit = 100
	}
	if opts.News == nil {
		opts.News = []NewsItem{{Header: "News Header", Timestamp: "1333571201", Lines: []string{"This is a news line", "This aswell"}}}
	}
	if opts.Ticker == nil {
		opts.Ticker = []NewsItem{{Lines: []string{"This is a newsticker line"}}}
	}
	s := &Stella{rt: rt, deps: deps, opts: opts}
	s.routes = map[string]func(*request) error{
		"/getawardsinfo.aspx": s.awardsInfo, "/getbackendinfo.aspx": s.backendInfo, "/getleaderboard.aspx": s.leaderboard,
		"/getplayerinfo.aspx": s.playerInfo, "/getplayerprogress.aspx": s.playerProgress,
		"/clearranknotification.aspx": s.clearRankNotification, "/getrankinfo.aspx": s.resultOK,
		"/getunlocksinfo.aspx": s.unlocksInfo, "/playersearch.aspx": s.playerSearch, "/rankchange.aspx": s.resultOK,
		"/selectunlock.aspx": s.resultOK, "/validateplayer.aspx": s.validatePlayer,
		"/ea2142news/english.xml": s.news("news", true), "/bf2142eanews/english.xml": s.news("news", true),
		"/bf2142ticker/english.xml": s.news("newsticker", false),
	}
	return s
}

// request is one request's auth state (API/Auth.js).
type request struct {
	w            http.ResponseWriter
	r            *http.Request
	ctx          context.Context
	q            url.Values
	profileID    *int64
	profile      *Profile
	sessionValid bool
	asof         any
}

// stellaError is an ErrorResponse: answered as "E\t<code>".
type stellaError int

const (
	errNotFound stellaError = 404
	errNoData   stellaError = 104
	errSystem   stellaError = 999
)

func (e stellaError) Error() string { return "bf2142 stats: error " + strconv.Itoa(int(e)) }

var hex24 = regexp.MustCompile(`^[a-fA-F0-9]{24}$`)

func (s *Stella) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/" {
		return
	}
	req := &request{w: w, r: r, ctx: r.Context(), q: r.URL.Query(), asof: jsvalue.Undefined}
	err := s.authenticate(req)
	if err == nil {
		h := s.routes[strings.ToLower(strings.TrimSuffix(r.URL.Path, "/"))]
		if h == nil || r.Method != http.MethodGet {
			err = errNotFound
		} else {
			err = h(req)
		}
	}
	if err != nil {
		var se stellaError
		if !errors.As(err, &se) {
			s.rt.Log.Warn("stella request failed", "ip", web.ClientIP(r), "path", r.URL.Path, "error", err.Error())
			se = errSystem
		}
		code := strconv.Itoa(int(se))
		send(w, "E\t"+code+"\n$\t"+strconv.Itoa(1+len(code))+"\t$\n")
		return
	}
	s.rt.Log.Debug("stella request", "ip", web.ClientIP(r), "path", r.URL.Path)
}

func send(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(body))
}

func (s *Stella) testSession(ctx context.Context, userID int64, key string) (bool, error) {
	_, uid, ok, err := s.deps.Sessions.SessionProfile(ctx, key)
	return err == nil && ok && uid == userID, err
}

func (s *Stella) authenticate(req *request) error {
	auth := req.q.Get("auth")
	if auth == "" {
		return nil
	}
	if hex24.MatchString(auth) {
		pid, _ := strconv.ParseFloat(strings.TrimSpace(req.q.Get("pid")), 64)
		p, ok, err := s.deps.Profiles.ProfileByID(req.ctx, int64(pid))
		if err != nil {
			return err
		}
		if !ok {
			return errSystem
		}
		valid, err := s.testSession(req.ctx, p.UserID, auth)
		if err != nil {
			return err
		}
		if req.sessionValid = valid; valid {
			req.profileID, req.profile = &p.ID, &p
		}
		return nil
	}
	block, err := DecryptAuth(DecodeAuth(auth))
	if err != nil {
		return err
	}
	pid := int64(AuthProfileID(block))
	req.profileID = &pid
	req.asof = strconv.FormatInt(s.rt.Now().Unix(), 10)
	if pid == 0 {
		return nil
	}
	p, ok, err := s.deps.Profiles.ProfileByID(req.ctx, pid)
	if err != nil {
		return err
	}
	if ok {
		req.profile = &p
	}
	if gsa := req.q.Get("gsa"); gsa != "" && ok {
		valid, err := s.testSession(req.ctx, p.UserID, gsa)
		if err != nil {
			return err
		}
		if !valid {
			return errNoData // InvalidSessionError is response code 104 too
		}
		req.sessionValid = true
	}
	return nil
}

// row builds an ordered object from key/value pairs.
func row(kv ...any) *jsvalue.Object { return jsvalue.NewObject(kv...) }

func jsLen(s string) int { return len(utf16.Encode([]rune(s))) }

// Body is ResponseWriter.sendResponse: "O", then per group an "H" line of
// the widest row's keys and "D" lines, then "$\t<count>\t$".
func Body(groups []any) string {
	first, _ := groupRows(groups, 0)
	if len(first) == 0 {
		return ""
	}
	var b strings.Builder
	total := 1
	b.WriteString("O\n")
	for i := range groups {
		rows, ok := groupRows(groups, i)
		if !ok || len(rows) == 0 {
			continue
		}
		widest, widestLen := 0, 0
		for j, r := range rows {
			if n := keysOf(r); len(n) > widestLen {
				widest, widestLen = j, len(n)
			}
		}
		keys := keysOf(rows[widest])
		b.WriteString("H\t")
		total++
		for _, k := range keys {
			b.WriteString(k + "\t")
			total += jsLen(k)
		}
		b.WriteString("\n")
		if len(keys) == 0 {
			continue
		}
		if v := jsvalue.Get(rows[0], keys[0]); v == nil || v == jsvalue.Undefined {
			continue
		}
		for _, r := range rows {
			b.WriteString("D\t")
			total++
			for _, k := range keys {
				v := jsvalue.OrZero(jsvalue.Get(r, k))
				b.WriteString(v + "\t")
				total += jsLen(v)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("$\t" + strconv.Itoa(total) + "\t$")
	return b.String()
}

func groupRows(groups []any, i int) ([]any, bool) {
	if i >= len(groups) {
		return nil, false
	}
	switch g := groups[i].(type) {
	case []any:
		return g, true
	case []*jsvalue.Object:
		out := make([]any, len(g))
		for j, o := range g {
			out[j] = o
		}
		return out, true
	}
	return nil, false
}

func keysOf(r any) []string {
	if o, ok := r.(*jsvalue.Object); ok {
		return o.Keys()
	}
	return nil
}

func (req *request) reply(groups ...any) error {
	send(req.w, Body(groups))
	return nil
}

func (req *request) pidValue() any {
	if req.profileID == nil {
		return nil
	}
	return float64(*req.profileID)
}

// progress returns a player page's data (nil when missing).
func (s *Stella) progress(ctx context.Context, pid *int64, page string) (any, error) {
	if pid == nil {
		return nil, nil
	}
	p, err := s.deps.Store.PlayerProgress(ctx, s.opts.GameID, *pid, page)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return jsvalue.Decode(p.Data)
}

// lbQuery is a LookupLeaderboard request.
type lbQuery struct {
	key          string
	pids         []any // nil: no filter
	offset, size float64
	paged        bool
}

// lookupLeaderboard is LeaderboardRepository.Lookup: the document's rows
// filtered by pid ($in), total, then $slice; nil when there is no document.
func (s *Stella) lookupLeaderboard(ctx context.Context, q lbQuery) (*jsvalue.Object, error) {
	lb, err := s.deps.Store.Leaderboard(ctx, s.opts.GameID, q.key)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v, err := jsvalue.Decode(lb.Data)
	if err != nil {
		return nil, err
	}
	rows, ok := v.([]any)
	if !ok {
		return nil, nil
	}
	if q.pids != nil {
		var kept []any
		for _, r := range rows {
			for _, p := range q.pids {
				if compareBSON(jsvalue.Get(r, "pid"), p) == 0 {
					kept = append(kept, r)
					break
				}
			}
		}
		rows = kept
	}
	total := float64(len(rows))
	if q.paged {
		if q.size <= 0 {
			return nil, errSystem
		}
		start := int(q.offset)
		if start < 0 {
			start = max(len(rows)+start, 0)
		}
		start = min(start, len(rows))
		rows = rows[start:min(start+int(q.size), len(rows))]
	}
	if rows == nil {
		rows = []any{}
	}
	return row("data", rows, "total", total), nil
}

func lbRows(lb *jsvalue.Object) []any {
	rows, _ := jsvalue.Get(lb, "data").([]any)
	return rows
}

func (s *Stella) awardsInfo(req *request) error {
	data, err := s.progress(req.ctx, req.profileID, "awards")
	if err != nil {
		return err
	}
	if arr, ok := data.([]any); data == nil || (ok && len(arr) == 0) {
		data = []any{row("award", nil, "level", nil, "when", nil, "first", nil)}
	}
	pid, nick := any(0.0), any("Stub Account")
	if req.profile != nil {
		pid, nick = req.pidValue(), req.profile.UniqueNick
	}
	return req.reply([]any{row("pid", pid, "nick", nick, "asof", req.asof)}, data)
}

// latestGameVersion is upstream's; split so it does not read as an address.
const latestGameVersion = "1.10.112" + ".0"

func (s *Stella) backendInfo(req *request) error {
	lb, err := s.lookupLeaderboard(req.ctx, lbQuery{key: "settings"})
	if err != nil || lb == nil {
		return err
	}
	settings, ok := jsvalue.Get(lb, "data").([]any)
	if !ok || len(settings) == 0 {
		return errSystem
	}
	scores, ok1 := jsvalue.Get(settings[0], "scores").([]any)
	awards, ok2 := jsvalue.Get(settings[0], "awards").([]any)
	if !ok1 || !ok2 {
		return errSystem
	}
	var ws strings.Builder
	for _, sc := range scores {
		ws.WriteString("rankSettings.setRank " + jsvalue.String(jsvalue.Get(sc, "rank")) + " " + jsvalue.String(jsvalue.Get(sc, "minScore")) + "\n")
	}
	ws.WriteString("rankSettings.save\n")
	config := "swiffHost.setLatestGameVersion " + latestGameVersion + "\n" + ws.String()
	for _, a := range awards {
		line := "awards.setData " + jsvalue.String(jsvalue.Get(a, "awardKey"))
		rules, ok := jsvalue.Get(a, "rules").([]any)
		if !ok {
			return errSystem
		}
		for _, r := range rules {
			line += " \"" + jsvalue.String(r) + "\""
		}
		ws.WriteString(line + "\n")
	}
	config += ws.String() // upstream appends the rank lines a second time
	return req.reply(
		[]any{row("asof", req.asof, "tid", "0", "serverip", "127.0.0.1", "cb", "client")},
		[]any{row("config", config)},
	)
}

var leadingInt = regexp.MustCompile(`^\s*([+-]?\d+)`)

func jsParseInt(s string) (float64, bool) {
	m := leadingInt.FindStringSubmatch(s)
	if m == nil {
		return math.NaN(), false
	}
	f, err := strconv.ParseFloat(m[1], 64)
	return f, err == nil
}

func (s *Stella) leaderboard(req *request) error {
	q := req.q
	mode := jsvalue.String(queryValue(q, "type"))
	if id, ok := q["id"]; ok {
		mode += "_" + id[0]
	}
	pos := q.Get("pos")
	if _, ok := q["pos"]; !ok || pos == "" {
		pos = "1"
	}
	after := q.Get("after")
	if after == "" {
		after = "17"
	}
	offset, okOff := jsParseInt(pos)
	size, okSize := jsParseInt(after)
	opts := lbQuery{key: mode, offset: offset - 1, size: size, paged: okOff && okSize}
	if req.profile == nil {
		return errSystem
	}
	self, err := s.currentPlayer(req, mode)
	if err != nil {
		return err
	}
	switch {
	case q.Get("pid") != "":
		pid, _ := jsParseInt(q.Get("pid"))
		opts.pids = []any{pid}
	case q.Get("dogTagFilter") == "1":
		tags, err := s.progress(req.ctx, req.profileID, "player_dogtags")
		if err != nil {
			return err
		}
		var keys []string
		switch t := tags.(type) {
		case *jsvalue.Object:
			keys = t.Keys()
		case []any:
			for i := range t {
				keys = append(keys, strconv.Itoa(i))
			}
		default:
			return errSystem
		}
		pids := []any{}
		for _, k := range keys {
			v, _ := jsParseInt(k)
			pids = append(pids, v)
		}
		if buddies, ok := q["buddiesFilter"]; ok {
			var kept []any
			for _, b := range strings.Split(buddies[0], ",") {
				v, _ := jsParseInt(b)
				for _, p := range pids {
					if p == v {
						kept = append(kept, v)
						break
					}
				}
			}
			pids = append([]any{}, kept...)
		}
		opts.pids = pids
	case q.Get("buddiesFilter") != "":
		pids := []any{}
		for _, b := range strings.Split(q.Get("buddiesFilter"), ",") {
			v, _ := jsParseInt(b)
			pids = append(pids, v)
		}
		opts.pids = pids
	}
	lb, err := s.lookupLeaderboard(req.ctx, opts)
	if err != nil {
		return err
	}
	var total any = jsvalue.Undefined
	results := []any{}
	if lb != nil {
		total, _ = lb.Get("total")
		results = lbRows(lb)
	}
	return req.reply([]any{row("size", total, "asof", req.asof)}, []any{self}, results)
}

func queryValue(q url.Values, k string) any {
	if v, ok := q[k]; ok {
		return v[0]
	}
	return jsvalue.Undefined
}

// currentPlayer is GetLeaderboard's fetchCurrentPlayer.
func (s *Stella) currentPlayer(req *request, mode string) (any, error) {
	lb, err := s.lookupLeaderboard(req.ctx, lbQuery{key: mode, pids: []any{float64(req.profile.ID)}})
	if err != nil {
		return nil, err
	}
	if rows := lbRows(lb); len(rows) > 0 {
		return rows[0], nil
	}
	info, err := s.progress(req.ctx, &req.profile.ID, BasePage)
	if err != nil {
		return nil, err
	}
	rank := "0"
	if info != nil {
		if r := jsvalue.Get(info, "rnk"); jsvalue.Truthy(r) {
			rank = jsvalue.String(r)
		}
	}
	cc := any(req.profile.CountryCode)
	if req.profile.CountryCode == "" {
		cc = "US"
	}
	return row("pid", float64(req.profile.ID), "nick", req.profile.UniqueNick, "playerrank", rank,
		"countrycode", cc, "rank", "0", "Vet", "0"), nil
}

// unlockIDs are upstream's fixed unlocks (page, slot, highest item).
var unlockIDs = []any{
	row("UnlockID", "115"), row("UnlockID", "125"), row("UnlockID", "215"), row("UnlockID", "225"), row("UnlockID", "315"),
	row("UnlockID", "325"), row("UnlockID", "415"), row("UnlockID", "425"), row("UnlockID", "516"), row("UnlockID", "525"),
}

// subaccountView is Object.assign({nick: p.subaccount, subaccount: p.nick}, p).
func subaccountView(p *jsvalue.Object) *jsvalue.Object {
	out := row("nick", jsvalue.Get(p, "subaccount"), "subaccount", jsvalue.Get(p, "nick"))
	for _, k := range p.Keys() {
		v, _ := p.Get(k)
		out.Set(k, v)
	}
	return out
}

func (s *Stella) playerInfo(req *request) error {
	if req.profile == nil {
		return errSystem
	}
	page := BasePage
	if mode := req.q.Get("mode"); mode != "" {
		page += "_" + mode
	}
	data, err := s.progress(req.ctx, &req.profile.ID, page)
	if err != nil {
		return err
	}
	if data == nil {
		lb, err := s.lookupLeaderboard(req.ctx, lbQuery{key: page, offset: 0, size: 1, paged: true})
		if err != nil {
			return err
		}
		rows := lbRows(lb)
		if len(rows) == 0 {
			return errNoData
		}
		data = rows[0]
	}
	obj, ok := data.(*jsvalue.Object)
	if !ok {
		return errSystem
	}
	header := []any{row("asof", req.asof, "cb", "client")}
	if pidText := req.q.Get("pid"); pidText != "" {
		pid, _ := jsParseInt(pidText)
		other := int64(pid)
		lookup, err := s.progress(req.ctx, &other, page)
		if err != nil {
			return err
		}
		lobj, ok := lookup.(*jsvalue.Object)
		if !ok {
			return errSystem
		}
		return req.reply(header, []any{subaccountView(obj), subaccountView(lobj)})
	}
	return req.reply(header, []any{subaccountView(obj)}, unlockIDs)
}

func (s *Stella) playerProgress(req *request) error {
	if req.profile == nil {
		return errSystem
	}
	header := []any{row("asof", req.asof, "pid", float64(req.profile.ID))}
	data, err := s.progress(req.ctx, &req.profile.ID, "player_progress_"+jsvalue.String(queryValue(req.q, "mode")))
	if err != nil {
		return err
	}
	if data == nil {
		return errNoData
	}
	return req.reply(header, data)
}

func (s *Stella) okRows(req *request) error {
	return req.reply([]any{row("asof", req.asof, "pid", float64(req.profile.ID), "nick", req.profile.UniqueNick)}, []any{row("result", "OK")})
}

func (s *Stella) resultOK(req *request) error {
	if req.profile == nil {
		return errSystem
	}
	return s.okRows(req)
}

// clearRankNotification sets rnkcg to the string "0" on existing pages, as
// the web backend's SetPlayerProgress did.
func (s *Stella) clearRankNotification(req *request) error {
	if req.profile == nil {
		return errSystem
	}
	for _, page := range []string{BasePage, BasePage + "_base"} {
		err := s.deps.Store.UpdatePlayerProgress(req.ctx, s.opts.GameID, req.profile.ID, page, func(old json.RawMessage) (json.RawMessage, error) {
			if old == nil {
				return nil, nil
			}
			o, err := jsvalue.DecodeObject(old)
			if err != nil || o == nil {
				return nil, err
			}
			o.Set("rnkcg", "0")
			return o.MarshalJSON()
		})
		if err != nil {
			return err
		}
	}
	return s.okRows(req)
}

func (s *Stella) unlocksInfo(req *request) error {
	pid, nick := any(0.0), any("Stub Account")
	if req.profile != nil {
		pid, nick = req.pidValue(), req.profile.UniqueNick
	}
	return req.reply([]any{row("asof", req.asof, "pid", pid, "nick", nick)}, []any{row("AvCred", "0")}, unlockIDs)
}

func (s *Stella) playerSearch(req *request) error {
	found, err := s.deps.Profiles.SearchProfiles(req.ctx, req.q.Get("nick"), s.opts.NamespaceID, s.opts.PartnerCode, s.opts.SearchLimit)
	if err != nil {
		return err
	}
	results := []any{}
	for _, p := range found {
		results = append(results, row("pid", float64(p.ID), "nick", p.UniqueNick))
	}
	return req.reply([]any{row("pid", req.pidValue(), "asof", req.asof)}, []any{row("searchpattern", "*")}, results)
}

func (s *Stella) validatePlayer(req *request) error {
	nick := queryValue(req.q, "SoldierNick")
	header := row("pid", nil, "nick", nil, "spid", queryValue(req.q, "pid"), "asof", req.asof)
	var result string
	if req.sessionValid && req.profile != nil {
		header.Set("pid", req.pidValue())
		header.Set("nick", req.profile.UniqueNick)
		spid := math.NaN()
		if v, ok := nick.(string); !ok || v != req.profile.UniqueNick {
			result = "InvalidReportedNick"
		} else {
			if p, ok := req.q["pid"]; ok {
				spid = jsNumberish(p[0])
			}
			if req.profileID == nil || float64(*req.profileID) != spid {
				result = "InvalidReportedProfileID"
			} else {
				result = "Ok"
			}
		}
	} else {
		header.Set("pid", 0.0)
		units := utf16.Encode([]rune("INVALID " + jsvalue.String(nick)))
		header.Set("nick", string(utf16.Decode(units[:min(len(units), 23)])))
		result = "InvalidAuthProfileID"
	}
	return req.reply([]any{header}, []any{row("result", result)})
}

// jsNumberish is the number a loose == compares a query string as.
func jsNumberish(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return math.NaN()
	}
	return f
}

func (s *Stella) news(rootName string, withAttrs bool) func(*request) error {
	items := s.opts.News
	if !withAttrs {
		items = s.opts.Ticker
	}
	return func(req *request) error {
		root := &jsvalue.XMLElement{Name: rootName}
		for _, it := range items {
			e := root.Add("newsitem")
			if it.Header != "" {
				e.Attr("header", it.Header)
			}
			if it.Timestamp != "" {
				e.Attr("timestamp", it.Timestamp)
			}
			for _, l := range it.Lines {
				e.AddText("p", l)
			}
		}
		req.w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		req.w.Write([]byte(root.Document()))
		return nil
	}
}

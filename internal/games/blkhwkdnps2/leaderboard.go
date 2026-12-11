package blkhwkdnps2

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Store is what the leaderboard reads (storage.Store satisfies it).
type Store interface {
	PlayerProgressPages(ctx context.Context, gameID int, pageKey string) ([]storage.PlayerProgressPage, error)
	ProfileByID(ctx context.Context, id int64) (storage.Profile, error)
}

// MaxRows bounds a page; the client keeps 50 rows.
const MaxRows = 50

func ratio(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	return a / b
}

// perMinute is x per minute of seconds.
func perMinute(x, seconds float64) float64 { return ratio(x*60, seconds) }

type column func(t *Totals, all Weapon) float64

func classColumns(c int) []column {
	return []column{
		func(t *Totals, _ Weapon) float64 { return float64(t.Spawns[c]) },
		func(t *Totals, _ Weapon) float64 { return t.Alive[c] },
		func(t *Totals, _ Weapon) float64 { return ratio(t.Alive[c], float64(t.Spawns[c])) },
	}
}

func spawns(t *Totals) (n int, alive float64) {
	for i := range t.Spawns {
		n += t.Spawns[i]
		alive += t.Alive[i]
	}
	return n, alive
}

// overall are sort columns 0-54; Team Sabre's 55-64 (renegade and bomb
// stats) are not in its snapshots and read 0.
var overall = slices.Concat([]column{
	func(t *Totals, _ Weapon) float64 { return t.Connected },
	func(t *Totals, _ Weapon) float64 { n, _ := spawns(t); return float64(n) },
	func(t *Totals, _ Weapon) float64 { _, a := spawns(t); return a },
	func(t *Totals, _ Weapon) float64 { n, a := spawns(t); return ratio(a, float64(n)) },
	func(_ *Totals, w Weapon) float64 { return float64(w.Kills) },
	func(_ *Totals, w Weapon) float64 { return float64(w.Deaths) },
	func(_ *Totals, w Weapon) float64 { return ratio(float64(w.Kills), float64(w.Deaths)) },
	func(t *Totals, w Weapon) float64 { return perMinute(float64(w.Kills), t.Connected) },
	func(t *Totals, w Weapon) float64 { return perMinute(float64(w.Deaths), t.Connected) },
	func(_ *Totals, w Weapon) float64 { return float64(w.Fired) },
	func(_ *Totals, w Weapon) float64 { return float64(w.Hits) },
	func(_ *Totals, w Weapon) float64 { return ratio(float64(w.Fired), float64(w.Kills)) },
	func(_ *Totals, w Weapon) float64 { return 100 * ratio(float64(w.Hits), float64(w.Fired)) },
	func(t *Totals, _ Weapon) float64 { return float64(t.Suicides) },
	func(t *Totals, _ Weapon) float64 { return perMinute(float64(t.Suicides), t.Connected) },
	func(t *Totals, _ Weapon) float64 { return float64(t.Rounds) },
	func(t *Totals, _ Weapon) float64 { return float64(t.Teamkills) },
	func(t *Totals, _ Weapon) float64 { return perMinute(float64(t.Teamkills), t.Connected) },
}, classColumns(0), classColumns(1), classColumns(2), classColumns(3), []column{
	func(t *Totals, _ Weapon) float64 { return float64(t.PSPCaptures) },
	func(t *Totals, _ Weapon) float64 { return float64(t.PSPAttempts) },
	func(t *Totals, _ Weapon) float64 { return 100 * ratio(float64(t.PSPCaptures), float64(t.PSPAttempts)) },
	func(t *Totals, _ Weapon) float64 { return perMinute(float64(t.PSPCaptures), t.Connected) },
	func(t *Totals, _ Weapon) float64 { return float64(t.FlagsGrabbed) },
	func(t *Totals, _ Weapon) float64 { return float64(t.FlagsCaptured) },
	func(t *Totals, _ Weapon) float64 { return perMinute(float64(t.FlagsCaptured), t.Connected) },
	func(t *Totals, _ Weapon) float64 {
		return 100 * ratio(float64(t.FlagsCaptured), float64(t.FlagsGrabbed))
	},
	func(t *Totals, _ Weapon) float64 { return float64(t.FlagsSaved) },
	func(t *Totals, _ Weapon) float64 { return perMinute(float64(t.FlagsSaved), t.Connected) },
	func(t *Totals, _ Weapon) float64 { return t.ZoneTime },
	func(t *Totals, _ Weapon) float64 { return perMinute(t.ZoneTime, t.Connected) },
	func(t *Totals, _ Weapon) float64 { return float64(t.ZoneKills) },
	func(t *Totals, _ Weapon) float64 { return perMinute(float64(t.ZoneKills), t.Connected) },
	func(t *Totals, _ Weapon) float64 { return ratio(float64(t.ZoneKills), float64(t.ZoneDeaths)) },
	func(t *Totals, _ Weapon) float64 { return float64(t.ZoneDeaths) },
	func(t *Totals, _ Weapon) float64 { return perMinute(float64(t.ZoneDeaths), t.Connected) },
	func(t *Totals, _ Weapon) float64 { return float64(t.MedicSaves) },
	func(t *Totals, _ Weapon) float64 { return t.MedicHeals },
	func(_ *Totals, w Weapon) float64 { return float64(w.Headshots) },
	func(t *Totals, _ Weapon) float64 { return float64(t.Won) },
	func(t *Totals, _ Weapon) float64 { return float64(t.Lost) },
	func(t *Totals, _ Weapon) float64 { return ratio(float64(t.Won), float64(t.Lost)) },
	func(t *Totals, _ Weapon) float64 { return float64(t.Merit()) },
	func(t *Totals, _ Weapon) float64 { return float64(t.Rank()) },
})

// weaponColumn is sort column c (0-14) of weapon w; all sums every weapon.
func weaponColumn(c int, w, all Weapon) float64 {
	k, d, f, h, t := float64(w.Kills), float64(w.Deaths), float64(w.Fired), float64(w.Hits), w.Time
	switch c {
	case 0:
		return k
	case 1:
		return d
	case 2:
		return ratio(k, d)
	case 3:
		return perMinute(k, t)
	case 4:
		return t
	case 5:
		return f
	case 6:
		return h
	case 7:
		return 100 * ratio(h, f)
	case 8:
		return perMinute(h, t)
	case 9:
		return perMinute(f, t)
	case 10:
		return ratio(f, k)
	case 11:
		return perMinute(d, t)
	case 12:
		return ratio(t, all.Time)
	case 13:
		return ratio(k, float64(all.Kills))
	}
	return float64(w.Headshots)
}

// WeaponColumns is the number of weapon sort columns.
const WeaponColumns = 15

// Leaderboard serves a site's score2.asp.
type Leaderboard struct {
	log   *slog.Logger
	store Store
	site  Site
}

// NewLeaderboard returns the page of site.
func NewLeaderboard(log *slog.Logger, store Store, site Site) *Leaderboard {
	if log == nil {
		log = slog.Default()
	}
	return &Leaderboard{log: log, store: store, site: site}
}

type entry struct {
	pid   int64
	value float64
}

func (l *Leaderboard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := l.Body(r.Context(), r.URL.Query())
	if err != nil {
		l.log.Warn("leaderboard failed", "path", r.URL.Path, "err", err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte(body))
}

func intParam(q map[string][]string, name string, def int) int {
	v, ok := q[name]
	if !ok || len(v) == 0 {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v[0]))
	if err != nil {
		return def
	}
	return n
}

// Body answers one request: the header token, then a row per player
// (docs/games/blkhwkdnps2/leaderboards.md#response).
func (l *Leaderboard) Body(ctx context.Context, q map[string][]string) (string, error) {
	out := l.site.Header + "|"
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	sortcol, err := strconv.Atoi(strings.TrimSpace(get("sortcol")))
	weapon := get("weapon")
	if err != nil || sortcol < 0 || (weapon == "" && sortcol >= l.site.Columns) || (weapon != "" && sortcol >= WeaponColumns) {
		return out, nil
	}
	pages, err := l.store.PlayerProgressPages(ctx, l.site.GameID, PageKey)
	if err != nil {
		return "", err
	}
	entries := make([]entry, 0, len(pages))
	for _, p := range pages {
		var t Totals
		if err := json.Unmarshal(p.Data, &t); err != nil {
			l.log.Warn("bad stats page", "profileid", p.ProfileID, "err", err.Error())
			continue
		}
		all := t.weaponSum()
		var v float64
		switch {
		case weapon != "":
			if wt := t.Weapons[weapon]; wt != nil {
				v = weaponColumn(sortcol, *wt, all)
			}
		case sortcol < len(overall):
			v = overall[sortcol](&t, all)
		}
		v = math.Round(v*1000) / 1000
		if v == 0 && get("ignorezero") == "1" {
			continue
		}
		entries = append(entries, entry{p.ProfileID, v})
	}
	asc := get("sortorder") == "asc"
	slices.SortFunc(entries, func(a, b entry) int {
		c := cmp.Compare(b.value, a.value)
		if asc {
			c = -c
		}
		return cmp.Or(c, cmp.Compare(a.pid, b.pid))
	})
	var rows []int // indexes into entries
	if pids := q["p"]; len(pids) > 0 {
		want := map[int64]bool{}
		for _, s := range pids {
			if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
				want[n] = true
			}
		}
		for i, e := range entries {
			if want[e.pid] && len(rows) < MaxRows {
				rows = append(rows, i)
			}
		}
	} else {
		offset := max(intParam(q, "offset", 0), 0)
		n := min(max(intParam(q, "numrows", MaxRows), 0), MaxRows)
		for i := offset; i < len(entries) && i < offset+n; i++ {
			rows = append(rows, i)
		}
	}
	var b strings.Builder
	b.WriteString(out)
	for _, i := range rows {
		e := entries[i]
		name, err := l.name(ctx, e.pid)
		if err != nil {
			return "", err
		}
		pos := strconv.Itoa(i + 1)
		b.WriteString(pos + "|" + pos + "|" + name + "|" + strconv.FormatInt(e.pid, 10) + "|" +
			strconv.FormatFloat(e.value, 'f', -1, 64) + "|^")
	}
	return b.String(), nil
}

// name is the profile's unique nick (else nick) without the reply's separators.
func (l *Leaderboard) name(ctx context.Context, pid int64) (string, error) {
	p, err := l.store.ProfileByID(ctx, pid)
	if errors.Is(err, storage.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	name := cmp.Or(p.Uniquenick, p.Nick)
	return strings.NewReplacer("|", "_", "^", "_", "\x00", "").Replace(name), nil
}

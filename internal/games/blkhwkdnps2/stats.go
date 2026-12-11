package blkhwkdnps2

import (
	"strconv"
	"strings"
)

// Totals are a profile's summed round stats, stored as its stats page.
type Totals struct {
	Rounds    int     `json:"rounds"`
	Won       int     `json:"won"`
	Lost      int     `json:"lost"`
	Connected float64 `json:"connected"` // t0time + t1time, seconds
	Suicides  int     `json:"suicides"`
	Teamkills int     `json:"tks"`
	// Spawns and Alive are per class: medic, assault (cqb), gunner, sniper.
	Spawns        [4]int             `json:"spawns"`
	Alive         [4]float64         `json:"alive"`
	PSPCaptures   int                `json:"psp_c"`
	PSPAttempts   int                `json:"psp_a"`
	FlagsGrabbed  int                `json:"flag_g"`
	FlagsCaptured int                `json:"flag_c"`
	FlagsSaved    int                `json:"flag_s"`
	ZoneTime      float64            `json:"zone_t"`
	ZoneKills     int                `json:"zone_k"`
	ZoneDeaths    int                `json:"zone_d"`
	MedicSaves    int                `json:"msaves"`
	MedicHeals    float64            `json:"mheals"`
	Weapons       map[string]*Weapon `json:"weapons,omitempty"`
}

// Weapon is the per-weapon part of Totals (snapshot keys <weapon>_k/d/s/f/h/t).
type Weapon struct {
	Kills     int     `json:"k"`
	Deaths    int     `json:"d"`
	Headshots int     `json:"s"`
	Fired     int     `json:"f"`
	Hits      int     `json:"h"`
	Time      float64 `json:"t"`
}

// Round is one player's stats from a snapshot.
type Round struct {
	ProfileID int64
	Totals
}

// playerInt are the per-player counters; anything else ending in _k, _d,
// _s, _f, _h or _t is a weapon stat.
var playerInt = map[string]func(t *Totals) *int{
	"suicides": func(t *Totals) *int { return &t.Suicides },
	"tks":      func(t *Totals) *int { return &t.Teamkills },
	"med_sp":   func(t *Totals) *int { return &t.Spawns[0] },
	"cqb_sp":   func(t *Totals) *int { return &t.Spawns[1] },
	"gun_sp":   func(t *Totals) *int { return &t.Spawns[2] },
	"sni_sp":   func(t *Totals) *int { return &t.Spawns[3] },
	"psp_c":    func(t *Totals) *int { return &t.PSPCaptures },
	"psp_a":    func(t *Totals) *int { return &t.PSPAttempts },
	"flag_g":   func(t *Totals) *int { return &t.FlagsGrabbed },
	"flag_c":   func(t *Totals) *int { return &t.FlagsCaptured },
	"flag_s":   func(t *Totals) *int { return &t.FlagsSaved },
	"zone_k":   func(t *Totals) *int { return &t.ZoneKills },
	"zone_d":   func(t *Totals) *int { return &t.ZoneDeaths },
	"msaves":   func(t *Totals) *int { return &t.MedicSaves },
}

var playerFloat = map[string]func(t *Totals) *float64{
	"med_tm": func(t *Totals) *float64 { return &t.Alive[0] },
	"cqb_tm": func(t *Totals) *float64 { return &t.Alive[1] },
	"gun_tm": func(t *Totals) *float64 { return &t.Alive[2] },
	"sni_tm": func(t *Totals) *float64 { return &t.Alive[3] },
	"zone_t": func(t *Totals) *float64 { return &t.ZoneTime },
	"mheals": func(t *Totals) *float64 { return &t.MedicHeals },
}

// number reads a snapshot value; the game writes integers, and missing,
// malformed or negative values count as 0.
func number(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v < 0 || v != v || v > 1e12 {
		return 0
	}
	return v
}

// ParseSnapshot reads one completed snapshot update: players are keyed
// <key>_<n> and identified by pid_<n>; those without a positive pid are left out.
func ParseSnapshot(data map[string]string) []Round {
	players := map[int]map[string]string{}
	for k, v := range data {
		i := strings.LastIndexByte(k, '_')
		if i <= 0 {
			continue
		}
		n, err := strconv.Atoi(k[i+1:])
		if err != nil || n < 0 || n > 255 {
			continue
		}
		if players[n] == nil {
			players[n] = map[string]string{}
		}
		players[n][k[:i]] = v
	}
	score0, score1 := number(data["score_t0"]), number(data["score_t1"])
	var out []Round
	for _, keys := range players {
		pid, err := strconv.ParseInt(strings.TrimSpace(keys["pid"]), 10, 64)
		if err != nil || pid <= 0 || pid > 1<<31-1 {
			continue
		}
		r := Round{ProfileID: pid}
		t := &r.Totals
		t.Rounds = 1
		t0, t1 := number(keys["t0time"]), number(keys["t1time"])
		t.Connected = t0 + t1
		if score0 != score1 && t0 != t1 {
			if (t0 > t1) == (score0 > score1) {
				t.Won = 1
			} else {
				t.Lost = 1
			}
		}
		for key, v := range keys {
			if f, ok := playerInt[key]; ok {
				*f(t) = int(number(v))
				continue
			}
			if f, ok := playerFloat[key]; ok {
				*f(t) = number(v)
				continue
			}
			weapon, stat, ok := strings.Cut(key, "_")
			if !ok || weapon == "" || len(stat) != 1 || !strings.Contains("kdsfht", stat) {
				continue
			}
			if t.Weapons == nil {
				t.Weapons = map[string]*Weapon{}
			}
			w := t.Weapons[weapon]
			if w == nil {
				w = &Weapon{}
				t.Weapons[weapon] = w
			}
			n := number(v)
			switch stat {
			case "k":
				w.Kills = int(n)
			case "d":
				w.Deaths = int(n)
			case "s":
				w.Headshots = int(n)
			case "f":
				w.Fired = int(n)
			case "h":
				w.Hits = int(n)
			case "t":
				w.Time = n
			}
		}
		out = append(out, r)
	}
	return out
}

// Add sums o into t.
func (t *Totals) Add(o Totals) {
	t.Rounds += o.Rounds
	t.Won += o.Won
	t.Lost += o.Lost
	t.Connected += o.Connected
	t.Suicides += o.Suicides
	t.Teamkills += o.Teamkills
	for i := range t.Spawns {
		t.Spawns[i] += o.Spawns[i]
		t.Alive[i] += o.Alive[i]
	}
	t.PSPCaptures += o.PSPCaptures
	t.PSPAttempts += o.PSPAttempts
	t.FlagsGrabbed += o.FlagsGrabbed
	t.FlagsCaptured += o.FlagsCaptured
	t.FlagsSaved += o.FlagsSaved
	t.ZoneTime += o.ZoneTime
	t.ZoneKills += o.ZoneKills
	t.ZoneDeaths += o.ZoneDeaths
	t.MedicSaves += o.MedicSaves
	t.MedicHeals += o.MedicHeals
	for name, w := range o.Weapons {
		if t.Weapons == nil {
			t.Weapons = map[string]*Weapon{}
		}
		mine := t.Weapons[name]
		if mine == nil {
			mine = &Weapon{}
			t.Weapons[name] = mine
		}
		mine.Kills += w.Kills
		mine.Deaths += w.Deaths
		mine.Headshots += w.Headshots
		mine.Fired += w.Fired
		mine.Hits += w.Hits
		mine.Time += w.Time
	}
}

// weaponSum adds every weapon's stats.
func (t *Totals) weaponSum() Weapon {
	var s Weapon
	for _, w := range t.Weapons {
		s.Kills += w.Kills
		s.Deaths += w.Deaths
		s.Headshots += w.Headshots
		s.Fired += w.Fired
		s.Hits += w.Hits
		s.Time += w.Time
	}
	return s
}

// Merit is the server's merit score; the game never sends one
// (docs/games/blkhwkdnps2/leaderboards.md#merit-and-rank).
func (t *Totals) Merit() int {
	m := t.weaponSum().Kills + 3*t.FlagsCaptured + t.FlagsSaved + 2*t.PSPCaptures + t.MedicSaves +
		t.ZoneKills + 5*t.Won - 2*t.Teamkills - t.Suicides
	return max(m, 0)
}

// RankMerit is the merit each rank needs, from Recruit (0) to General (19).
var RankMerit = [20]int{0, 25, 75, 150, 250, 400, 600, 850, 1150, 1500,
	2000, 2600, 3300, 4100, 5000, 6000, 7500, 9500, 12000, 15000}

// Rank is the rank index of the profile's merit (the game shows it plus one).
func (t *Totals) Rank() int {
	m, r := t.Merit(), 0
	for i, need := range RankMerit {
		if m >= need {
			r = i
		}
	}
	return r
}

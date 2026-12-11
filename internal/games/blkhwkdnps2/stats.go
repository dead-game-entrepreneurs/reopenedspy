package blkhwkdnps2

import (
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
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
	// Modes are the merit counters per game type ("tdm", ...), Medals the
	// levels awarded so far (docs/games/blkhwkdnps2/leaderboards.md#rank-slot).
	Modes  map[string]*Mode  `json:"modes,omitempty"`
	Medals map[string]*Medal `json:"medals,omitempty"`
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

// RoundTotals reads one player's round: keys are the snapshot's "<key>_<n>"
// without the suffix (docs/games/blkhwkdnps2/leaderboards.md#data-source).
func RoundTotals(r snapstats.Round, p snapstats.Player) Totals {
	number := snapstats.Number
	keys := p.Keys
	var t Totals
	t.Rounds = 1
	t0, t1 := number(keys["t0time"]), number(keys["t1time"])
	t.Connected = t0 + t1
	score0, score1 := number(r.Game["score_t0"]), number(r.Game["score_t1"])
	if score0 != score1 && t0 != t1 {
		if (t0 > t1) == (score0 > score1) {
			t.Won = 1
		} else {
			t.Lost = 1
		}
	}
	for key, v := range keys {
		if f, ok := playerInt[key]; ok {
			*f(&t) = int(number(v))
			continue
		}
		if f, ok := playerFloat[key]; ok {
			*f(&t) = number(v)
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
	if mode := strings.ToLower(strings.TrimSpace(r.Game["gametype"])); modeSlot(mode) {
		t.Modes = map[string]*Mode{mode: t.mode()}
	}
	return t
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
	for name, m := range o.Modes {
		if t.Modes == nil {
			t.Modes = map[string]*Mode{}
		}
		if t.Modes[name] == nil {
			t.Modes[name] = &Mode{}
		}
		t.Modes[name].add(*m)
	}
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
func (t *Totals) Merit() int { return t.mode().Merit() }

// RankMerit is the merit each rank needs, from Recruit (0) to General (19):
// the Xbox version's points ladder, extended one step (leaderboards.md#merit-and-rank).
var RankMerit = [20]int{0, 1, 101, 351, 851, 1751, 3001, 5751, 9401, 14551,
	21701, 31351, 44001, 61201, 83801, 114001, 153001, 205001, 270001, 355001}

// MeritScale is the points one kill is worth, sizing merit to that ladder.
const MeritScale = 10

// Rank is the rank index of the profile's merit (the game shows it plus one).
func (t *Totals) Rank() int { return rankOf(t.Merit()) }

func rankOf(merit int) int {
	r := 0
	for i, need := range RankMerit {
		if merit >= need {
			r = i
		}
	}
	return r
}

// Mode holds the counters merit is computed from, for one game type.
type Mode struct {
	Rounds        int `json:"rounds"`
	Won           int `json:"won"`
	Kills         int `json:"kills"`
	Teamkills     int `json:"tks"`
	Suicides      int `json:"suicides"`
	FlagsCaptured int `json:"flag_c"`
	FlagsSaved    int `json:"flag_s"`
	PSPCaptures   int `json:"psp_c"`
	MedicSaves    int `json:"msaves"`
	ZoneKills     int `json:"zone_k"`
}

// mode is t's merit counters over every game type.
func (t *Totals) mode() *Mode {
	return &Mode{Rounds: t.Rounds, Won: t.Won, Kills: t.weaponSum().Kills, Teamkills: t.Teamkills,
		Suicides: t.Suicides, FlagsCaptured: t.FlagsCaptured, FlagsSaved: t.FlagsSaved,
		PSPCaptures: t.PSPCaptures, MedicSaves: t.MedicSaves, ZoneKills: t.ZoneKills}
}

func (m *Mode) add(o Mode) {
	m.Rounds += o.Rounds
	m.Won += o.Won
	m.Kills += o.Kills
	m.Teamkills += o.Teamkills
	m.Suicides += o.Suicides
	m.FlagsCaptured += o.FlagsCaptured
	m.FlagsSaved += o.FlagsSaved
	m.PSPCaptures += o.PSPCaptures
	m.MedicSaves += o.MedicSaves
	m.ZoneKills += o.ZoneKills
}

// Merit is ReOpenedSpy's candidate formula (leaderboards.md#merit-and-rank).
func (m *Mode) Merit() int {
	v := m.Kills + 3*m.FlagsCaptured + m.FlagsSaved + 2*m.PSPCaptures + m.MedicSaves +
		m.ZoneKills + 5*m.Won - 2*m.Teamkills - m.Suicides
	return MeritScale * max(v, 0)
}

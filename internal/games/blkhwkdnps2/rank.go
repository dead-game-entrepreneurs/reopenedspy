package blkhwkdnps2

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// PageKey is the player progress page holding a profile's Totals.
const PageKey = "stats"

// RankSlot is the public read-only persist slot the game reads its rank,
// merit and medals from (type 2, index 0; leaderboards.md#rank-slot).
var RankSlot = struct{ Type, Index int }{storage.PersistPublicRO, 0}

// Modes are the game types with a rank slot entry, in the slot's key order
// ("tag" before "ttag": the game finds keys with strstr). SAD has none.
var Modes = []string{"tdm", "ctf", "tkoth", "aad", "fb", "ffa", "tag", "ttag"}

func modeSlot(mode string) bool {
	for _, m := range Modes {
		if m == mode {
			return true
		}
	}
	return false
}

// MedalRule is one medal: its slot key, the stat a level compares and the
// level thresholds, from the client's table (0x3fd558 / 0x41fe30).
type MedalRule struct {
	Key string
	// Levels are (threshold, a, b); a and b are 0 except for the ratio medals.
	Levels [][3]int
	// Reached reports whether totals reach one level.
	Reached func(t *Totals, l [3]int) bool
}

// Medal is a medal's level (0-4) and the Unix time it was last raised.
type Medal struct {
	Level int   `json:"level"`
	Time  int64 `json:"time"`
}

func atLeast(stat func(t *Totals) float64) func(t *Totals, l [3]int) bool {
	return func(t *Totals, l [3]int) bool { return stat(t) >= float64(l[0]) }
}

func kills(t *Totals) float64 { return float64(t.weaponSum().Kills) }

// Medals are the 14 medals in slot key order ("sm" before "dssm" and "msm").
var Medals = []MedalRule{
	{"dsc", [][3]int{{5}, {15}, {70}, {300}}, atLeast(func(t *Totals) float64 { return t.Connected / 3600 })},
	{"hgm", [][3]int{{10}, {60}, {240}}, atLeast(func(t *Totals) float64 { return t.ZoneTime / 60 })},
	{"sm", [][3]int{{3}, {50}, {500}, {1200}}, atLeast(func(t *Totals) float64 { return float64(t.PSPCaptures) })},
	{"ib", [][3]int{{5}, {50}, {300}}, atLeast(kills)},
	{"bs", [][3]int{{1000}, {3000}, {10000}}, atLeast(kills)},
	{"ss", [][3]int{{20000}, {30000}, {40000}}, atLeast(kills)},
	{"hm", [][3]int{{5}, {50}, {500}}, atLeast(func(t *Totals) float64 { return float64(t.weaponSum().Headshots) })},
	{"cmb", [][3]int{{3}, {50}, {300}, {1000}}, atLeast(func(t *Totals) float64 { return float64(t.MedicSaves) })},
	{"ph", [][3]int{{5}, {50}, {500}}, atLeast(func(t *Totals) float64 { return t.MedicHeals })},
	{"dssm", [][3]int{{5}, {75}, {200}}, atLeast(func(t *Totals) float64 { return float64(t.FlagsSaved) })},
	{"aam", [][3]int{{3}, {75}, {750}}, atLeast(func(t *Totals) float64 { return float64(t.FlagsCaptured) })},
	{"dc", [][3]int{{10}, {100}, {1000}}, atLeast(func(t *Totals) float64 {
		if w := t.Weapons["knf"]; w != nil {
			return float64(w.Kills)
		}
		return 0
	})},
	// "Participating in N rounds while winning at least a in b."
	{"msm", [][3]int{{20, 1, 2}, {40, 13, 20}, {100, 16, 20}}, func(t *Totals, l [3]int) bool {
		return t.Rounds >= l[0] && t.Won*l[2] >= l[1]*t.Rounds
	}},
	// "Participating in N rounds while achieving a kills for every b deaths."
	{"dc2", [][3]int{{50, 1, 1}, {75, 1, 2}, {100, 2, 5}}, func(t *Totals, l [3]int) bool {
		w := t.weaponSum()
		return t.Rounds >= l[0] && w.Kills >= l[1] && w.Kills*l[2] >= l[1]*w.Deaths
	}},
}

// level is how many of a medal's levels t reaches, in order.
func (m MedalRule) level(t *Totals) int {
	n := 0
	for _, l := range m.Levels {
		if !m.Reached(t, l) {
			break
		}
		n++
	}
	return n
}

// award raises medals t now reaches, stamped with when, and reports
// whether any was raised.
func (t *Totals) award(when time.Time) bool {
	raised := false
	for _, m := range Medals {
		lvl := m.level(t)
		cur := t.Medals[m.Key]
		if lvl == 0 || (cur != nil && cur.Level >= lvl) {
			continue
		}
		if t.Medals == nil {
			t.Medals = map[string]*Medal{}
		}
		t.Medals[m.Key] = &Medal{Level: lvl, Time: when.Unix()}
		raised = true
	}
	return raised
}

// RankSlotData is the rank slot's text: \key\value pairs read by strstr and
// strtol, ended by the NUL the game requires (leaderboards.md#rank-slot).
func (t *Totals) RankSlotData() []byte {
	var b strings.Builder
	put := func(k string, v int64) { b.WriteString(`\` + k + `\` + strconv.FormatInt(v, 10)) }
	merit := t.Merit()
	put("overallrank", int64(rankOf(merit)))
	put("overallmerit", int64(merit))
	for _, name := range Modes {
		var m Mode
		if p := t.Modes[name]; p != nil {
			m = *p
		}
		put(name+"_rank", int64(rankOf(m.Merit())))
		put(name+"_merit", int64(m.Merit()))
	}
	for _, rule := range Medals {
		var m Medal
		if p := t.Medals[rule.Key]; p != nil {
			m = *p
		}
		put(rule.Key, int64(m.Level))
		put(rule.Key+"_time", m.Time)
	}
	b.WriteByte(0)
	return []byte(b.String())
}

// Rules is both games' snapstats.Ruleset.
type Rules struct{}

var _ snapstats.Ruleset = Rules{}

// Rulesets maps both games to Rules.
func Rulesets() map[int]snapstats.Ruleset {
	return map[int]snapstats.Ruleset{GameID: Rules{}, TeamSabreGameID: Rules{}}
}

// PageKey is the totals page.
func (Rules) PageKey() string { return PageKey }

// Accept counts every completed round: the game only sends ranked ones.
func (Rules) Accept(snapstats.Round) bool { return true }

// Add sums one player's round into their totals and awards medals.
func (Rules) Add(old json.RawMessage, r snapstats.Round, p snapstats.Player) (json.RawMessage, error) {
	var t Totals
	if old != nil {
		if err := json.Unmarshal(old, &t); err != nil {
			return nil, err
		}
	}
	t.Add(RoundTotals(r, p))
	t.award(r.Time)
	return json.Marshal(t)
}

// Refresh awards medals a stored page reaches but never got (a page from
// before medals, or a lowered threshold), dated now; nil when none.
func (Rules) Refresh(page json.RawMessage, now time.Time) (json.RawMessage, error) {
	var t Totals
	if err := json.Unmarshal(page, &t); err != nil {
		return nil, err
	}
	if !t.award(now) {
		return nil, nil
	}
	return json.Marshal(t)
}

// Persist is the rank slot.
func (Rules) Persist(page json.RawMessage) ([]snapstats.Slot, error) {
	var t Totals
	if err := json.Unmarshal(page, &t); err != nil {
		return nil, err
	}
	return []snapstats.Slot{{Type: RankSlot.Type, Index: RankSlot.Index, Data: t.RankSlotData()}}, nil
}

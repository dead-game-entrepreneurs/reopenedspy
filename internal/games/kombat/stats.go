// Package kombat is the online stats engine Midway's PlayStation 2 Mortal
// Kombat games share (Deception, Armageddon): one stats page per profile,
// the gamestats.gamespy.com site the games read and the lobby key overlay.
// Each game supplies its report reader and modes (internal/games/mkarmps2,
// internal/games/mkdeceptionps2; docs/games/mkarmps2/README.md).
package kombat

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// PageKey is the player progress page holding a profile's stats.
const PageKey = "mkstats"

// recentMatches is how many match keys a page keeps, so the second report
// of a match (each player sends one) is not counted again; recentResults is
// how many results per game type stay in time order for the streaks.
const (
	recentMatches = 64
	recentResults = 64
)

// Game is one title (NTSC and PAL folders) as the engine needs it.
type Game struct {
	Name     string         // for logs
	Prefixes map[string]int // site folders ("/mkarmps2/") by catalog game ID
	Modes    []ModeInfo     // by game type
	Welcome  storage.NewsMessage
	// Read reads a snapshot as a report; ok is false for anything not counted.
	Read func(snapstats.Round) (Report, bool)
	// MatchReport tells a match report, counted or not (aborted, dropped),
	// from a profile snapshot.
	MatchReport func(snapstats.Round) bool
}

// ModeInfo is one game type: its title on the player's own stats page and
// its hall of fame pages.
type ModeInfo struct {
	Title   string
	Leaders []Leader
}

// Leader is a hall of fame page ranking one value of a mode's records.
type Leader struct {
	Title, Header string
	Value         func(Mode) int
}

// GameIDs are the game's catalog IDs.
func (g *Game) GameIDs() []int {
	var ids []int
	for _, id := range g.Prefixes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// Outcome is a player's result in a counted match.
type Outcome int

const (
	NoResult Outcome = iota
	Won
	Lost
	Dropped // left or lost the connection: neither a win nor a loss
)

// Report is a snapshot as the engine counts it: a profile or a match, sent by
// Sender (a profile ID) with its proof (the hex MD5 of password + challenge).
type Report struct {
	Sender  int64
	Proof   string
	Profile *Profile
	Match   *Match
}

// Profile is what a profile snapshot sets.
type Profile struct {
	Name, City, State string
	DOB               [3]int // month, day, year
}

// Match is a match report. Key identifies the match across both players'
// reports; Players have ProfileID set and include the sender.
type Match struct {
	Key      string
	GameType int
	Players  []snapstats.Player
	Names    map[int64]string
	Result   map[int64]Outcome
	Fatality bool // the winner finished with a fatality
}

// Mode is a profile's record in one game type. A disconnect is neither a
// win nor a loss: the games show disconnects out of wins+losses+disconnects.
// Streak and BestStreak are derived from Recent, kept in match time order, so
// reports processed out of order still give the chronological streaks.
type Mode struct {
	Wins        int      `json:"wins"`
	Losses      int      `json:"losses"`
	Streak      int      `json:"streak"` // positive: wins in a row; negative: losses
	BestStreak  int      `json:"best_streak"`
	Disconnects int      `json:"disconnects"`
	Fatalities  int      `json:"fatalities"`
	Recent      []Result `json:"recent,omitempty"`
	// BaseStreak and BaseBest are the streaks before Recent's first result.
	BaseStreak int `json:"base_streak,omitempty"`
	BaseBest   int `json:"base_best,omitempty"`
}

// Result is one counted match: its time and outcome ("w", "l" or "d").
type Result struct {
	Time    int64  `json:"t"`
	Outcome string `json:"o"`
}

func step(streak, best int, outcome string) (int, int) {
	switch outcome {
	case "w":
		streak = max(streak, 0) + 1
		best = max(best, streak)
	case "l":
		streak = min(streak, 0) - 1
	case "d":
		streak = 0
	}
	return streak, best
}

// record inserts a result in time order and recomputes the streaks.
func (m *Mode) record(t int64, outcome string) {
	i, _ := slices.BinarySearchFunc(m.Recent, t+1, func(r Result, t int64) int { return cmp.Compare(r.Time, t) })
	m.Recent = slices.Insert(m.Recent, i, Result{Time: t, Outcome: outcome})
	for len(m.Recent) > recentResults {
		m.BaseStreak, m.BaseBest = step(m.BaseStreak, m.BaseBest, m.Recent[0].Outcome)
		m.Recent = m.Recent[1:]
	}
	m.Streak, m.BestStreak = m.BaseStreak, m.BaseBest
	for _, r := range m.Recent {
		m.Streak, m.BestStreak = step(m.Streak, m.BestStreak, r.Outcome)
	}
}

// Games is every counted match, as the games total them.
func (m Mode) Games() int { return m.Wins + m.Losses + m.Disconnects }

// Page is a profile's stats page: the profile the game reported (name, city,
// state, birth date) and its record per game type.
type Page struct {
	Name    string   `json:"name,omitempty"`
	City    string   `json:"city,omitempty"`
	State   string   `json:"state,omitempty"`
	DOB     [3]int   `json:"dob"` // month, day, year
	Modes   []Mode   `json:"modes"`
	Matches []string `json:"matches,omitempty"`
	Updated int64    `json:"updated,omitempty"` // Unix time of the newest round
	// ProfileSet is true once a profile snapshot filled the profile; only a
	// verified sender may change it after that.
	ProfileSet bool `json:"profile_set,omitempty"`
}

// DecodePage reads a stored page with at least modes game types; nil is an
// empty page.
func DecodePage(raw json.RawMessage, modes int) (Page, error) {
	var p Page
	if raw != nil {
		if err := json.Unmarshal(raw, &p); err != nil {
			return p, err
		}
	}
	for len(p.Modes) < modes {
		p.Modes = append(p.Modes, Mode{})
	}
	return p, nil
}

func (p *Page) setProfile(pr Profile) {
	p.Name = strings.TrimSpace(pr.Name)
	p.City = strings.TrimSpace(pr.City)
	p.State = strings.TrimSpace(pr.State)
	p.DOB = pr.DOB
}

// hostProved reports a snapshot recorded with a proved session profile: only
// snapshots with a challenge (migration 0009) come from gstats that records
// none it did not prove; older ones may hold one getpid merely looked up.
func hostProved(r snapstats.Round) bool { return r.HostProfileID != 0 && r.Challenge != "" }

// ProofChecker checks a player's gstats proof: the hex MD5 of their password
// followed by the challenge, as the stats SDK's GenerateAuth makes it.
type ProofChecker interface {
	CheckProof(ctx context.Context, profileID int64, challenge, proof string) (bool, error)
}

// Rules is a game's snapstats.Ruleset. Proofs checks each report's proof
// against its sender (docs/games/mkarmps2/README.md#proofs); nil skips it.
type Rules struct {
	Game   *Game
	Proofs ProofChecker
}

var (
	_ snapstats.Ruleset      = Rules{}
	_ snapstats.PlayerLister = Rules{}
	_ snapstats.Verifier     = Rules{}
	_ snapstats.Matcher      = Rules{}
)

// Rulesets maps each of the game's IDs to its Rules.
func Rulesets(g *Game, proofs ProofChecker) map[int]snapstats.Ruleset {
	out := map[int]snapstats.Ruleset{}
	for _, id := range g.GameIDs() {
		out[id] = Rules{Game: g, Proofs: proofs}
	}
	return out
}

// read is the game's reading of a round, with the checks every game shares:
// a match names its sender and another player, and a session that proved a
// profile may only report as that profile.
func (rl Rules) read(r snapstats.Round) (Report, bool) {
	rep, ok := rl.Game.Read(r)
	if !ok || rep.Sender <= 0 || (rep.Profile == nil) == (rep.Match == nil) {
		return Report{}, false
	}
	if hostProved(r) && int64(r.HostProfileID) != rep.Sender {
		return Report{}, false
	}
	if m := rep.Match; m != nil {
		if m.GameType < 0 || m.GameType >= len(rl.Game.Modes) || len(m.Players) < 2 ||
			!slices.ContainsFunc(m.Players, func(p snapstats.Player) bool { return p.ProfileID == rep.Sender }) {
			return Report{}, false
		}
	}
	return rep, true
}

// IsMatch reports a played match, whether it counts or not: its players
// connected (snapstats.Matcher).
func (rl Rules) IsMatch(r snapstats.Round) bool { return rl.Game.MatchReport(r) }

// Verify checks the sender's proof against their password and the snapshot's
// session challenge; older snapshots without a challenge stay unchecked.
func (rl Rules) Verify(ctx context.Context, r snapstats.Round) (snapstats.Verdict, error) {
	if rl.Proofs == nil || r.Challenge == "" {
		return snapstats.Unchecked, nil
	}
	rep, ok := rl.read(r)
	if !ok || rep.Proof == "" {
		return snapstats.Rejected, nil
	}
	valid, err := rl.Proofs.CheckProof(ctx, rep.Sender, r.Challenge, rep.Proof)
	switch {
	case err != nil:
		return snapstats.Unchecked, err
	case valid:
		return snapstats.Verified, nil
	}
	return snapstats.Rejected, nil
}

// PageKey is the stats page.
func (Rules) PageKey() string { return PageKey }

// Accept counts match reports with a result and profile snapshots.
func (rl Rules) Accept(r snapstats.Round) bool {
	_, ok := rl.read(r)
	return ok
}

// Players are everyone a match report names, or a profile's sender.
func (rl Rules) Players(r snapstats.Round) []snapstats.Player {
	rep, ok := rl.read(r)
	switch {
	case !ok:
		return nil
	case rep.Profile != nil:
		return []snapstats.Player{{ProfileID: rep.Sender, Keys: r.Game}}
	}
	return rep.Match.Players
}

// Add applies a round to one player's page; a match already on the page (the
// other player's report of it) leaves the page as it was.
func (rl Rules) Add(old json.RawMessage, r snapstats.Round, p snapstats.Player) (json.RawMessage, error) {
	page, err := DecodePage(old, len(rl.Game.Modes))
	if err != nil {
		return nil, err
	}
	rep, ok := rl.read(r)
	if !ok {
		return json.Marshal(page)
	}
	// Only the sender is proved, by its proof or a proved session; an unproved
	// report may fill a profile but not change it (docs/games/mkarmps2/README.md#proofs).
	verified := (r.Verified || hostProved(r)) && p.ProfileID == rep.Sender
	if rep.Profile != nil {
		if page.ProfileSet && !verified {
			return json.Marshal(page)
		}
		page.setProfile(*rep.Profile)
		page.ProfileSet = true
		page.Updated = max(page.Updated, r.Time.Unix())
		return json.Marshal(page)
	}
	m := rep.Match
	if slices.Contains(page.Matches, m.Key) {
		return json.Marshal(page)
	}
	if name := strings.TrimSpace(m.Names[p.ProfileID]); name != "" && (page.Name == "" || verified) {
		page.Name = name
	}
	mode := &page.Modes[m.GameType]
	t := r.Time.Unix()
	switch m.Result[p.ProfileID] {
	case Won:
		mode.Wins++
		if m.Fatality {
			mode.Fatalities++
		}
		mode.record(t, "w")
	case Lost:
		mode.Losses++
		mode.record(t, "l")
	case Dropped:
		mode.Disconnects++
		mode.record(t, "d")
	}
	page.Matches = append(page.Matches, m.Key)
	page.Matches = page.Matches[max(0, len(page.Matches)-recentMatches):]
	page.Updated = max(page.Updated, t)
	return json.Marshal(page)
}

// Refresh changes nothing: every value is derived when it is served.
func (Rules) Refresh(json.RawMessage, time.Time) (json.RawMessage, error) { return nil, nil }

// Persist writes no slots: the games read their stats over HTTP.
func (Rules) Persist(json.RawMessage) ([]snapstats.Slot, error) { return nil, nil }

// Package mkarmps2 is Mortal Kombat: Armageddon on PlayStation 2 (NTSC
// mkarmps2, PAL mkarmpalps2): its match stats ruleset and its stats site on
// gamestats.gamespy.com (docs/games/mkarmps2/README.md).
package mkarmps2

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
)

// Catalog game IDs and the player progress page holding a profile's stats.
const (
	GameID    = 1372
	PALGameID = 1430
	PageKey   = "mkstats"
)

// Game types (gty, game_type): the two online modes.
const (
	Versus    = 0
	Motor     = 1
	GameTypes = 2
)

// Snapshot types (sst): a match report or a profile.
const (
	snapMatch   = 1
	snapProfile = 2
)

// recentMatches is how many match keys a page keeps, so the second report
// of a match (each player sends one) is not counted again; recentResults is
// how many results per game type stay in time order for the streaks.
const (
	recentMatches = 64
	recentResults = 64
)

// Mode is a profile's record in one game type. A disconnect is neither a
// win nor a loss: the game shows disconnects out of wins+losses+disconnects.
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

// Games is every counted match, as the game totals them.
func (m Mode) Games() int { return m.Wins + m.Losses + m.Disconnects }

// Page is a profile's stats page: the profile the game reported (name, city,
// state, birth date) and its record per game type.
type Page struct {
	Name    string          `json:"name,omitempty"`
	City    string          `json:"city,omitempty"`
	State   string          `json:"state,omitempty"`
	DOB     [3]int          `json:"dob"` // month, day, year
	Modes   [GameTypes]Mode `json:"modes"`
	Matches []string        `json:"matches,omitempty"`
	Updated int64           `json:"updated,omitempty"` // Unix time of the newest round
	// ProfileSet is true once a profile snapshot filled the profile; only a
	// verified sender may change it after that.
	ProfileSet bool `json:"profile_set,omitempty"`
}

// DecodePage reads a stored page; nil is an empty page.
func DecodePage(raw json.RawMessage) (Page, error) {
	var p Page
	if raw == nil {
		return p, nil
	}
	err := json.Unmarshal(raw, &p)
	return p, err
}

type outcome int

const (
	noResult outcome = iota
	won
	lost
	dropped
)

// match is one match report read from a snapshot.
type match struct {
	key      string
	gameType int
	players  []snapstats.Player // ProfileID from pi_<n>
	sender   int64              // pid_0, one of players
	result   map[int64]outcome
	fatality bool
}

func atoi(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	return n, err == nil
}

func profileID(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n <= 0 || n > 1<<31-1 {
		return 0
	}
	return n
}

// readMatch reads a match report (sst 1). Each player reports separately; the
// sender is pid_0 and must be one of the players (pi_<n>), usually but not
// always pi_0, and round wins are r<round>w_<n> per player n. ok is false for
// anything not counted: an aborted match (gab), a draw, or a stranger's report.
func readMatch(r snapstats.Round) (m match, ok bool) {
	if sst, _ := atoi(r.Game["sst"]); sst != snapMatch || r.Game["gab"] != "0" {
		return match{}, false
	}
	gt, ok := atoi(r.Game["gty"])
	ugi, ugiOK := atoi(r.Game["ugi"])
	if !ok || !ugiOK || gt < 0 || gt >= GameTypes {
		return match{}, false
	}
	m = match{gameType: gt, result: map[int64]outcome{}}
	var ids []string
	for _, p := range r.Players {
		pid := profileID(p.Keys["pi"])
		if pid == 0 || slices.ContainsFunc(m.players, func(q snapstats.Player) bool { return q.ProfileID == pid }) {
			continue
		}
		p.ProfileID = pid
		m.players = append(m.players, p)
		ids = append(ids, strconv.FormatInt(pid, 10))
	}
	for _, p := range r.Players {
		if p.Index == 0 {
			m.sender = profileID(p.Keys["pid"])
		}
	}
	isPlayer := func(pid int64) bool {
		return slices.ContainsFunc(m.players, func(q snapstats.Player) bool { return q.ProfileID == pid })
	}
	if len(m.players) < 2 || m.sender == 0 || !isPlayer(m.sender) {
		return match{}, false
	}
	// A session that proved a profile may only report as that profile.
	if hostProved(r) && int64(r.HostProfileID) != m.sender {
		return match{}, false
	}
	slices.Sort(ids)
	m.key = strconv.Itoa(gt) + ":" + strconv.Itoa(ugi) + ":" + strings.Join(ids, ",")
	if r.Game["dsc"] == "1" || r.Game["dct"] == "1" {
		// pro names the player who dropped, whoever sends the report (observed,
		// docs/games/mkarmps2/README.md#match-reports); otherwise the sender's opponent.
		quitter := profileID(r.Game["pro"])
		if !isPlayer(quitter) {
			if len(m.players) != 2 {
				return match{}, false
			}
			quitter = m.players[0].ProfileID
			if quitter == m.sender {
				quitter = m.players[1].ProfileID
			}
		}
		m.result[quitter] = dropped
		return m, true
	}
	switch gt {
	case Versus:
		if len(m.players) != 2 {
			return match{}, false
		}
		var wins [2]int
		for i, p := range m.players {
			for round := range 3 {
				if p.Keys["r"+strconv.Itoa(round)+"w"] == "1" {
					wins[i]++
				}
			}
		}
		if wins[0] == wins[1] {
			return match{}, false
		}
		winner := 0
		if wins[1] > wins[0] {
			winner = 1
		}
		m.result[m.players[winner].ProfileID] = won
		m.result[m.players[1-winner].ProfileID] = lost
		m.fatality = m.players[0].Keys["ft"] == "1"
	case Motor:
		best, bestCount := -1, 0
		for _, p := range m.players {
			place, ok := atoi(p.Keys["pp"])
			if !ok || place < 0 {
				return match{}, false
			}
			switch {
			case best < 0 || place < best:
				best, bestCount = place, 1
			case place == best:
				bestCount++
			}
		}
		if bestCount != 1 {
			return match{}, false
		}
		for _, p := range m.players {
			place, _ := atoi(p.Keys["pp"])
			m.result[p.ProfileID] = lost
			if place == best {
				m.result[p.ProfileID] = won
			}
		}
	}
	return m, true
}

// hostProved reports a snapshot recorded with a proved session profile: only
// snapshots with a challenge (migration 0009) come from gstats that records
// none it did not prove; older ones may hold one getpid merely looked up.
func hostProved(r snapstats.Round) bool { return r.HostProfileID != 0 && r.Challenge != "" }

// profile reads a profile snapshot (sst 2): unsuffixed pi, pn, pc, ps,
// pdm, pdd, pdy for the player who sent it.
func profile(r snapstats.Round) (int64, bool) {
	if sst, _ := atoi(r.Game["sst"]); sst != snapProfile {
		return 0, false
	}
	pid := profileID(r.Game["pi"])
	if hostProved(r) && int64(r.HostProfileID) != pid {
		return 0, false
	}
	return pid, pid != 0
}

// ProofChecker checks a player's gstats proof: the hex MD5 of their password
// followed by the challenge, as the SDK's GenerateAuth makes it (0x38d050).
type ProofChecker interface {
	CheckProof(ctx context.Context, profileID int64, challenge, proof string) (bool, error)
}

// Rules is both games' snapstats.Ruleset. Proofs checks each report's aut_0
// against its sender (docs/games/mkarmps2/README.md#proofs); nil skips it.
type Rules struct{ Proofs ProofChecker }

var (
	_ snapstats.Ruleset      = Rules{}
	_ snapstats.PlayerLister = Rules{}
	_ snapstats.Verifier     = Rules{}
)

// Rulesets maps both games to Rules with proofs checked by proofs.
func Rulesets(proofs ProofChecker) map[int]snapstats.Ruleset {
	r := Rules{Proofs: proofs}
	return map[int]snapstats.Ruleset{GameID: r, PALGameID: r}
}

// sender is the profile a round says it comes from and that player's proof:
// a profile snapshot's pi, or a match report's player 0, with aut_0.
func sender(r snapstats.Round) (int64, string) {
	var proof string
	for _, p := range r.Players {
		if p.Index == 0 {
			proof = strings.TrimSpace(p.Keys["aut"])
		}
	}
	if pid, ok := profile(r); ok {
		return pid, proof
	}
	if m, ok := readMatch(r); ok {
		return m.sender, proof
	}
	return 0, ""
}

// Verify checks aut_0 against the sender's password and the snapshot's
// session challenge; older snapshots without a challenge stay unchecked.
func (rl Rules) Verify(ctx context.Context, r snapstats.Round) (snapstats.Verdict, error) {
	if rl.Proofs == nil || r.Challenge == "" {
		return snapstats.Unchecked, nil
	}
	pid, proof := sender(r)
	if pid == 0 || proof == "" {
		return snapstats.Rejected, nil
	}
	ok, err := rl.Proofs.CheckProof(ctx, pid, r.Challenge, proof)
	switch {
	case err != nil:
		return snapstats.Unchecked, err
	case ok:
		return snapstats.Verified, nil
	}
	return snapstats.Rejected, nil
}

// PageKey is the stats page.
func (Rules) PageKey() string { return PageKey }

// Accept counts match reports with a result and profile snapshots.
func (Rules) Accept(r snapstats.Round) bool {
	if _, ok := profile(r); ok {
		return true
	}
	_, ok := readMatch(r)
	return ok
}

// Players are everyone a match report names, or a profile's sender.
func (Rules) Players(r snapstats.Round) []snapstats.Player {
	if pid, ok := profile(r); ok {
		return []snapstats.Player{{ProfileID: pid, Keys: r.Game}}
	}
	m, _ := readMatch(r)
	return m.players
}

// Add applies a round to one player's page; a match already on the page (the
// other player's report of it) leaves the page as it was.
func (Rules) Add(old json.RawMessage, r snapstats.Round, p snapstats.Player) (json.RawMessage, error) {
	page, err := DecodePage(old)
	if err != nil {
		return nil, err
	}
	// Only the sender is proved, by aut_0 or a proved session; an unproved
	// report may fill a profile but not change it (docs/games/mkarmps2/README.md#proofs).
	sid, _ := sender(r)
	verified := (r.Verified || hostProved(r)) && p.ProfileID == sid
	if _, ok := profile(r); ok {
		if page.ProfileSet && !verified {
			return json.Marshal(page)
		}
		page.setProfile(p.Keys)
		page.ProfileSet = true
		page.Updated = max(page.Updated, r.Time.Unix())
		return json.Marshal(page)
	}
	m, ok := readMatch(r)
	if !ok || slices.Contains(page.Matches, m.key) {
		return json.Marshal(page)
	}
	if name := strings.TrimSpace(p.Keys["pn"]); name != "" && (page.Name == "" || verified) {
		page.Name = name
	}
	mode := &page.Modes[m.gameType]
	t := r.Time.Unix()
	switch m.result[p.ProfileID] {
	case won:
		mode.Wins++
		if m.fatality {
			mode.Fatalities++
		}
		mode.record(t, "w")
	case lost:
		mode.Losses++
		mode.record(t, "l")
	case dropped:
		mode.Disconnects++
		mode.record(t, "d")
	}
	page.Matches = append(page.Matches, m.key)
	page.Matches = page.Matches[max(0, len(page.Matches)-recentMatches):]
	page.Updated = max(page.Updated, t)
	return json.Marshal(page)
}

func (p *Page) setProfile(keys map[string]string) {
	p.Name = strings.TrimSpace(keys["pn"])
	p.City = strings.TrimSpace(keys["pc"])
	p.State = strings.TrimSpace(keys["ps"])
	for i, k := range []string{"pdm", "pdd", "pdy"} {
		p.DOB[i], _ = atoi(keys[k])
	}
}

// Refresh changes nothing: every value is derived when it is served.
func (Rules) Refresh(json.RawMessage, time.Time) (json.RawMessage, error) { return nil, nil }

// Persist writes no slots: the game reads its stats over HTTP.
func (Rules) Persist(json.RawMessage) ([]snapstats.Slot, error) { return nil, nil }

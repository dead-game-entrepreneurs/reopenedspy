// Package mkdeceptionps2 is Mortal Kombat: Deception on PlayStation 2 (NTSC
// mkdeceptionps2, PAL mkdeceppalps2): how its match reports read, on the
// shared Mortal Kombat stats engine (internal/games/kombat,
// docs/games/mkdeceptionps2/README.md).
package mkdeceptionps2

import (
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/kombat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Catalog game IDs.
const (
	GameID    = 986
	PALGameID = 993
)

// Game types (game_type): the three online modes.
const (
	Versus    = 0
	Puzzle    = 1
	Chess     = 2
	GameTypes = 3
)

// Snapshot types (snapshot_type): a match report or a profile.
const (
	snapMatch   = 1
	snapProfile = 2
)

// rounds is how many rounds every report lists per player (0x409000).
const rounds = 3

// Prefixes are the game's folders on gamestats.gamespy.com, by game ID.
var Prefixes = map[string]int{"/mkdeceptionps2/": GameID, "/mkdeceppalps2/": PALGameID}

// Game is Deception for the engine.
var Game = &kombat.Game{
	Name:     "mkdeceptionps2",
	Prefixes: Prefixes,
	Modes: []kombat.ModeInfo{
		{Title: "VERSUS KOMBAT", Leaders: []kombat.Leader{
			{Title: "MOST WINS", Header: "Wins", Value: func(m kombat.Mode) int { return m.Wins }},
			{Title: "BEST STREAK", Header: "Streak", Value: func(m kombat.Mode) int { return m.BestStreak }},
			{Title: "MOST FATALITIES", Header: "Fatalities", Value: func(m kombat.Mode) int { return m.Fatalities }},
		}},
		{Title: "PUZZLE KOMBAT", Leaders: []kombat.Leader{
			{Title: "MOST PUZZLE WINS", Header: "Wins", Value: func(m kombat.Mode) int { return m.Wins }},
			{Title: "BEST PUZZLE STREAK", Header: "Streak", Value: func(m kombat.Mode) int { return m.BestStreak }},
		}},
		{Title: "CHESS KOMBAT", Leaders: []kombat.Leader{
			{Title: "MOST CHESS WINS", Header: "Wins", Value: func(m kombat.Mode) int { return m.Wins }},
			{Title: "BEST CHESS STREAK", Header: "Streak", Value: func(m kombat.Mode) int { return m.BestStreak }},
		}},
	},
	Welcome: storage.NewsMessage{
		Published: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		Body: "WELCOME, KOMBATANT\n" +
			"Mortal Kombat: Deception is online again, revived by Dead Game Entrepreneurs.\n\n" +
			"Every finished match counts toward your rank, wins and streak, in Versus, Puzzle and Chess Kombat. " +
			"Quitting a match counts as a disconnect.",
	},
	Read:        read,
	MatchReport: func(r snapstats.Round) bool { t, _ := atoi(r.Game["snapshot_type"]); return t == snapMatch },
}

// Rulesets maps both games to their Rules with proofs checked by proofs.
func Rulesets(proofs kombat.ProofChecker) map[int]snapstats.Ruleset {
	return kombat.Rulesets(Game, proofs)
}

// NewRules is the game's ruleset; nil proofs skips the proof check.
func NewRules(proofs kombat.ProofChecker) kombat.Rules {
	return kombat.Rules{Game: Game, Proofs: proofs}
}

// NewSite returns the game's stats site; now defaults to time.Now.
func NewSite(log *slog.Logger, store kombat.SiteStore, now func() time.Time) *kombat.Site {
	return kombat.NewSite(Game, log, store, now)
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

// read reads a profile snapshot or a match report. Both carry the sender's
// profile and proof as pid_0 and auth_0.
func read(r snapstats.Round) (kombat.Report, bool) {
	var sender int64
	var proof string
	for _, p := range r.Players {
		if p.Index == 0 {
			sender, proof = profileID(p.Keys["pid"]), strings.TrimSpace(p.Keys["auth"])
		}
	}
	switch t, _ := atoi(r.Game["snapshot_type"]); t {
	case snapProfile:
		// Unsuffixed profile keys for the player who sent it (0x40a090).
		if profileID(r.Game["profile_id"]) != sender {
			return kombat.Report{}, false
		}
		pr := kombat.Profile{Name: r.Game["player_name"], City: r.Game["player_city"], State: r.Game["player_state"]}
		for i, k := range []string{"player_dob_month", "player_dob_day", "player_dob_year"} {
			pr.DOB[i], _ = atoi(r.Game[k])
		}
		return kombat.Report{Sender: sender, Proof: proof, Profile: &pr}, true
	case snapMatch:
		m, ok := readMatch(r, sender)
		return kombat.Report{Sender: sender, Proof: proof, Match: m}, ok
	}
	return kombat.Report{}, false
}

// readMatch reads a match report (0x409000). Each console reports with its
// own player first: profile_id_0 is the sender, profile_id_1 the opponent.
// ok is false for anything not counted: a lost connection that names nobody,
// a draw, or an unknown mode.
func readMatch(r snapstats.Round, sender int64) (*kombat.Match, bool) {
	gt, ok := atoi(r.Game["game_type"])
	ugi, ugiOK := atoi(r.Game["unique_game_id"])
	if !ok || !ugiOK || gt < 0 || gt >= GameTypes {
		return nil, false
	}
	m := &kombat.Match{GameType: gt, Names: map[int64]string{}, Result: map[int64]kombat.Outcome{}}
	var ids []string
	for _, p := range r.Players {
		pid := profileID(p.Keys["profile_id"])
		if pid == 0 || slices.ContainsFunc(m.Players, func(q snapstats.Player) bool { return q.ProfileID == pid }) {
			continue
		}
		p.ProfileID = pid
		m.Players = append(m.Players, p)
		m.Names[pid] = p.Keys["player_name"]
		ids = append(ids, strconv.FormatInt(pid, 10))
	}
	if len(m.Players) != 2 {
		return nil, false
	}
	slices.Sort(ids)
	m.Key = strconv.Itoa(gt) + ":" + strconv.Itoa(ugi) + ":" + strings.Join(ids, ",")
	switch {
	case r.Game["game_aborted"] == "1":
		// The game names the player who left (0x409ee0): a disconnect for them.
		quitter := profileID(r.Game["profile_aborted"])
		if quitter != m.Players[0].ProfileID && quitter != m.Players[1].ProfileID {
			return nil, false
		}
		m.Result[quitter] = kombat.Dropped
		return m, true
	case r.Game["disconnect"] == "1":
		// A lost connection names nobody (0x413640), so it counts for no one.
		return nil, false
	}
	// winner is the player who won more rounds by key ("round_<r>_<key>" = 1).
	winner := func(key string) (int, bool) {
		var wins [2]int
		for i, p := range m.Players {
			for round := range rounds {
				if p.Keys["round_"+strconv.Itoa(round)+"_"+key] == "1" {
					wins[i]++
				}
			}
		}
		switch {
		case wins[0] > wins[1]:
			return 0, true
		case wins[1] > wins[0]:
			return 1, true
		}
		return 0, false
	}
	var w int
	switch gt {
	case Versus:
		w, ok = winner("round_winner")
		m.Fatality = m.Players[0].Keys["fatality"] == "1"
	case Puzzle:
		// A puzzle round is won by the player still alive (0x2d6dd0).
		w, ok = winner("alive")
	case Chess:
		// The winner's chess score is 1 (0x371270); there is one round.
		w, ok = winner("chess_score")
	}
	if !ok {
		return nil, false
	}
	m.Result[m.Players[w].ProfileID] = kombat.Won
	m.Result[m.Players[1-w].ProfileID] = kombat.Lost
	return m, true
}

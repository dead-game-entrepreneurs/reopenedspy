// Package mkarmps2 is Mortal Kombat: Armageddon on PlayStation 2 (NTSC
// mkarmps2, PAL mkarmpalps2): how its match reports read, on the shared
// Mortal Kombat stats engine (internal/games/kombat,
// docs/games/mkarmps2/README.md).
package mkarmps2

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/kombat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Catalog game IDs and the player progress page holding a profile's stats.
const (
	GameID    = 1372
	PALGameID = 1430
	PageKey   = kombat.PageKey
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

// The engine's types, as the game uses them.
type (
	Mode         = kombat.Mode
	Page         = kombat.Page
	ProofChecker = kombat.ProofChecker
	Site         = kombat.Site
	LobbyKeys    = kombat.LobbyKeys
)

// GameStatsNames are GAME_STATS' attributes, also the lobby keys' order.
var GameStatsNames = kombat.GameStatsNames

// Prefixes are the game's folders on gamestats.gamespy.com, by game ID.
var Prefixes = map[string]int{"/mkarmps2/": GameID, "/mkarmpalps2/": PALGameID}

// Game is Armageddon for the engine.
var Game = &kombat.Game{
	Name:     "mkarmps2",
	Prefixes: Prefixes,
	Modes: []kombat.ModeInfo{
		{Title: "VERSUS KOMBAT", Leaders: []kombat.Leader{
			{Title: "MOST WINS", Header: "Wins", Value: func(m Mode) int { return m.Wins }},
			{Title: "BEST STREAK", Header: "Streak", Value: func(m Mode) int { return m.BestStreak }},
			{Title: "MOST FATALITIES", Header: "Fatalities", Value: func(m Mode) int { return m.Fatalities }},
		}},
		{Title: "MOTOR KOMBAT", Leaders: []kombat.Leader{
			{Title: "MOST RACE WINS", Header: "Wins", Value: func(m Mode) int { return m.Wins }},
			{Title: "BEST RACE STREAK", Header: "Streak", Value: func(m Mode) int { return m.BestStreak }},
		}},
	},
	Welcome: storage.NewsMessage{
		Published: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		Body: "WELCOME, KOMBATANT\n" +
			"Mortal Kombat: Armageddon is online again, revived by Dead Game Entrepreneurs.\n\n" +
			"Every finished match counts toward your rank, wins and streak, in Versus Kombat and Motor Kombat. " +
			"Disconnects are counted too.",
	},
	Read:        read,
	MatchReport: func(r snapstats.Round) bool { sst, _ := atoi(r.Game["sst"]); return sst == snapMatch },
}

// Welcome is served to a game with no stored news.
var Welcome = Game.Welcome

// Rulesets maps both games to their Rules with proofs checked by proofs.
func Rulesets(proofs ProofChecker) map[int]snapstats.Ruleset { return kombat.Rulesets(Game, proofs) }

// NewRules is the game's ruleset; nil proofs skips the proof check.
func NewRules(proofs ProofChecker) kombat.Rules { return kombat.Rules{Game: Game, Proofs: proofs} }

// NewSite returns the game's stats site; now defaults to time.Now.
func NewSite(log *slog.Logger, store kombat.SiteStore, now func() time.Time) *Site {
	return kombat.NewSite(Game, log, store, now)
}

// NewLobbyKeys returns the game's lobby key overlay.
func NewLobbyKeys(log *slog.Logger, store kombat.PageStore, every time.Duration) *LobbyKeys {
	return kombat.NewLobbyKeys(log, store, every, Game)
}

// PrefixList is the game's folders, for the web route.
func PrefixList() []string { return Game.PrefixList() }

// DecodePage reads a stored page; nil is an empty page.
func DecodePage(raw json.RawMessage) (Page, error) { return kombat.DecodePage(raw, GameTypes) }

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

// read reads a profile snapshot (sst 2) or a match report (sst 1).
func read(r snapstats.Round) (kombat.Report, bool) {
	var proof string
	for _, p := range r.Players {
		if p.Index == 0 {
			proof = strings.TrimSpace(p.Keys["aut"])
		}
	}
	switch sst, _ := atoi(r.Game["sst"]); sst {
	case snapProfile:
		// Unsuffixed pi, pn, pc, ps, pdm, pdd, pdy for the player who sent it.
		pr := kombat.Profile{Name: r.Game["pn"], City: r.Game["pc"], State: r.Game["ps"]}
		for i, k := range []string{"pdm", "pdd", "pdy"} {
			pr.DOB[i], _ = atoi(r.Game[k])
		}
		return kombat.Report{Sender: profileID(r.Game["pi"]), Proof: proof, Profile: &pr}, true
	case snapMatch:
		m, sender, ok := readMatch(r)
		return kombat.Report{Sender: sender, Proof: proof, Match: m}, ok
	}
	return kombat.Report{}, false
}

// readMatch reads a match report. Each player reports separately; the sender
// is pid_0 and must be one of the players (pi_<n>), usually but not always
// pi_0, and round wins are r<round>w_<n> per player n. ok is false for
// anything not counted: an aborted match (gab) or a draw.
func readMatch(r snapstats.Round) (*kombat.Match, int64, bool) {
	gt, ok := atoi(r.Game["gty"])
	ugi, ugiOK := atoi(r.Game["ugi"])
	if r.Game["gab"] != "0" || !ok || !ugiOK || gt < 0 || gt >= GameTypes {
		return nil, 0, false
	}
	m := &kombat.Match{GameType: gt, Names: map[int64]string{}, Result: map[int64]kombat.Outcome{}}
	var ids []string
	var sender int64
	for _, p := range r.Players {
		if p.Index == 0 {
			sender = profileID(p.Keys["pid"])
		}
		pid := profileID(p.Keys["pi"])
		if pid == 0 || slices.ContainsFunc(m.Players, func(q snapstats.Player) bool { return q.ProfileID == pid }) {
			continue
		}
		p.ProfileID = pid
		m.Players = append(m.Players, p)
		m.Names[pid] = p.Keys["pn"]
		ids = append(ids, strconv.FormatInt(pid, 10))
	}
	isPlayer := func(pid int64) bool {
		return slices.ContainsFunc(m.Players, func(q snapstats.Player) bool { return q.ProfileID == pid })
	}
	if len(m.Players) < 2 || !isPlayer(sender) {
		return nil, 0, false
	}
	slices.Sort(ids)
	m.Key = strconv.Itoa(gt) + ":" + strconv.Itoa(ugi) + ":" + strings.Join(ids, ",")
	if r.Game["dsc"] == "1" || r.Game["dct"] == "1" {
		// pro names the player who dropped, whoever sends the report (observed,
		// docs/games/mkarmps2/README.md#match-reports); otherwise the sender's opponent.
		quitter := profileID(r.Game["pro"])
		if !isPlayer(quitter) {
			if len(m.Players) != 2 {
				return nil, 0, false
			}
			quitter = m.Players[0].ProfileID
			if quitter == sender {
				quitter = m.Players[1].ProfileID
			}
		}
		m.Result[quitter] = kombat.Dropped
		return m, sender, true
	}
	switch gt {
	case Versus:
		if len(m.Players) != 2 {
			return nil, 0, false
		}
		var wins [2]int
		for i, p := range m.Players {
			for round := range 3 {
				if p.Keys["r"+strconv.Itoa(round)+"w"] == "1" {
					wins[i]++
				}
			}
		}
		if wins[0] == wins[1] {
			return nil, 0, false
		}
		winner := 0
		if wins[1] > wins[0] {
			winner = 1
		}
		m.Result[m.Players[winner].ProfileID] = kombat.Won
		m.Result[m.Players[1-winner].ProfileID] = kombat.Lost
		m.Fatality = m.Players[0].Keys["ft"] == "1"
	case Motor:
		best, bestCount := -1, 0
		for _, p := range m.Players {
			place, ok := atoi(p.Keys["pp"])
			if !ok || place < 0 {
				return nil, 0, false
			}
			switch {
			case best < 0 || place < best:
				best, bestCount = place, 1
			case place == best:
				bestCount++
			}
		}
		if bestCount != 1 {
			return nil, 0, false
		}
		for _, p := range m.Players {
			place, _ := atoi(p.Keys["pp"])
			m.Result[p.ProfileID] = kombat.Lost
			if place == best {
				m.Result[p.ProfileID] = kombat.Won
			}
		}
	}
	return m, sender, true
}

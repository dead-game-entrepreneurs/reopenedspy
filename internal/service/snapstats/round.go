// Package snapstats turns completed gstats game snapshots into per-player
// stats: one processor for every game, a Ruleset per game for its keys,
// totals and server-written persist data (docs/services/snapstats.md).
package snapstats

import (
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Round is one completed snapshot: the game-wide keys and every player.
type Round struct {
	SnapshotID    int64
	GameID        int
	HostProfileID int
	// Time is when the snapshot completed (its last update).
	Time    time.Time
	Game    map[string]string
	Players []Player
	// Challenge is the gstats session challenge players' proofs are made
	// with (empty for older snapshots); Verified is set when a Verifier
	// accepted the round's proof.
	Challenge string
	Verified  bool
}

// Player is one player's keys of a round, with the "_<n>" suffix removed.
// ProfileID is the pid key's value, 0 when missing or not a positive number.
type Player struct {
	Index     int
	ProfileID int64
	Keys      map[string]string
}

// MaxPlayers bounds the player index read from "<key>_<n>" keys.
const MaxPlayers = 256

// ParseRound reads a snapshot's last update; ok is false unless that update
// completed it. Keys ending in "_<n>" are player n's, the rest the game's.
func ParseRound(s storage.GameSnapshot) (r Round, ok bool) {
	if len(s.Updates) == 0 || !s.Updates[len(s.Updates)-1].Completed {
		return Round{}, false
	}
	last := s.Updates[len(s.Updates)-1]
	r = Round{SnapshotID: s.ID, GameID: s.GameID, HostProfileID: s.ProfileID, Time: last.Created, Game: map[string]string{},
		Challenge: s.Challenge}
	if r.Time.IsZero() {
		r.Time = s.Created
	}
	players := map[int]map[string]string{}
	for k, v := range last.Data {
		i := strings.LastIndexByte(k, '_')
		n, err := strconv.Atoi(k[i+1:])
		if i <= 0 || err != nil || n < 0 || n >= MaxPlayers || k[i+1] == '+' || k[i+1] == '-' {
			r.Game[k] = v
			continue
		}
		if players[n] == nil {
			players[n] = map[string]string{}
		}
		players[n][k[:i]] = v
	}
	for n := range MaxPlayers {
		keys := players[n]
		if keys == nil {
			continue
		}
		p := Player{Index: n, Keys: keys}
		if pid, err := strconv.ParseInt(strings.TrimSpace(keys["pid"]), 10, 64); err == nil && pid > 0 && pid <= 1<<31-1 {
			p.ProfileID = pid
		}
		r.Players = append(r.Players, p)
	}
	return r, true
}

// Number reads a snapshot value as a non-negative number; missing, malformed,
// negative or absurd values read 0 (hosts are not trusted).
func Number(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v < 0 || v != v || v > 1e12 {
		return 0
	}
	return v
}

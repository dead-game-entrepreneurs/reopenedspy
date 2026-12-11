package peerchat

import (
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
)

// Report implements stats.Reporter: users per CRYPT game count as online.
// Chat rooms are not hosted games, so they are not lobbies (docs/stats-api.md).
func (so *Service) Report(r *stats.Report) {
	for _, u := range so.users {
		if !u.registered || u.closing || u.gamename == "" {
			continue
		}
		key := "peerchat:" + u.s.ID
		if u.profileID > 0 {
			key = "pid:" + itoa(u.profileID)
		}
		r.Online(u.gamename, key)
	}
}

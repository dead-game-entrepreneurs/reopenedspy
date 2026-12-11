package peerchat

import (
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
)

// Report implements stats.Reporter: users per CRYPT game, and group and
// staging rooms as lobbies, never with names or topics.
func (so *Service) Report(r *stats.Report) {
	for _, c := range so.sortedChannels() {
		if c.kind == roomOther || c.gamename == "" || len(c.members) == 0 {
			continue
		}
		l := stats.Lobby{
			ID: "peerchat-" + itoa(c.id), State: stats.Waiting, Players: c.visibleCount(false),
			Attributes: map[string]any{"room": "staging"},
		}
		if c.kind == roomGroup {
			l.Attributes["room"] = "group"
		}
		switch {
		case c.limit > 0:
			l.MaxPlayers = stats.Int(c.limit)
		case c.groupMax > 0:
			l.MaxPlayers = stats.Int(c.groupMax)
		}
		r.Lobby(c.gamename, l)
	}
	for _, u := range so.users {
		if !u.registered || u.closing || u.gamename == "" {
			continue
		}
		key := "peerchat:" + u.s.ID
		if u.profileID > 0 {
			key = "pid:" + itoa(u.profileID)
		}
		inLobby := false
		for c := range u.channels {
			if c.kind != roomOther && c.gamename == u.gamename && c.members[u.id].flags&chanInvisible == 0 {
				inLobby = true
			}
		}
		if inLobby {
			r.InLobby(u.gamename, key)
		} else {
			r.Online(u.gamename, key)
		}
	}
}

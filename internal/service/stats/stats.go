// Package stats is the public, read-only stats document served at
// GET /api/v1/stats (docs/stats-api.md): per game, player counts and each
// listed server or lobby's state and settings. It never carries names,
// addresses, message text or anything that identifies a player.
package stats

import (
	"regexp"
	"sort"
	"time"
	"unicode/utf8"
)

// Schema names the document's version.
const Schema = "revival-stats/v1"

// Lobby states.
const (
	Waiting = "waiting"
	Playing = "playing"
)

// maxText bounds game_type and map, in characters.
const maxText = 128

var attributeKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Document is the whole response.
type Document struct {
	Schema      string  `json:"schema"`
	Service     string  `json:"service"`
	GeneratedAt string  `json:"generated_at"`
	Games       []Title `json:"games"`
}

// Title is one game.
type Title struct {
	Slug             string  `json:"slug"`
	Name             string  `json:"name"`
	Platform         string  `json:"platform"`
	PlayersOnline    int     `json:"players_online"`
	PlayersInLobbies int     `json:"players_in_lobbies"`
	Lobbies          []Lobby `json:"lobbies"`
}

// Lobby is one listed server, room or game. ID is opaque and never derived
// from a name.
type Lobby struct {
	ID         string         `json:"id"`
	State      string         `json:"state"`
	Players    int            `json:"players"`
	MaxPlayers *int           `json:"max_players"`
	GameType   *string        `json:"game_type"`
	Map        *string        `json:"map"`
	Attributes map[string]any `json:"attributes"`
	StartedAt  *string        `json:"started_at"`
}

// Reporter is a service that contributes to the document. Report runs with
// the service's Runtime.Mu held and must not call storage.
type Reporter interface {
	Report(r *Report)
}

// Report accumulates activity per game (catalog gamename) across services.
type Report struct {
	games map[string]*entry
}

type entry struct {
	online, inLobby map[string]bool
	lobbies         []Lobby
}

// NewReport returns an empty report.
func NewReport() *Report { return &Report{games: map[string]*entry{}} }

func (r *Report) game(name string) *entry {
	e, ok := r.games[name]
	if !ok {
		e = &entry{online: map[string]bool{}, inLobby: map[string]bool{}}
		r.games[name] = e
	}
	return e
}

// Online counts a player of game gamename. player identifies the player
// across services ("pid:123" when the profile is known, otherwise a
// service-unique connection key); it never appears in the document.
func (r *Report) Online(gamename, player string) { r.game(gamename).online[player] = true }

// InLobby counts a player as online and in a lobby, room or match.
func (r *Report) InLobby(gamename, player string) {
	e := r.game(gamename)
	e.online[player] = true
	e.inLobby[player] = true
}

// Lobby lists one server, room or match of a game.
func (r *Report) Lobby(gamename string, l Lobby) {
	e := r.game(gamename)
	e.lobbies = append(e.lobbies, clean(l))
}

// Games lists the games that have any activity, sorted by gamename.
func (r *Report) Games() []string {
	names := make([]string, 0, len(r.games))
	for name := range r.games {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Title builds one game's entry; name and platform come from the caller.
func (r *Report) Title(gamename, name, platform string) Title {
	t := Title{Slug: gamename, Name: name, Platform: platform, Lobbies: []Lobby{}}
	e, ok := r.games[gamename]
	if !ok {
		return t
	}
	t.PlayersOnline, t.PlayersInLobbies = len(e.online), len(e.inLobby)
	// A listed server's players are online even when they never signed in.
	listed := 0
	for _, l := range e.lobbies {
		listed += l.Players
	}
	t.PlayersOnline = max(t.PlayersOnline, listed)
	t.PlayersInLobbies = max(t.PlayersInLobbies, listed)
	sort.Slice(e.lobbies, func(i, j int) bool { return e.lobbies[i].ID < e.lobbies[j].ID })
	t.Lobbies = append(t.Lobbies, e.lobbies...)
	return t
}

// clean holds a lobby to the schema: bounded text, valid attribute keys and
// values, no negative counts.
func clean(l Lobby) Lobby {
	l.Players = max(l.Players, 0)
	if l.State != Playing {
		l.State = Waiting
	}
	if l.MaxPlayers != nil && *l.MaxPlayers < 1 {
		l.MaxPlayers = nil
	}
	l.GameType, l.Map = bound(l.GameType), bound(l.Map)
	attrs := make(map[string]any, len(l.Attributes))
	for k, v := range l.Attributes {
		switch v.(type) {
		case string, bool, int, int64, float64:
			if attributeKey.MatchString(k) {
				attrs[k] = v
			}
		}
	}
	l.Attributes = attrs
	return l
}

func bound(s *string) *string {
	if s == nil {
		return nil
	}
	return Text(*s)
}

// Text is s for a nullable text field: nil when empty, cut to 128 characters.
func Text(s string) *string {
	if !utf8.ValidString(s) {
		return nil
	}
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText])
	}
	if s == "" {
		return nil
	}
	return &s
}

// Int is n for a nullable number field.
func Int(n int) *int { return &n }

// Time is t for a nullable time field: UTC RFC 3339, nil when zero.
func Time(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := Timestamp(t)
	return &s
}

// Timestamp formats t as UTC RFC 3339 to the second.
func Timestamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

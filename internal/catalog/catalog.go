// Package catalog is the list of GameSpy games the server knows: each game's
// gamename, secret key, query port, backend flags, availability and default
// server keys, and the lobby groups some games list. The data was converted
// from OpenSpy's Gamemaster database (tools/convert_catalog.py) and ships in
// the binary; add a game by adding a row to games.tsv.
package catalog

import (
	"bufio"
	"bytes"
	_ "embed"
	"fmt"
	"strconv"
	"strings"
)

//go:embed games.tsv
var gamesTSV []byte

//go:embed groups.tsv
var groupsTSV []byte

// Availability is a game's disabledservices value.
type Availability int

const (
	// Available games are served normally.
	Available Availability = 0
	// Unavailable games are refused (QR2 "available" check answers 1).
	Unavailable Availability = 1
	// TemporarilyUnavailable games are refused for now (answers 2).
	TemporarilyUnavailable Availability = 2
)

// FlagQueryChallenge (games.backendflags 128, upstream
// QR2_OPTION_USE_QUERY_CHALLENGE) makes QR2 and SB use the query challenge
// that verifies a server's address before it is listed.
const FlagQueryChallenge = 128

// Key is one default server key (SB push key) and its type (0 string, 1
// integer).
type Key struct {
	Name string
	Type int
}

// Game is one catalog entry.
type Game struct {
	ID           int
	Name         string // gamename, the identifier games send
	SecretKey    string
	Description  string
	QueryPort    int
	BackendFlags int
	Availability Availability
	// Keys are the game's default server-list keys, possibly empty.
	Keys []Key
}

// Group is one lobby group (SB "groups" list, peerchat #GPG channels).
type Group struct {
	ID, GameID, MaxWaiting int
	Name                   string
	// Other is the group's extra keys in \key\value form.
	Other string
}

// Catalog indexes games by ID and gamename. It is read-only after Load.
type Catalog struct {
	byID   map[int]*Game
	byName map[string]*Game
	groups map[int][]Group
	order  []*Game
}

// Load parses the embedded catalog.
func Load() (*Catalog, error) { return Parse(gamesTSV, groupsTSV) }

// MustLoad is Load for callers that cannot continue without the catalog.
func MustLoad() *Catalog {
	c, err := Load()
	if err != nil {
		panic(err)
	}
	return c
}

// Parse builds a catalog from games and groups TSV data.
func Parse(games, groups []byte) (*Catalog, error) {
	c := &Catalog{byID: map[int]*Game{}, byName: map[string]*Game{}, groups: map[int][]Group{}}
	err := rows(games, 9, func(line int, f []string) error {
		g := &Game{Name: f[1], SecretKey: f[2], Description: f[6]}
		var err error
		ints := []*int{&g.ID, &g.QueryPort, &g.BackendFlags}
		for i, idx := range []int{0, 3, 4} {
			if *ints[i], err = strconv.Atoi(f[idx]); err != nil {
				return fmt.Errorf("games.tsv:%d: field %d: %w", line, idx+1, err)
			}
		}
		avail, err := strconv.Atoi(f[5])
		if err != nil {
			return fmt.Errorf("games.tsv:%d: disabledservices: %w", line, err)
		}
		g.Availability = Availability(avail)
		g.Keys = keys(f[7], f[8])
		if _, dup := c.byID[g.ID]; dup {
			return fmt.Errorf("games.tsv:%d: duplicate id %d", line, g.ID)
		}
		c.byID[g.ID] = g
		// The first row wins a duplicated gamename, as upstream's lookup by
		// name returns the lowest ID.
		if _, dup := c.byName[strings.ToLower(g.Name)]; !dup {
			c.byName[strings.ToLower(g.Name)] = g
		}
		c.order = append(c.order, g)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = rows(groups, 5, func(line int, f []string) error {
		var g Group
		var err error
		for i, p := range []*int{&g.ID, &g.GameID, &g.MaxWaiting} {
			if *p, err = strconv.Atoi(f[i]); err != nil {
				return fmt.Errorf("groups.tsv:%d: field %d: %w", line, i+1, err)
			}
		}
		g.Name, g.Other = f[3], f[4]
		c.groups[g.GameID] = append(c.groups[g.GameID], g)
		return nil
	})
	return c, err
}

func rows(data []byte, fields int, fn func(line int, f []string) error) error {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	line := 0
	for sc.Scan() {
		line++
		text := sc.Text()
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		f := strings.Split(text, "\t")
		if len(f) != fields {
			return fmt.Errorf("line %d: %d fields, want %d", line, len(f), fields)
		}
		if err := fn(line, f); err != nil {
			return err
		}
	}
	return sc.Err()
}

// keys pairs \a\b\c names with \0\1\0 types; a missing type is a string.
func keys(names, types string) []Key {
	n := splitSlash(names)
	t := splitSlash(types)
	out := make([]Key, 0, len(n))
	for i, name := range n {
		k := Key{Name: name}
		if i < len(t) {
			k.Type, _ = strconv.Atoi(t[i])
		}
		out = append(out, k)
	}
	return out
}

func splitSlash(s string) []string {
	s = strings.TrimPrefix(s, `\`)
	if s == "" {
		return nil
	}
	return strings.Split(s, `\`)
}

// ByName finds a game by gamename, ignoring case.
func (c *Catalog) ByName(name string) (*Game, bool) {
	g, ok := c.byName[strings.ToLower(name)]
	return g, ok
}

// ByID finds a game by ID.
func (c *Catalog) ByID(id int) (*Game, bool) {
	g, ok := c.byID[id]
	return g, ok
}

// Groups lists a game's lobby groups in ID order.
func (c *Catalog) Groups(gameID int) []Group { return c.groups[gameID] }

// Group finds one lobby group.
func (c *Catalog) Group(gameID, groupID int) (Group, bool) {
	for _, g := range c.groups[gameID] {
		if g.ID == groupID {
			return g, true
		}
	}
	return Group{}, false
}

// Games lists every game in ID order.
func (c *Catalog) Games() []*Game { return c.order }

// Len is the number of games.
func (c *Catalog) Len() int { return len(c.order) }

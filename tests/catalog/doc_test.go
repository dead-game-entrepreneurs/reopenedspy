package catalog_test

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
)

var update = flag.Bool("update", false, "rewrite docs/games.md from the catalog")

// gamesDoc renders docs/games.md, the player-facing list of supported games
// grouped by platform.
func gamesDoc(c *catalog.Catalog) string {
	byPlatform := map[string][]*catalog.Game{}
	for _, g := range c.Games() {
		p := g.Platform().Heading
		byPlatform[p] = append(byPlatform[p], g)
	}
	order := []string{catalog.PC.Heading}
	for _, p := range catalog.Platforms {
		order = append(order, p.Heading)
	}
	var b strings.Builder
	b.WriteString("# Supported games\n\n")
	fmt.Fprintf(&b, "ReOpenedSpy serves all %d games in its catalog ([games.tsv](../internal/catalog/games.tsv)),\n", c.Len())
	b.WriteString("converted from OpenSpy's game database. The platform is inferred from each game's name, so a\n")
	b.WriteString("few may be filed under the wrong one; untagged GameSpy titles are listed as PC. The gamename\n")
	b.WriteString("is what the game sends. Games marked unavailable are refused, as on OpenSpy.\n\n")
	b.WriteString("This page is generated: after changing the catalog, run\n")
	b.WriteString("`scripts/go test ./tests/catalog -run TestGamesDoc -args -update`.\n\n")
	for _, p := range order {
		if games := byPlatform[p]; len(games) > 0 {
			fmt.Fprintf(&b, "- [%s](#%s) (%d)\n", p, anchor(p), len(games))
		}
	}
	for _, p := range order {
		games := byPlatform[p]
		if len(games) == 0 {
			continue
		}
		sort.SliceStable(games, func(i, j int) bool {
			return strings.ToLower(games[i].Description) < strings.ToLower(games[j].Description)
		})
		fmt.Fprintf(&b, "\n## %s\n\n| Game | Gamename | ID |\n| --- | --- | --- |\n", p)
		for _, g := range games {
			name := strings.ReplaceAll(g.Description, "|", "\\|")
			switch g.Availability {
			case catalog.Unavailable:
				name += " (unavailable)"
			case catalog.TemporarilyUnavailable:
				name += " (temporarily unavailable)"
			}
			fmt.Fprintf(&b, "| %s | `%s` | %d |\n", name, g.Name, g.ID)
		}
	}
	return b.String()
}

// anchor is GitHub's heading anchor for the platform headings used here.
func anchor(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestGamesDoc(t *testing.T) {
	c, err := catalog.Load()
	require.NoError(t, err)
	want := gamesDoc(c)
	const path = "../../docs/games.md"
	if *update {
		require.NoError(t, os.WriteFile(path, []byte(want), 0o644))
	}
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, want, string(got), "docs/games.md is stale; rerun with -args -update")
}

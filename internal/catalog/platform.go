package catalog

import (
	"regexp"
	"strings"
)

// Platform is one platform a catalog game can belong to: its short label (as
// the stats document reports it) and its heading in docs/games.md.
type Platform struct {
	Label, Heading string
	description    *regexp.Regexp
	gamename       *regexp.Regexp
}

// PC is the platform of a game whose name names no other.
var PC = Platform{Label: "PC", Heading: "PC"}

// Platforms in docs/games.md order after PC. A game belongs to the first whose
// pattern matches its description or gamename (inferred, so a few are wrong).
var Platforms = []Platform{
	{"PS2", "PlayStation 2", regexp.MustCompile(`(?i)\bps2\b`), regexp.MustCompile(`ps2`)},
	{"PS3", "PlayStation 3", regexp.MustCompile(`(?i)\bps3\b|\bpsn\b`), regexp.MustCompile(`ps3`)},
	{"PSP", "PlayStation Portable", regexp.MustCompile(`(?i)\bpsp\b`), regexp.MustCompile(`psp`)},
	{"Xbox 360", "Xbox 360", regexp.MustCompile(`(?i)xbox ?360|\bx360\b|\b360\b`), regexp.MustCompile(`x360|xbox360`)},
	{"Xbox", "Xbox", regexp.MustCompile(`(?i)\bxbox\b`), nil},
	{"GameCube", "GameCube", regexp.MustCompile(`(?i)gamecube|\(gc\)`), nil},
	{"Wii", "Wii", regexp.MustCompile(`(?i)\bwii`), regexp.MustCompile(`wii`)},
	{"DS", "Nintendo DS", regexp.MustCompile(`(?i)\bdsi?(ware)?\b|\bnds\b`), nil},
	{"Mobile", "Mobile (iPhone, Android)", regexp.MustCompile(`(?i)iphone|ipod|\bios\b|android`), regexp.MustCompile(`iphone|android`)},
	{"Mac", "Mac", regexp.MustCompile(`(?i)\bmac\b`), nil},
}

// Platform returns the game's inferred platform.
func (g *Game) Platform() Platform {
	for _, p := range Platforms {
		if p.description.MatchString(g.Description) || p.gamename != nil && p.gamename.MatchString(g.Name) {
			return p
		}
	}
	return PC
}

var platformSuffix = regexp.MustCompile(`\s*\(([^()]*)\)\s*$`)

// DisplayName is the description without a trailing platform tag such as
// "(PS2)", which the stats document reports separately.
func (g *Game) DisplayName() string {
	m := platformSuffix.FindStringSubmatchIndex(g.Description)
	if m == nil {
		return g.Description
	}
	tag := "(" + g.Description[m[2]:m[3]] + ")"
	for _, p := range Platforms {
		if p.description.MatchString(tag) {
			if name := strings.TrimSpace(g.Description[:m[0]]); name != "" {
				return name
			}
		}
	}
	return g.Description
}

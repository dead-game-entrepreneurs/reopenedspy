// Package blkhwkdnps2 is Delta Force: Black Hawk Down (PS2) and Team Sabre:
// their stats totals from gstats snapshots and the score2.asp leaderboard
// (docs/games/blkhwkdnps2/leaderboards.md).
package blkhwkdnps2

// Game IDs in the catalog.
const (
	GameID          = 1135 // blkhwkdnps2
	TeamSabreGameID = 1401 // blkhwkdntsps2
)

// Site is one game's leaderboard page on the gamestats hosts.
type Site struct {
	GameID int
	// Path is the page the client requests; Header the first token of a reply.
	Path, Header string
	// Columns is the number of overall sort columns (sortcol 0..Columns-1).
	Columns int
}

// Sites are the two games' pages, read from their executables.
var Sites = []Site{
	{GameID: GameID, Path: "/blkhwkdnps2/bhd_score2.asp", Header: "BHDScore", Columns: 55},
	{GameID: TeamSabreGameID, Path: "/blkhwkdntsps2/bhdts_score2.asp", Header: "BHDTSScore", Columns: 65},
}

// GameIDs are the games whose snapshots the processor reads.
var GameIDs = []int{GameID, TeamSabreGameID}

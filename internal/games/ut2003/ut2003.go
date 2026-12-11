// Package ut2003 is Unreal Tournament 2003's master-server data: the CLIENT
// and SERVER mappings from OpenSpy's utmaster.xml. docs/games/ut2004/README.md
// covers both games.
package ut2003

import "github.com/dead-game-entrepreneurs/reopenedspy/internal/service/utmaster"

// GameID is ut2 (Unreal Tournament 2003) in the catalog.
const GameID = 634

// LatestVersion is the newest retail build (2225).
const LatestVersion = 2225

// DefaultMOTD is shown in the client's news tab unless overridden.
const DefaultMOTD = "Welcome to the revived Unreal Tournament 2003 master server."

// DefaultCommunityMOTD is kept for parity with upstream's mapping; UT2003
// clients are not known to request community data.
const DefaultCommunityMOTD = "Unreal Tournament 2003 community news."

// Clients returns the SERVER and CLIENT mappings. UT2003 has no package list.
func Clients() []utmaster.Client {
	return []utmaster.Client{
		{Name: "CLIENT", GameID: GameID, MOTD: DefaultMOTD, CommunityMOTD: DefaultCommunityMOTD,
			LatestVersion: LatestVersion},
		{Name: "SERVER", GameID: GameID, Server: true, MOTD: DefaultMOTD, LatestVersion: LatestVersion},
	}
}

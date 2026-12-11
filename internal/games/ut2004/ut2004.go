// Package ut2004 is Unreal Tournament 2004's master-server data: client
// mappings, latest build, package list and community news, converted from
// OpenSpy's utmaster.xml. docs/games/ut2004/README.md describes it.
package ut2004

import "github.com/dead-game-entrepreneurs/reopenedspy/internal/service/utmaster"

// GameID is ut2004 in the catalog.
const GameID = 837

// LatestVersion is the newest retail build (3369).
const LatestVersion = 3369

// DefaultMOTD is shown in the client's news tab unless overridden.
const DefaultMOTD = "Welcome to the revived Unreal Tournament 2004 master server."

// DefaultCommunityMOTD heads the client's community news.
const DefaultCommunityMOTD = "Unreal Tournament 2004 community news."

// communityMaps is upstream's community-maps list for UT2K4CLIENT.
var communityMaps = []utmaster.CommunityMap{{
	Version: 1,
	Name:    "QoL Patches",
	Description: "These patches improve the framerate pacing and frame limiting for the game, as well as " +
		"improve mouse support to reduce latency, and Improves DirectX 9 and OpenGL support.",
	URL: "http://github.com/aldehir/ut2004-patches",
}}

// Clients returns the UT2K4SERVER and UT2K4CLIENT mappings.
func Clients() []utmaster.Client {
	return []utmaster.Client{
		{Name: "UT2K4SERVER", GameID: GameID, Server: true, MOTD: DefaultMOTD, LatestVersion: LatestVersion,
			Packages: packages},
		{Name: "UT2K4CLIENT", GameID: GameID, MOTD: DefaultMOTD, CommunityMOTD: DefaultCommunityMOTD,
			LatestVersion: LatestVersion, Maps: communityMaps},
	}
}

// Package bf2142 is Battlefield 2142's FESL title: its port, partition and
// the entitlements upstream's web backend granted to every account.
// docs/games/bf2142/fesl.md describes it.
package bf2142

import (
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/fesl"
)

const (
	// GameID is the catalog game upstream's backend matched (1324, "stella").
	GameID = 1324
	// GameName is GameID's catalog gamename, used in the stats document.
	GameName = "stella"
	// FESLPort is the TCP port of upstream's FESL-bf2142 compose service.
	FESLPort = 18300
	// Partition values the client sends in GetObjectInventory and upstream's
	// ObjectInventoryRepository matched.
	Domain    = "eagames"
	Subdomain = "bf2142"
	Partition = "online_content"
	// BoosterPack is the Northern Strike object ID.
	BoosterPack = "bf2142_bp1"
)

// dateEntitled is upstream's defaultDate, 2008-05-01 08:30:52 (UTC on its hosts).
var dateEntitled = time.Date(2008, 5, 1, 8, 30, 52, 0, time.UTC)

// FESLOptions are the title's settings; the caller adds the messaging and
// theater hosts, the terms of service and the string crypter.
func FESLOptions() fesl.Options {
	return fesl.Options{
		Name:            "fesl-bf2142",
		GameID:          GameID,
		DomainPartition: Domain,
		SubDomain:       Subdomain,
		// GameFeatureRepository.cs: feature 2590 for every account.
		Features: []fesl.Feature{{ID: 2590, Status: 0}},
		// ObjectInventoryRepository.cs: two booster pack entitlements.
		Inventory: []fesl.Item{
			{Domain: Domain, Subdomain: Subdomain, Partition: Partition, ObjectID: BoosterPack, DateEntitled: dateEntitled, EntitleID: 114793868},
			{Domain: Domain, Subdomain: Subdomain, Partition: Partition, ObjectID: BoosterPack, DateEntitled: dateEntitled, EntitleID: 245445381},
		},
	}
}

package utmaster

import "time"

// Client is one client mapping (upstream utmaster.xml clientMapping): the
// name a game sends in its challenge reply and how the master treats it.
type Client struct {
	// Name is matched exactly ("UT2K4CLIENT", "UT2K4SERVER", "CLIENT", ...).
	Name string
	// GameID is the catalog game whose server list this client uses.
	GameID int
	// Server selects game-server mode (heartbeats) over game-client mode.
	Server bool
	// MOTD and CommunityMOTD are game-client texts; Options may override them.
	MOTD          string
	CommunityMOTD string
	// LatestVersion is the newest client build; servers running it get the
	// "latest version" flag in server lists.
	LatestVersion int
	// Packages are sent to game servers whose packages version is older.
	Packages []Package
	// Maps are community news entries sent to game clients.
	Maps []CommunityMap
}

// Package is one entry of the package-version list sent to game servers.
type Package struct {
	GUID    string
	MD5     string
	Version int
}

// CommunityMap is one community news entry (upstream community-map).
type CommunityMap struct {
	Version     int
	Name        string
	Description string
	URL         string
}

// Options are the service's settings.
type Options struct {
	// Clients are the client mappings, typically ut2004.Clients() and
	// ut2003.Clients().
	Clients []Client
	// MOTD, when set, replaces every mapping's MOTD.
	MOTD string
	// CommunityMOTD, when set, replaces every mapping's community MOTD.
	CommunityMOTD string
	// Challenge is the string sent on connect (default "111111111").
	Challenge string
	// IdleTimeout closes a silent connection (default 120s, upstream
	// UTMASTER_PING_TIME).
	IdleTimeout time.Duration
	// Expiry drops a server not heard from for this long (default 500s,
	// upstream MM_REDIS_EXPIRE_TIME).
	Expiry time.Duration
	// SweepInterval is how often Run looks for expired servers (default 30s).
	SweepInterval time.Duration
	// GamePort is the base of the hard-coded detected-ports reply (default
	// 7777, as upstream).
	GamePort int
}

func (o Options) withDefaults() Options {
	if o.Challenge == "" {
		o.Challenge = "111111111"
	}
	if o.IdleTimeout <= 0 {
		o.IdleTimeout = 120 * time.Second
	}
	if o.Expiry <= 0 {
		o.Expiry = 500 * time.Second
	}
	if o.SweepInterval <= 0 {
		o.SweepInterval = 30 * time.Second
	}
	if o.GamePort <= 0 {
		o.GamePort = 7777
	}
	return o
}

package natneg

import (
	"net/netip"

	nn "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/natneg"
)

// serverType is where an address was observed (natneg-helper NNServerType).
type serverType int

const (
	serverGP serverType = iota
	serverNN1
	serverNN2
	serverNN3
	serverIPPortProbe
	serverIPProbe
	serverPortProbe
)

func portServer(portType uint8) serverType {
	switch portType {
	case nn.PortNN1:
		return serverNN1
	case nn.PortNN2:
		return serverNN2
	case nn.PortNN3:
		return serverNN3
	}
	return serverGP
}

func portsMatch(expected uint16, infos ...*addrInfo) bool {
	for _, i := range infos {
		if i == nil || i.addr.Port() != expected {
			return false
		}
	}
	return true
}

// detectNAT classifies a client from its INIT and ERT ack addresses
// (NatNegResolver.detectNAT_Version2, used for every version).
func detectNAT(c *client) (nn.NATType, nn.Promiscuity, nn.MappingScheme) {
	natType, promiscuity, mapping := nn.UnknownNAT, nn.PromiscuityNotApplicable, nn.Unrecognized

	solicited := c.find(serverGP)
	if solicited == nil {
		solicited = c.find(serverNN1)
	}
	solicited2 := c.find(serverNN2)
	ipReply := c.find(serverIPProbe)
	ipPortReply := c.find(serverIPPortProbe)
	portReply := c.find(serverPortProbe)

	ipRestricted := ipReply == nil
	portRestricted := portReply == nil && ipPortReply == nil
	publicIsPrivate := solicited != nil && c.private.IsValid() && c.private.Addr() == solicited.addr.Addr()

	switch {
	case !portRestricted && !ipRestricted && publicIsPrivate:
		natType = nn.NoNAT
	case publicIsPrivate:
		natType = nn.FirewallOnly
	case solicited != nil && solicited2 != nil && solicited.addr.Addr() != solicited2.addr.Addr():
		// Upstream compares the two observed IPs, not ports (docs/services/natneg.md).
		natType = nn.Symmetric
	case portRestricted:
		natType = nn.PortRestrictedCone
	case ipRestricted:
		natType = nn.RestrictedCone
	default:
		natType = nn.FullCone
	}

	var solicitedPort, privatePort uint16
	if solicited != nil {
		solicitedPort = solicited.addr.Port()
	}
	if c.private.IsValid() {
		privatePort = c.private.Port()
	}
	switch {
	case portsMatch(privatePort, solicited, solicited2, ipPortReply, ipReply, portReply):
		mapping = nn.PrivateAsPublic
	case portsMatch(solicitedPort, solicited2, ipPortReply, ipReply, portReply):
		mapping = nn.ConsistentPort
	case portsMatch(privatePort, solicited) && portsMatch(privatePort+1, solicited2):
		mapping = nn.Mixed
	}
	return natType, promiscuity, mapping
}

// resolveNAT is the endpoint the peer is told to reach the client at: its
// game-socket INIT source when it uses the game port, else its NN1 source.
func resolveNAT(c *client) netip.AddrPort {
	typ := serverNN1
	if c.useGamePort {
		typ = serverGP
	}
	if root := c.find(typ); root != nil {
		return root.addr
	}
	return netip.AddrPort{}
}

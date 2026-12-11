package natneg

// Ports of natneg-helper's NatNegResolver_test.go.

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"

	nn "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/natneg"
)

// resolverClient builds a version 2 game-port client whose INITs came from
// public (GP, NN1, NN2, NN3, NN3 again) and whose probes answered.
func resolverClient(private string, public []string, probes ...serverType) *client {
	c := &client{version: 2, useGamePort: true, gotClient: true, private: netip.MustParseAddrPort(private)}
	for i, typ := range []serverType{serverGP, serverNN1, serverNN2, serverNN3, serverNN3} {
		a := addrInfo{typ: typ, addr: netip.MustParseAddrPort(public[min(i, len(public)-1)])}
		c.inits = append(c.inits, a)
	}
	for _, typ := range probes {
		c.erts = append(c.erts, addrInfo{typ: typ, addr: netip.MustParseAddrPort(public[0])})
	}
	return c
}

var allProbes = []serverType{serverIPPortProbe, serverIPProbe, serverPortProbe}

func TestResolverNoNAT(t *testing.T) {
	c := resolverClient("198.51.100.25:6500", []string{"198.51.100.25:6500"}, allProbes...)
	natType, _, mapping := detectNAT(c)
	assert.Equal(t, nn.NoNAT, natType)
	assert.Equal(t, nn.PrivateAsPublic, mapping)
}

func TestResolverFirewallOnly(t *testing.T) {
	natType, _, _ := detectNAT(resolverClient("198.51.100.25:6500", []string{"198.51.100.25:6500"}))
	assert.Equal(t, nn.FirewallOnly, natType)
}

func TestResolverFullCone(t *testing.T) {
	natType, _, _ := detectNAT(resolverClient("192.0.2.55:6500", []string{"198.51.100.25:6500"}, allProbes...))
	assert.Equal(t, nn.FullCone, natType)
}

func TestResolverSymmetric(t *testing.T) {
	c := resolverClient("192.0.2.55:6500", []string{"198.51.100.25:6500", "198.51.100.65:6500",
		"198.51.100.5:6500", "198.51.100.185:6500", "198.51.100.195:6500"}, allProbes...)
	natType, _, _ := detectNAT(c)
	assert.Equal(t, nn.Symmetric, natType, "upstream calls differing NN1 and NN2 source IPs symmetric")
}

func TestResolverPortRestrictedCone(t *testing.T) {
	c := resolverClient("192.0.2.55:6500", []string{"198.51.100.25:6500"}, serverIPProbe)
	natType, _, mapping := detectNAT(c)
	assert.Equal(t, nn.PortRestrictedCone, natType)
	assert.Equal(t, nn.Unrecognized, mapping, "a missing probe reply never matches")
}

func TestResolverRestrictedCone(t *testing.T) {
	natType, _, _ := detectNAT(resolverClient("192.0.2.55:6500", []string{"198.51.100.25:6500"}, serverPortProbe))
	assert.Equal(t, nn.RestrictedCone, natType)
}

func TestResolveUsesGamePortSource(t *testing.T) {
	c := resolverClient("192.0.2.55:6500", []string{"198.51.100.25:6500", "198.51.100.25:7000"})
	assert.Equal(t, netip.MustParseAddrPort("198.51.100.25:6500"), resolveNAT(c))
	c.useGamePort = false
	assert.Equal(t, netip.MustParseAddrPort("198.51.100.25:7000"), resolveNAT(c))
}

package natneg

import (
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestAdaptiveMemory(t *testing.T) {
	m := newAdaptiveMemory()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := newPairKey(netip.MustParseAddr("203.0.113.2"), netip.MustParseAddr("198.51.100.1"))
	assert.Equal(t, key, newPairKey(netip.MustParseAddr("198.51.100.1"), netip.MustParseAddr("203.0.113.2")))
	assert.Empty(t, m.signal(key))

	m.attempt(now, key, 10)
	assert.Equal(t, signalRetry, m.signal(key))
	m.report(now, 10, 0)
	m.report(now, 10, 1)
	assert.Equal(t, signalRetry, m.signal(key), "only nr_pingtimeout counts as a failure")
	m.report(now, 99, reportPingTimeout)
	assert.Equal(t, signalRetry, m.signal(key), "unknown cookie")
	m.report(now, 10, reportPingTimeout)
	assert.Equal(t, signalReport, m.signal(key))

	m.expire(now.Add(9*time.Minute), 10*time.Minute)
	assert.Equal(t, signalReport, m.signal(key))
	m.expire(now.Add(10*time.Minute), 10*time.Minute)
	assert.Empty(t, m.signal(key))
	assert.Empty(t, m.cookies)
}

func TestSymmetricMappingNeedsTwoServerSockets(t *testing.T) {
	d1, d2 := &driver{}, &driver{}
	c := &client{inits: []addrInfo{
		{typ: serverNN1, addr: netip.MustParseAddrPort("198.51.100.1:5000"), drv: d1},
		{typ: serverNN2, addr: netip.MustParseAddrPort("198.51.100.1:5001"), drv: d1},
	}}
	assert.False(t, symmetricMapping(c), "one server socket: ports say nothing")
	c.inits[1].drv = d2
	assert.True(t, symmetricMapping(c))
	c.inits[1].addr = netip.MustParseAddrPort("198.51.100.1:5000")
	assert.False(t, symmetricMapping(c))
}

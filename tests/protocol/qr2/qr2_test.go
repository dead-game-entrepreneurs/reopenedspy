package qr2_test

import (
	"math/rand/v2"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/qr2"
)

func TestChallenge(t *testing.T) {
	from := netip.MustParseAddrPort("192.0.2.1:6500")
	rng := rand.New(rand.NewPCG(1, 2))
	for range 50 {
		c := qr2.NewChallenge(rng, from, false)
		require.Len(t, c, qr2.ChallengeLen)
		assert.Equal(t, "C0000201"+"1964", c[8:])
		assert.Contains(t, "01234567", c[6:7])
		assert.Contains(t, "0123456789abcdef", c[7:8])
		q := qr2.NewChallenge(rng, from, true)
		assert.Contains(t, "89abcdef", q[6:7])
	}
}

func TestParseHeartbeat(t *testing.T) {
	body := []byte("hostname\x00alpha\x00password\x00\x00hostname\x00dup\x00numplayers\x002\x00\x00" +
		"\x00\x02player_\x00score_\x00\x00one\x001\x00two\x00\x00" +
		"\x00\x01team_t\x00\x00red\x00")
	hb := qr2.ParseHeartbeat(body)
	assert.Equal(t, map[string]string{"hostname": "alpha", "numplayers": "2"}, hb.Keys)
	assert.Equal(t, []string{"hostname", "numplayers"}, hb.Order)
	require.Len(t, hb.Players, 2)
	assert.Equal(t, map[string]string{"player_": "one", "score_": "1"}, hb.Players[0])
	assert.Equal(t, map[string]string{"player_": "two"}, hb.Players[1])
	require.Len(t, hb.Teams, 1)
	assert.Equal(t, "red", hb.Teams[0]["team_t"])
}

func TestPackets(t *testing.T) {
	k := qr2.Key{1, 2, 3, 4}
	assert.Equal(t, []byte{0xfe, 0xfd, 0x01, 1, 2, 3, 4, 'a', 'b', 0}, qr2.ChallengePacket(k, "ab"))
	assert.Equal(t, []byte{0xfe, 0xfd, 0x04, 1, 2, 3, 4, 1, 'x', 0}, qr2.ErrorPacket(k, 1, "x"))
	assert.Equal(t, []byte{0xfe, 0xfd, 0x0a, 1, 2, 3, 4}, qr2.RegisteredPacket(k))
	assert.Equal(t, []byte{0xfe, 0xfd, 0x08, 1, 2, 3, 4, 0x78, 0x56, 0x34, 0x12}, qr2.KeepalivePacket(k, 0x12345678))
	assert.Equal(t, []byte{0xfe, 0xfd, 0x09, 0, 0, 0, 2}, qr2.AvailablePacket(2))
	assert.Equal(t, []byte{0xfe, 0xfd, 0x06, 1, 2, 3, 4, 9, 0, 0, 0, 'm'}, qr2.ClientMessagePacket(k, 9, []byte("m")))
	assert.Len(t, qr2.QueryPacket(), 11)
	assert.Equal(t, []byte{0xfe, 0xfd, 0x09, 0, 0, 0, 0}, qr2.PrequeryPacket())
	assert.Equal(t, uint32(0x04030201), k.Uint32())
}

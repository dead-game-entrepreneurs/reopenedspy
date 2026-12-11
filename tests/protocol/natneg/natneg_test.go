package natneg_test

import (
	"encoding/hex"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	nn "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/natneg"
)

func unhex(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

const magic = "fdfc1e666ab2"

func TestParseInitVersion3(t *testing.T) {
	// magic, v3, INIT, cookie 0x01020304, NN2, client 1, game port, 192.0.2.7:6500, "gmtest\0"
	b := unhex(t, magic+"03"+"00"+"01020304"+"02"+"01"+"01"+"c0000207"+"1964"+hex.EncodeToString([]byte("gmtest\x00")))
	p, err := nn.Parse(b)
	require.NoError(t, err)
	assert.Equal(t, uint8(3), p.Version)
	assert.Equal(t, nn.Init, p.Type)
	assert.Equal(t, uint32(0x01020304), p.Cookie)
	assert.Equal(t, nn.InitBody{PortType: nn.PortNN2, ClientIndex: 1, UseGamePort: 1,
		Local: netip.MustParseAddrPort("192.0.2.7:6500"), Gamename: "gmtest"}, p.Init)
}

func TestParseInitVersion1HasNoAddressOrGamename(t *testing.T) {
	p, err := nn.Parse(unhex(t, magic+"01"+"00"+"00000009"+"01"+"00"+"00"+hex.EncodeToString([]byte("x\x00"))))
	require.NoError(t, err)
	assert.Equal(t, nn.PortNN1, p.Init.PortType)
	assert.Equal(t, netip.MustParseAddrPort("0.0.0.0:0"), p.Init.Local)
	assert.Empty(t, p.Init.Gamename)
	assert.Len(t, nn.Packet{Version: 1, Type: nn.InitAck}.Marshal(), 15)
}

func TestParseRejects(t *testing.T) {
	_, err := nn.Parse(unhex(t, magic+"03"+"00"+"00000001"))
	assert.ErrorIs(t, err, nn.ErrShort, "INIT without its body")
	_, err = nn.Parse(unhex(t, "fdfc1e666ab3"+"03"+"0a"+"00000001"))
	assert.ErrorIs(t, err, nn.ErrMagic)
	_, err = nn.Parse(unhex(t, magic+"03"))
	assert.ErrorIs(t, err, nn.ErrShort)
}

func TestAddressCheckAndERTAckBodiesAreIgnored(t *testing.T) {
	// Upstream's packetSizeFromType has no size for these two, so it never reads their bodies.
	for _, typ := range []string{"0a", "03"} {
		p, err := nn.Parse(unhex(t, magic+"03"+typ+"00000005"+"030101c00002071964"))
		require.NoError(t, err)
		assert.Equal(t, nn.InitBody{}, p.Init)
		assert.Equal(t, uint32(5), p.Cookie)
	}
}

func TestMarshalConnect(t *testing.T) {
	p := nn.Packet{Version: 3, Type: nn.Connect, Cookie: 0xa0b0c0d0, Connect: nn.ConnectBody{
		Remote: netip.MustParseAddrPort("203.0.113.9:27900"), GotYourData: 1, Finished: nn.FinishedNoError}}
	assert.Equal(t, magic+"03"+"05"+"a0b0c0d0"+"cb007109"+"6cfc"+"01"+"00", hex.EncodeToString(p.Marshal()))
}

func TestMarshalAddressReply(t *testing.T) {
	p := nn.Packet{Version: 3, Type: nn.AddressReply, Cookie: 7, Init: nn.InitBody{
		Local: netip.MustParseAddrPort("198.51.100.4:1234")}}
	assert.Equal(t, magic+"03"+"0b"+"00000007"+"000000"+"c6336404"+"04d2", hex.EncodeToString(p.Marshal()))
}

func TestReportRoundTrip(t *testing.T) {
	game := hex.EncodeToString([]byte("gmtest"))
	for len(game) < 100 {
		game += "00"
	}
	raw := magic + "04" + "0d" + "00000063" + "01" + "00" + "03" + "04000000" + "02000000" + game
	p, err := nn.Parse(unhex(t, raw))
	require.NoError(t, err)
	assert.Equal(t, nn.PortRestrictedCone, p.Report.NATType)
	assert.Equal(t, nn.ConsistentPort, p.Report.MappingScheme)
	assert.Equal(t, uint8(3), p.Report.NegResult)
	assert.Equal(t, "gmtest", p.Report.Game())
	assert.Equal(t, raw, hex.EncodeToString(p.Marshal()))
	assert.Len(t, p.Marshal(), 73)
}

func TestPreinitRoundTrip(t *testing.T) {
	raw := magic + "04" + "0f" + "00000001" + "01" + "00" + "deadbeef"
	p, err := nn.Parse(unhex(t, raw))
	require.NoError(t, err)
	assert.Equal(t, [4]byte{0xde, 0xad, 0xbe, 0xef}, p.Preinit.ClientID)
	assert.Equal(t, raw, hex.EncodeToString(p.Marshal()))
}

func TestMarshalInitAppendsGamename(t *testing.T) {
	p := nn.Packet{Version: 3, Type: nn.Init, Cookie: 1, Init: nn.InitBody{PortType: nn.PortNN1,
		Local: netip.MustParseAddrPort("192.0.2.7:6500"), Gamename: "gmtest"}}
	got, err := nn.Parse(p.Marshal())
	require.NoError(t, err)
	assert.Equal(t, p, got)
	p.Version = 1
	assert.Len(t, p.Marshal(), 15, "version 1 carries no gamename")
}

func TestBodySizes(t *testing.T) {
	assert.Equal(t, 9, nn.BodySize(nn.Init, 2))
	assert.Equal(t, 3, nn.BodySize(nn.ERTTest, 1))
	assert.Equal(t, 8, nn.BodySize(nn.ConnectPing, 3))
	assert.Equal(t, 61, nn.BodySize(nn.ReportAck, 3))
	assert.Equal(t, 6, nn.BodySize(nn.PreinitAck, 3))
	assert.Equal(t, 0, nn.BodySize(nn.BackupTest, 3))
}

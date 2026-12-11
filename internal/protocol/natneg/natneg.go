// Package natneg is the GameSpy NAT negotiation wire format: a 12-byte header
// and a fixed body per packet type (docs/services/natneg.md).
package natneg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
)

// Magic starts every packet.
const Magic = "\xfd\xfc\x1e\x66\x6a\xb2"

// HeaderSize is magic, version, type and cookie.
const HeaderSize = 12

// Type is a packet type.
type Type uint8

// Packet types (structs.h).
const (
	Init         Type = 0
	InitAck      Type = 1
	ERTTest      Type = 2
	ERTAck       Type = 3
	StateUpdate  Type = 4
	Connect      Type = 5
	ConnectAck   Type = 6
	ConnectPing  Type = 7
	BackupTest   Type = 8
	BackupAck    Type = 9
	AddressCheck Type = 10
	AddressReply Type = 11
	NatifyReq    Type = 12
	Report       Type = 13
	ReportAck    Type = 14
	Preinit      Type = 15
	PreinitAck   Type = 16
)

var typeNames = [...]string{"init", "init_ack", "ert_test", "ert_ack", "state_update", "connect", "connect_ack",
	"connect_ping", "backup_test", "backup_ack", "address_check", "address_reply", "natify_request", "report",
	"report_ack", "preinit", "preinit_ack"}

func (t Type) String() string {
	if int(t) < len(typeNames) {
		return typeNames[t]
	}
	return fmt.Sprintf("type_%d", uint8(t))
}

// Port types: which socket an INIT came from and which server it went to.
const (
	PortGame uint8 = 0
	PortNN1  uint8 = 1
	PortNN2  uint8 = 2
	PortNN3  uint8 = 3
)

// CONNECT finished values.
const (
	FinishedNoError      uint8 = 0
	FinishedDeadbeat     uint8 = 1
	FinishedInitTimedOut uint8 = 2
)

// PREINIT states.
const (
	PreinitWaitingForClient  uint8 = 0
	PreinitWaitingForMatchup uint8 = 1
	PreinitReady             uint8 = 2
)

// NATType is the SDK's NatType, as carried in REPORT.
type NATType uint32

const (
	NoNAT NATType = iota
	FirewallOnly
	FullCone
	RestrictedCone
	PortRestrictedCone
	Symmetric
	UnknownNAT
)

var natNames = [...]string{"no_nat", "firewall_only", "full_cone", "restricted_cone", "port_restricted_cone",
	"symmetric", "unknown"}

func (n NATType) String() string {
	if int(n) < len(natNames) {
		return natNames[n]
	}
	return fmt.Sprintf("nat_%d", uint32(n))
}

// Promiscuity is the SDK's NatPromiscuity.
type Promiscuity uint32

const (
	Promiscuous Promiscuity = iota
	NotPromiscuous
	PortPromiscuous
	IPPromiscuous
	PromiscuityNotApplicable
)

// MappingScheme is the SDK's NatMappingScheme.
type MappingScheme uint32

const (
	Unrecognized MappingScheme = iota
	PrivateAsPublic
	ConsistentPort
	Incremental
	Mixed
)

var mappingNames = [...]string{"unrecognized", "private_as_public", "consistent_port", "incremental", "mixed"}

func (m MappingScheme) String() string {
	if int(m) < len(mappingNames) {
		return mappingNames[m]
	}
	return fmt.Sprintf("mapping_%d", uint32(m))
}

// Body sizes after the header (packetSizeFromType).
const (
	initBody    = 9
	initBodyV1  = 3
	connectBody = 8
	reportBody  = 61
	preinitBody = 6
	gamenameLen = 50
)

// BodySize is the body length upstream reads and writes for t at version;
// 0 for the others, including ADDRESS_CHECK and ERT_ACK, whose bodies it skips.
func BodySize(t Type, version uint8) int {
	switch t {
	case Preinit, PreinitAck:
		return preinitBody
	case AddressReply, NatifyReq, ERTTest, Init, InitAck, ConnectAck:
		if version == 1 {
			return initBodyV1
		}
		return initBody
	case ConnectPing, Connect:
		return connectBody
	case Report, ReportAck:
		return reportBody
	}
	return 0
}

// InitBody is the body of INIT, INIT_ACK, ERT_TEST, CONNECT_ACK, ADDRESS_REPLY
// and NATIFY_REQUEST. Version 1 stops after UseGamePort.
type InitBody struct {
	PortType    uint8
	ClientIndex uint8
	UseGamePort uint8
	// Local is the client's private address (network byte order on the wire).
	Local netip.AddrPort
	// Gamename follows an INIT of version 2 and later, NUL-terminated.
	Gamename string
}

// ConnectBody is the body of CONNECT and CONNECT_PING.
type ConnectBody struct {
	Remote      netip.AddrPort
	GotYourData uint8
	Finished    uint8
}

// ReportBody is REPORT's body. NAT type and mapping are the SDK's enums as
// 32-bit little-endian values; Gamename is a NUL-padded 50-byte field.
type ReportBody struct {
	PortType      uint8
	ClientIndex   uint8
	NegResult     uint8
	NATType       NATType
	MappingScheme MappingScheme
	Gamename      [gamenameLen]byte
}

// Game returns the gamename up to its first NUL.
func (r ReportBody) Game() string {
	for i, b := range r.Gamename {
		if b == 0 {
			return string(r.Gamename[:i])
		}
	}
	return string(r.Gamename[:])
}

// PreinitBody is PREINIT's body; ClientID is echoed as its raw bytes.
type PreinitBody struct {
	ClientIndex uint8
	State       uint8
	ClientID    [4]byte
}

// Packet is one datagram. Only the body matching Type is meaningful.
type Packet struct {
	Version uint8
	Type    Type
	// Cookie is big-endian on the wire.
	Cookie  uint32
	Init    InitBody
	Connect ConnectBody
	Report  ReportBody
	Preinit PreinitBody
}

// Errors from Parse.
var (
	ErrMagic = errors.New("natneg: bad magic")
	ErrShort = errors.New("natneg: short packet")
)

// Parse decodes a datagram. A body shorter than its type needs is ErrShort;
// a body upstream never reads (BodySize 0) is ignored and left zero.
func Parse(b []byte) (Packet, error) {
	var p Packet
	if len(b) < HeaderSize {
		return p, ErrShort
	}
	if string(b[:6]) != Magic {
		return p, ErrMagic
	}
	p.Version, p.Type, p.Cookie = b[6], Type(b[7]), binary.BigEndian.Uint32(b[8:12])
	body := b[HeaderSize:]
	n := BodySize(p.Type, p.Version)
	if len(body) < n {
		return p, fmt.Errorf("%w: %s needs %d body bytes, got %d", ErrShort, p.Type, n, len(body))
	}
	switch p.Type {
	case Init, InitAck, ERTTest, ConnectAck, AddressReply, NatifyReq:
		p.Init = parseInit(body, n)
		if p.Type == Init && p.Version > 1 {
			p.Init.Gamename = nts(body[n:])
		}
	case Connect, ConnectPing:
		p.Connect = ConnectBody{
			Remote:      netip.AddrPortFrom(netip.AddrFrom4([4]byte(body[0:4])), binary.BigEndian.Uint16(body[4:6])),
			GotYourData: body[6], Finished: body[7],
		}
	case Report, ReportAck:
		p.Report = ReportBody{PortType: body[0], ClientIndex: body[1], NegResult: body[2],
			NATType:       NATType(binary.LittleEndian.Uint32(body[3:7])),
			MappingScheme: MappingScheme(binary.LittleEndian.Uint32(body[7:11]))}
		copy(p.Report.Gamename[:], body[11:61])
	case Preinit, PreinitAck:
		p.Preinit = PreinitBody{ClientIndex: body[0], State: body[1], ClientID: [4]byte(body[2:6])}
	}
	return p, nil
}

func parseInit(body []byte, n int) InitBody {
	in := InitBody{PortType: body[0], ClientIndex: body[1], UseGamePort: body[2]}
	if n == initBody {
		in.Local = netip.AddrPortFrom(netip.AddrFrom4([4]byte(body[3:7])), binary.BigEndian.Uint16(body[7:9]))
	} else {
		in.Local = netip.AddrPortFrom(netip.IPv4Unspecified(), 0)
	}
	return in
}

func nts(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

func addr4(ap netip.AddrPort) [4]byte {
	if a := ap.Addr().Unmap(); a.Is4() {
		return a.As4()
	}
	return [4]byte{}
}

// Marshal encodes the header and BodySize(Type, Version) body bytes, as
// upstream's SendPacket does, then an INIT's gamename (version 2 and later).
func (p Packet) Marshal() []byte {
	n := BodySize(p.Type, p.Version)
	b := make([]byte, HeaderSize+n)
	copy(b, Magic)
	b[6], b[7] = p.Version, uint8(p.Type)
	binary.BigEndian.PutUint32(b[8:12], p.Cookie)
	body := b[HeaderSize:]
	switch p.Type {
	case Init, InitAck, ERTTest, ConnectAck, AddressReply, NatifyReq:
		body[0], body[1], body[2] = p.Init.PortType, p.Init.ClientIndex, p.Init.UseGamePort
		if n == initBody {
			ip := addr4(p.Init.Local)
			copy(body[3:7], ip[:])
			binary.BigEndian.PutUint16(body[7:9], p.Init.Local.Port())
		}
	case Connect, ConnectPing:
		ip := addr4(p.Connect.Remote)
		copy(body[0:4], ip[:])
		binary.BigEndian.PutUint16(body[4:6], p.Connect.Remote.Port())
		body[6], body[7] = p.Connect.GotYourData, p.Connect.Finished
	case Report, ReportAck:
		r := p.Report
		body[0], body[1], body[2] = r.PortType, r.ClientIndex, r.NegResult
		binary.LittleEndian.PutUint32(body[3:7], uint32(r.NATType))
		binary.LittleEndian.PutUint32(body[7:11], uint32(r.MappingScheme))
		copy(body[11:61], r.Gamename[:])
	case Preinit, PreinitAck:
		body[0], body[1] = p.Preinit.ClientIndex, p.Preinit.State
		copy(body[2:6], p.Preinit.ClientID[:])
	}
	if p.Type == Init && p.Version > 1 {
		b = append(append(b, p.Init.Gamename...), 0)
	}
	return b
}

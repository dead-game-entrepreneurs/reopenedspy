// Package qr2 is the GameSpy query-and-reporting version 2 wire format
// (UDP 27900): packet types, the heartbeat body, reply framing and the
// registration challenge (upstream qr/server/v2.h, qr/tasks/Heartbeat.cpp).
package qr2

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"strings"
)

// Reply magic, the first two bytes of every server-to-game packet.
const (
	Magic1 = 0xFE
	Magic2 = 0xFD
)

// Packet types. Game-to-master packets carry no magic.
const (
	Query            = 0x00 // master -> game (prober)
	Challenge        = 0x01 // master -> game; game -> master: challenge response
	Echo             = 0x02
	Heartbeat        = 0x03 // game -> master
	AddError         = 0x04 // master -> game
	EchoResponse     = 0x05
	ClientMessage    = 0x06 // master -> game
	ClientMsgAck     = 0x07 // game -> master
	Keepalive        = 0x08 // both directions
	Available        = 0x09 // game -> master; master -> game: reply
	PrequeryVerify   = 0x09 // master -> game (prober)
	ClientRegistered = 0x0A // master -> game
)

// InstanceKeyLen is the game's 4-byte instance key after the packet type.
const InstanceKeyLen = 4

// ChallengeLen is the generated challenge's length (V2_CHALLENGE_LEN).
const ChallengeLen = 20

// Key is a game's instance key, kept as the 4 bytes it sent.
type Key [InstanceKeyLen]byte

// Uint32 is the key as upstream logged and stored it (little-endian).
func (k Key) Uint32() uint32 { return binary.LittleEndian.Uint32(k[:]) }

// NewChallenge generates a registration challenge (docs/services/qr.md);
// rng nil uses the global source.
func NewChallenge(rng *rand.Rand, from netip.AddrPort, queryChallenge bool) string {
	intn := rand.IntN
	if rng != nil {
		intn = rng.IntN
	}
	const alnum = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	const hex = "0123456789abcdef"
	var b strings.Builder
	for range 6 {
		b.WriteByte(alnum[intn(len(alnum))])
	}
	if queryChallenge {
		b.WriteByte(hex[intn(8)+8])
	} else {
		b.WriteByte(hex[intn(8)])
	}
	b.WriteByte(hex[intn(16)])
	ip := from.Addr().Unmap().As4()
	fmt.Fprintf(&b, "%08X%04X", binary.BigEndian.Uint32(ip[:]), from.Port())
	return b.String()
}

// Reader reads fields the way upstream's OS::Buffer does: reads past the
// end return zero values instead of failing.
type Reader struct {
	b []byte
	i int
}

// NewReader reads b.
func NewReader(b []byte) *Reader { return &Reader{b: b} }

// Remaining is the number of unread bytes.
func (r *Reader) Remaining() int { return len(r.b) - r.i }

// Byte reads one byte, or 0.
func (r *Reader) Byte() byte {
	if r.Remaining() < 1 {
		return 0
	}
	r.i++
	return r.b[r.i-1]
}

// Uint16BE reads a big-endian 16-bit value, or 0.
func (r *Reader) Uint16BE() uint16 {
	if r.Remaining() < 2 {
		return 0
	}
	r.i += 2
	return binary.BigEndian.Uint16(r.b[r.i-2:])
}

// Bytes reads n bytes, or nil (consuming nothing) when fewer remain.
func (r *Reader) Bytes(n int) []byte {
	if r.Remaining() < n {
		return nil
	}
	r.i += n
	return r.b[r.i-n : r.i]
}

// String reads a NUL-terminated string; a missing NUL ends at the buffer.
func (r *Reader) String() string {
	if r.Remaining() < 1 {
		return ""
	}
	rest := r.b[r.i:]
	n := 0
	for n < len(rest) && rest[n] != 0 {
		n++
	}
	r.i = min(r.i+n+1, len(r.b))
	return string(rest[:n])
}

// Rest returns the unread bytes.
func (r *Reader) Rest() []byte {
	out := r.b[r.i:]
	r.i = len(r.b)
	return out
}

// HeartbeatBody is a parsed heartbeat after the type and instance key.
type HeartbeatBody struct {
	// Keys are the server keys; the first value of a key wins and keys
	// with empty values are dropped.
	Keys map[string]string
	// Order lists Keys in arrival order (for logs).
	Order []string
	// Players and Teams are per-index key-value rows; team keys end in
	// "_t", every other row key is a player key.
	Players, Teams []map[string]string
}

// IsTeamKey reports a team key (upstream isTeamString).
func IsTeamKey(k string) bool { return strings.HasSuffix(k, "_t") }

// ParseHeartbeat parses a heartbeat body (upstream handle_v2_heartbeat).
func ParseHeartbeat(body []byte) HeartbeatBody {
	r := NewReader(body)
	hb := HeartbeatBody{Keys: map[string]string{}}
	var key string
	for i := 0; ; i++ {
		if i%2 == 0 {
			key = r.String()
			if key == "" {
				break
			}
			continue
		}
		value := r.String()
		if value == "" {
			continue
		}
		if _, dup := hb.Keys[key]; !dup {
			hb.Keys[key] = value
			hb.Order = append(hb.Order, key)
		}
	}
	for {
		rows := int(r.Uint16BE())
		if rows == 0 || r.Remaining() <= 3 {
			break
		}
		var names []string
		for r.Remaining() > 0 {
			n := r.String()
			if n == "" {
				break
			}
			names = append(names, n)
		}
		row := 0
		for i, left := 0, rows*len(names); left > 0; left-- {
			name := names[i]
			v := r.String()
			if IsTeamKey(name) {
				hb.Teams = setRow(hb.Teams, row, name, v)
			} else {
				hb.Players = setRow(hb.Players, row, name, v)
			}
			i++
			if i >= len(names) {
				row++
				i = 0
			}
		}
	}
	return hb
}

func setRow(rows []map[string]string, row int, name, v string) []map[string]string {
	for len(rows) <= row {
		rows = append(rows, map[string]string{})
	}
	if v != "" {
		rows[row][name] = v
	}
	return rows
}

func header(t byte, key Key) []byte {
	return []byte{Magic1, Magic2, t, key[0], key[1], key[2], key[3]}
}

// ChallengePacket asks the game to answer challenge.
func ChallengePacket(key Key, challenge string) []byte {
	return append(append(header(Challenge, key), challenge...), 0)
}

// ErrorPacket reports an error (always code 1 upstream).
func ErrorPacket(key Key, code byte, msg string) []byte {
	return append(append(append(header(AddError, key), code), msg...), 0)
}

// RegisteredPacket confirms a valid challenge response.
func RegisteredPacket(key Key) []byte { return header(ClientRegistered, key) }

// KeepalivePacket answers a keepalive with the Unix time (little-endian).
func KeepalivePacket(key Key, unix uint32) []byte {
	return binary.LittleEndian.AppendUint32(header(Keepalive, key), unix)
}

// AvailablePacket answers an availability check: 0 available, 1
// unavailable, 2 temporarily unavailable (big-endian).
func AvailablePacket(status uint32) []byte {
	return binary.BigEndian.AppendUint32([]byte{Magic1, Magic2, Available}, status)
}

// ClientMessagePacket carries a message from a server browser; the game
// acknowledges id (little-endian) with ClientMsgAck.
func ClientMessagePacket(key Key, id uint32, data []byte) []byte {
	return append(binary.LittleEndian.AppendUint32(header(ClientMessage, key), id), data...)
}

// QueryPacket is the prober's full query (qr.service ServerProber.Query).
func QueryPacket() []byte {
	return []byte{Magic1, Magic2, Query, 0, 0, 0, 0, 0xff, 0, 0, 0}
}

// PrequeryPacket is the prober's IP-verify query for query-challenge games.
func PrequeryPacket() []byte {
	return []byte{Magic1, Magic2, PrequeryVerify, 0, 0, 0, 0}
}

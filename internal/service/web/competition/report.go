package competition

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"unicode/utf8"
)

// DIMERecord is one record of a DIME message.
type DIMERecord struct {
	ID, Type string
	Data     []byte
}

var errShort = errors.New("competition: short read")

type reader struct {
	b   []byte
	off int
}

// raw reads up to n bytes; like Python's read it returns fewer at the end.
func (r *reader) raw(n int) []byte {
	if n < 0 {
		n = 0
	}
	end := min(r.off+n, len(r.b))
	out := r.b[r.off:end]
	r.off = end
	return out
}

func (r *reader) exact(n int) ([]byte, error) {
	b := r.raw(n)
	if len(b) != n {
		return nil, errShort
	}
	return b, nil
}

func (r *reader) u8() (byte, error) {
	b, err := r.exact(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (r *reader) u16() (uint16, error) {
	b, err := r.exact(2)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(b), nil
}

func (r *reader) u32() (uint32, error) {
	b, err := r.exact(4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b), nil
}

func (r *reader) str(n int) (string, error) {
	b := r.raw(n)
	if !utf8.Valid(b) {
		return "", errors.New("competition: invalid UTF-8")
	}
	return string(b), nil
}

// ParseDIME parses records with standard padding; upstream padding (always
// 1-4 bytes, options ignored) is the fallback when that yields no XML.
func ParseDIME(b []byte, upstream bool) ([]DIMERecord, error) {
	r := &reader{b: b}
	var out []DIMERecord
	pad := func(n int) int { return (4 - n%4) % 4 }
	for {
		if _, err := r.u8(); err != nil {
			break
		}
		if _, err := r.u8(); err != nil {
			break
		}
		optLen, err1 := r.u16()
		idLen, err2 := r.u16()
		typeLen, err3 := r.u16()
		dataLen, err4 := r.u32()
		if errors.Join(err1, err2, err3, err4) != nil {
			break
		}
		var rec DIMERecord
		var err error
		if upstream {
			offset := 12
			if rec.ID, err = r.str(int(idLen)); err != nil {
				return nil, err
			}
			offset += int(idLen)
			r.raw(4 - offset%4)
			offset += 4 - offset%4
			if rec.Type, err = r.str(int(typeLen)); err != nil {
				return nil, err
			}
			offset += int(typeLen)
			r.raw(4 - offset%4)
			offset += 4 - offset%4
			rec.Data = r.raw(int(dataLen))
			offset += int(dataLen)
			r.raw(4 - offset%4)
		} else {
			r.raw(int(optLen) + pad(int(optLen)))
			if rec.ID, err = r.str(int(idLen)); err != nil {
				return nil, err
			}
			r.raw(pad(int(idLen)))
			if rec.Type, err = r.str(int(typeLen)); err != nil {
				return nil, err
			}
			r.raw(pad(int(typeLen)))
			rec.Data = r.raw(int(dataLen))
			r.raw(pad(int(dataLen)))
		}
		out = append(out, rec)
	}
	return out, nil
}

// Report key types (ScDataType).
const (
	typeInt32  = 0
	typeInt16  = 1
	typeByte   = 2
	typeString = 3
	typeFloat  = 4
)

// ParseReport decodes an ATLAS report blob into upstream's JSON shape
// (modules/ScReportParser.py).
func ParseReport(b []byte) (map[string]any, error) {
	r := &reader{b: b}
	var hdr [6]uint32
	var err error
	if hdr[0], err = r.u32(); err != nil { // protocol version
		return nil, err
	}
	if hdr[1], err = r.u32(); err != nil { // developer version
		return nil, err
	}
	r.raw(16) // checksum
	var counts [8]uint16
	if _, err = r.u32(); err != nil { // game status
		return nil, err
	}
	if _, err = r.u32(); err != nil { // flags
		return nil, err
	}
	for i := range 6 {
		if counts[i], err = r.u16(); err != nil {
			return nil, err
		}
	}
	for range 6 { // section lengths
		if _, err = r.u32(); err != nil {
			return nil, err
		}
	}
	players, teams, gameKeys := int(counts[0]), int(counts[1]), int(counts[2])
	roster := []any{}
	for range players {
		id := hex.EncodeToString(r.raw(16))
		team, err := r.u32()
		if err != nil {
			return nil, err
		}
		roster = append(roster, map[string]any{"connection_id": id, "team": team})
	}
	auth := []any{}
	for range players {
		auth = append(auth, map[string]any{"auth_data": hex.EncodeToString(r.raw(16))})
	}
	playerResults, teamResults := []any{}, []any{}
	for range players {
		v, err := r.u32()
		if err != nil {
			return nil, err
		}
		playerResults = append(playerResults, map[string]any{"result": v})
	}
	for range teams {
		v, err := r.u32()
		if err != nil {
			return nil, err
		}
		teamResults = append(teamResults, map[string]any{"result": v})
	}
	game, err := parseSection(r, gameKeys)
	if err != nil {
		return nil, err
	}
	keyed := func(n int) ([]any, error) {
		out := []any{}
		for range n {
			count, err := r.u16()
			if err != nil {
				return nil, err
			}
			sec, err := parseSection(r, int(count))
			if err != nil {
				return nil, err
			}
			out = append(out, sec)
		}
		return out, nil
	}
	playerKeys, err := keyed(players)
	if err != nil {
		return nil, err
	}
	teamKeys, err := keyed(teams)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"roster": roster, "auth_data": auth,
		"result_section": map[string]any{"player_results": playerResults, "team_results": teamResults},
		"game_keys":      game, "player_keys": playerKeys, "team_keys": teamKeys,
	}, nil
}

func read7bit(r *reader) (int, error) {
	result := 0
	for index := 0; ; index++ {
		c, err := r.u8()
		if err != nil {
			return 0, err
		}
		result |= int(c&0x7f) << (7 * index)
		if c&0x80 == 0 || index >= 5 {
			return result, nil
		}
	}
}

func parseSection(r *reader, count int) (map[string]any, error) {
	out := map[string]any{}
	for range count {
		id, err1 := r.u16()
		typ, err2 := r.u16()
		if err := errors.Join(err1, err2); err != nil {
			return nil, err
		}
		var v any
		switch typ {
		case typeString:
			n, err := read7bit(r)
			if err != nil {
				return nil, err
			}
			if v, err = r.str(n); err != nil {
				return nil, err
			}
		case typeInt32:
			n, err := r.u32()
			if err != nil {
				return nil, err
			}
			v = n
		case typeInt16:
			n, err := r.u16()
			if err != nil {
				return nil, err
			}
			v = n
		case typeFloat:
			b, err := r.exact(4)
			if err != nil {
				return nil, err
			}
			f := float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
			if math.IsNaN(f) || math.IsInf(f, 0) {
				v = nil
			} else {
				v = f
			}
		case typeByte:
			n, err := r.u8()
			if err != nil {
				return nil, err
			}
			v = n
		default:
			return out, nil // upstream stops reading the section here
		}
		out[strconv.Itoa(int(id))] = v
	}
	return out, nil
}

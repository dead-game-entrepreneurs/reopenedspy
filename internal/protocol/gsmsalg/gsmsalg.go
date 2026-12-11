// Package gsmsalg is GameSpy's "secure" challenge-response (Luigi Auriemma's
// gsmsalg, upstream gsseckey): QR heartbeat challenges, SB version 1
// validation and the QR2 challenge all use it.
package gsmsalg

import (
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/enctype1"
)

// Response answers challenge with the game's secret key; enctype 1 and 2 are
// upstream's variants. A challenge of 0 or over 65 bytes answers "".
func Response(challenge, key string, enctype int) string {
	if i := strings.IndexByte(challenge, 0); i >= 0 {
		challenge = challenge[:i]
	}
	if i := strings.IndexByte(key, 0); i >= 0 {
		key = key[:i]
	}
	if len(challenge) < 1 || len(challenge) > 65 || key == "" {
		return ""
	}
	var enc [256]byte
	for i := range enc {
		enc[i] = byte(i)
	}
	var a byte
	for i := 0; i < 256; i++ {
		a += enc[i] + key[i%len(key)]
		enc[a], enc[i] = enc[i], enc[a]
	}
	tmp := make([]byte, 0, 66)
	a = 0
	var b byte
	for i := 0; i < len(challenge); i++ {
		c := challenge[i]
		a += c + 1
		x := enc[a]
		b += x
		y := enc[b]
		enc[b] = x
		enc[a] = y
		tmp = append(tmp, c^enc[x+y])
	}
	for len(tmp)%3 != 0 {
		tmp = append(tmp, 0)
	}
	switch enctype {
	case 1:
		for i := range tmp {
			tmp[i] = enctype1.Table[tmp[i]]
		}
	case 2:
		for i := range tmp {
			tmp[i] ^= key[i%len(key)]
		}
	}
	out := make([]byte, 0, len(tmp)/3*4)
	for i := 0; i < len(tmp); i += 3 {
		x, y, z := tmp[i], tmp[i+1], tmp[i+2]
		out = append(out, val(x>>2), val((x&3)<<4|y>>4), val((y&15)<<2|z>>6), val(z&63))
	}
	return string(out)
}

func val(reg byte) byte {
	switch {
	case reg < 26:
		return reg + 'A'
	case reg < 52:
		return reg + 'G'
	case reg < 62:
		return reg - 4
	case reg == 62:
		return '+'
	case reg == 63:
		return '/'
	}
	return 0
}

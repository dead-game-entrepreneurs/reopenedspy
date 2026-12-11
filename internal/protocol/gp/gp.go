// Package gp holds GameSpy Presence wire helpers shared by the GP (29900) and
// search (29901) services: \final\ framing, error frames, the login proof,
// the password encoding and buddy status text. docs/services/gp.md.
package gp

import (
	"bufio"
	"bytes"
	"errors"
	"strconv"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
)

// Final ends every message in both directions.
const Final = `\final\`

// MaxMessage bounds one unterminated message (upstream GPI_READ_SIZE).
const MaxMessage = 16 * 1024

// ErrTooLong reports a message without \final\ within MaxMessage bytes.
var ErrTooLong = errors.New("gp: message too long")

// ReadMessage reads up to and excluding the next \final\.
func ReadMessage(r *bufio.Reader) (kv.Message, error) {
	var buf []byte
	for {
		b, err := r.ReadByte()
		if err != nil {
			return kv.Message{}, err
		}
		buf = append(buf, b)
		if b == '\\' && bytes.HasSuffix(buf, []byte(Final)) {
			return kv.Parse(string(buf[:len(buf)-len(Final)])), nil
		}
		if len(buf) > MaxMessage {
			return kv.Message{}, ErrTooLong
		}
	}
}

// Frame appends \final\ to a message.
func Frame(msg string) []byte { return []byte(msg + Final) }

// Int parses a value as upstream's atoi: leading digits, 0 when none,
// truncated to 32 bits.
func Int(s string) int {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	end := 0
	if end < len(s) && (s[end] == '-' || s[end] == '+') {
		end++
	}
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n, err := strconv.ParseInt(s[:end], 10, 64)
	if err != nil {
		return 0
	}
	return int(int32(n))
}

// Value is m's value for key as Int, 0 when absent (KVReader::GetValueInt).
func Value(m kv.Message, key string) int { return Int(m.Value(key)) }

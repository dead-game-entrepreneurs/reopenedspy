// Package gstats is the GameSpy persistent storage (gstats) wire format:
// \key\value messages XORed with "GameSpy3D" and ended by a plain \final\,
// binary \data\ values sized by \length\, the login challenge response and
// the session-key challenge. docs/services/gstats.md describes it.
package gstats

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
)

// Key is the XOR key.
const Key = "GameSpy3D"

// Final ends every message, unencoded.
const Final = `\final\`

// MaxMessage bounds an unterminated message (upstream MAX_UNPROCESSED_DATA).
const MaxMessage = 500000

// ChallengeLen is the server challenge's length (upstream CHALLENGE_LEN).
const ChallengeLen = 10

// ErrTooLong reports a message longer than the limit without \final\.
var ErrTooLong = errors.New("gstats: message too long")

var final = []byte(Final)

// XOR encodes or decodes b in place from the key's first byte. A plain
// \final\ in b is skipped and restarts the key, as upstream's gamespy3dxor.
func XOR(b []byte) {
	k := 0
	for i := 0; i < len(b); {
		if bytes.HasPrefix(b[i:], final) {
			i += len(final)
			k = 0
			continue
		}
		b[i] ^= Key[k]
		i++
		if k++; k == len(Key) {
			k = 0
		}
	}
}

// Encode frames one message: msg XORed, then a plain \final\.
func Encode(msg []byte) []byte {
	out := make([]byte, 0, len(msg)+len(final))
	out = append(out, msg...)
	out = append(out, final...)
	XOR(out)
	return out
}

// ReadMessage reads up to the next plain \final\ and returns the decoded
// message before it.
func ReadMessage(r *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\\')
		buf = append(buf, chunk...)
		if err == nil && bytes.HasSuffix(buf, final) {
			msg := buf[:len(buf)-len(final)]
			XOR(msg)
			return msg, nil
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
		if len(buf) > limit {
			return nil, ErrTooLong
		}
	}
}

// DataKey is the key whose value is binary, sized by LengthKey.
const (
	DataKey   = "data"
	LengthKey = "length"
)

// Parse reads a decoded message as upstream's KVReader: \data\ takes exactly
// \length\ bytes (backslashes included) and a repeated key keeps its first value.
func Parse(b []byte) kv.Message {
	return parse(string(b), true)
}

// ParseKV reads \k\v text (KVReader without a data map): a missing leading
// backslash is tolerated, a trailing key gets "", repeats are dropped.
func ParseKV(s string) kv.Message {
	return parse(s, false)
}

func parse(s string, data bool) kv.Message {
	total := len(s)
	s = strings.TrimPrefix(s, `\`)
	var m kv.Message
	seen := map[string]bool{}
	add := func(k, v string) {
		if !seen[k] {
			seen[k] = true
			m.Pairs = append(m.Pairs, kv.Pair{Key: k, Value: v})
		}
	}
	pos := 0
	for {
		key, next, ok := token(s, pos)
		if !ok {
			return m
		}
		pos = next
		if data && key == DataKey {
			n := Atoi(m.Value(LengthKey))
			if n < 0 || n > total {
				add(key, "")
				return m
			}
			end := min(pos+n, len(s))
			add(key, s[pos:end])
			if pos+n >= len(s) {
				return m
			}
			pos += n + 1
			continue
		}
		value, next, ok := token(s, pos)
		if !ok {
			add(key, "")
			return m
		}
		pos = next
		add(key, value)
	}
}

// token reads up to the next backslash, like std::getline.
func token(s string, pos int) (string, int, bool) {
	if pos >= len(s) {
		return "", pos, false
	}
	if i := strings.IndexByte(s[pos:], '\\'); i >= 0 {
		return s[pos : pos+i], pos + i + 1, true
	}
	return s[pos:], len(s), true
}

// Atoi is C atoi on a 32-bit int: optional spaces and sign, leading digits,
// 0 when there are none.
func Atoi(s string) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	var n int64
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		if n < 1<<58 {
			n = n*10 + int64(s[i]-'0')
		}
	}
	if neg {
		n = -n
	}
	return int(int32(n))
}

// ChallengeNumber is upstream's gs_chresp_num over the server challenge.
func ChallengeNumber(challenge string) int32 {
	var num int32
	for i := 0; i < len(challenge); i++ {
		num = int32(int8(challenge[i])) - num*0x63306CE7
	}
	return num
}

// Response is the \auth\ response a game sends for challenge: the hex MD5
// of the challenge number in decimal followed by the game's secret key.
func Response(challenge, secretKey string) string {
	return MD5Hex(strconv.Itoa(int(ChallengeNumber(challenge))) + secretKey)
}

// SessionChallenge is gs_sesskey (web backend Persist/AuthController): the
// challenge that \authp\ proofs hash, derived from the \sesskey\ sent.
func SessionChallenge(sesskey int32) string {
	s := []byte(strconv.FormatUint(uint64(uint32(sesskey^0x38f371e6)), 16))
	for len(s) < 4 {
		s = append([]byte{'0'}, s...)
	}
	for i := range s {
		s[i] += byte(17 + i)
	}
	return string(s)
}

// Proof is the \authp\ response for a secret (password, token signature or
// CD key): the hex MD5 of the secret followed by the session challenge.
func Proof(secret string, sesskey int32) string {
	return MD5Hex(secret + SessionChallenge(sesskey))
}

// MD5Hex is the lowercase hex MD5 of s.
func MD5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// KeyList splits a \getpd\ keys value: \x01 separates names (upstream
// KeyStringToVector after mapping \x01 to backslashes); empty names are dropped.
func KeyList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == 1 || r == '\\' })
}

// KeyMap reads \updgame\ gamedata as upstream KeyStringToMap: tokens alternate
// key and value by position, and empty tokens are skipped but still count.
func KeyMap(s string) map[string]string {
	s = strings.ReplaceAll(s, "\x01", `\`)
	out := map[string]string{}
	var key string
	parts := strings.Split(s, `\`)
	if strings.HasSuffix(s, `\`) {
		parts = parts[:len(parts)-1]
	}
	for i, tok := range parts {
		if tok == "" {
			continue
		}
		if i%2 == 1 {
			key = tok
		} else {
			out[key] = tok
		}
	}
	return out
}

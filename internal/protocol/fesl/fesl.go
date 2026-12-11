// Package fesl is EA's FESL wire format: a 12-byte header (type, id, total
// length) and a NUL-terminated text body of key=value lines, plus the
// helpers upstream used to build values (URL encoding, dates, the RSA
// string crypter). docs/services/fesl.md describes it.
package fesl

import (
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Packet types: four ASCII letters read as a big-endian integer.
const (
	TypeFsys uint32 = 0x66737973 // "fsys"
	TypeAcct uint32 = 0x61636374 // "acct"
	TypeSubs uint32 = 0x73756273 // "subs"
	TypeDobj uint32 = 0x646F626A // "dobj"
)

// HeaderSize is the fixed header length.
const HeaderSize = 12

// MaxPacket bounds a packet's total length (upstream read 16 KiB at a time).
const MaxPacket = 16 * 1024

// ReplyFlag is set in the id of every server packet.
const ReplyFlag uint32 = 0x80000000

// Packet is one message.
type Packet struct {
	Type uint32
	ID   uint32
	Body []byte
}

// TypeName is the type's four letters.
func TypeName(t uint32) string {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], t)
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			b[i] = '?'
		}
	}
	return string(b[:])
}

// Read reads one packet.
func Read(r io.Reader) (Packet, error) {
	var hdr [HeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Packet{}, err
	}
	p := Packet{Type: binary.BigEndian.Uint32(hdr[0:]), ID: binary.BigEndian.Uint32(hdr[4:])}
	n := binary.BigEndian.Uint32(hdr[8:])
	if n < HeaderSize || n > MaxPacket {
		return Packet{}, fmt.Errorf("fesl: packet length %d", n)
	}
	p.Body = make([]byte, n-HeaderSize)
	if _, err := io.ReadFull(r, p.Body); err != nil {
		return Packet{}, err
	}
	return p, nil
}

// Encode frames a body; the length counts the header and a trailing NUL.
func Encode(typ, id uint32, body string) []byte {
	b := make([]byte, HeaderSize, HeaderSize+len(body)+1)
	binary.BigEndian.PutUint32(b[0:], typ)
	binary.BigEndian.PutUint32(b[4:], id)
	binary.BigEndian.PutUint32(b[8:], uint32(HeaderSize+len(body)+1))
	b = append(b, body...)
	return append(b, 0)
}

// Fields is a parsed body: key=value lines in order, the first key wins.
type Fields struct {
	keys, values []string
}

// Parse splits a body into lines and each line at its first '='. A line
// without '=' is a key with an empty value; trailing NULs are dropped.
func Parse(body []byte) Fields {
	s := strings.TrimRight(string(body), "\x00")
	s = strings.TrimPrefix(s, "=")
	var f Fields
	for line := range strings.SplitSeq(s, "\n") {
		if line == "" {
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		if f.Has(k) {
			continue
		}
		f.keys = append(f.keys, k)
		f.values = append(f.values, v)
	}
	return f
}

// Get returns the first value for key.
func (f Fields) Get(key string) (string, bool) {
	for i, k := range f.keys {
		if k == key {
			return f.values[i], true
		}
	}
	return "", false
}

// Value returns key's value or "".
func (f Fields) Value(key string) string {
	v, _ := f.Get(key)
	return v
}

// Has reports whether key is present.
func (f Fields) Has(key string) bool {
	_, ok := f.Get(key)
	return ok
}

// Int is key's value read like C's atoi; 0 when absent.
func (f Fields) Int(key string) int { return Atoi(f.Value(key)) }

// Len is the number of keys.
func (f Fields) Len() int { return len(f.keys) }

// Atoi is C's atoi: optional spaces and sign, then digits up to the first
// other character; 0 when there are none. Values clamp to 32 bits.
func Atoi(s string) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	n := int64(0)
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		n = min(n*10+int64(s[i]-'0'), 1<<31)
	}
	if neg {
		n = -n
	}
	return int(max(min(n, 1<<31-1), -1<<31))
}

// Builder writes key=value lines in order.
type Builder struct{ b strings.Builder }

// Add appends key=value and a newline.
func (b *Builder) Add(key string, value any) *Builder {
	b.b.WriteString(key)
	b.b.WriteByte('=')
	fmt.Fprint(&b.b, value)
	b.b.WriteByte('\n')
	return b
}

// Quoted appends key="value".
func (b *Builder) Quoted(key, value string) *Builder {
	return b.Add(key, `"`+value+`"`)
}

func (b *Builder) String() string { return b.b.String() }

// URLEncode is curl_easy_escape: every byte except A-Z a-z 0-9 - . _ ~
// becomes %XX in upper-case hex.
func URLEncode(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

// URLDecode is curl_easy_unescape: %XX sequences decode, '+' stays.
func URLDecode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
			v, _ := strconv.ParseUint(s[i+1:i+3], 16, 8)
			b.WriteByte(byte(v))
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// FormatTime is strftime's "%h-%e-%g %T %Z" (upstream FESL_DATE_FORMAT):
// "May- 1-08 08:30:52 UTC". %g is the ISO week-based year's last two digits.
func FormatTime(t time.Time, zone string) string {
	year, _ := t.ISOWeek()
	return fmt.Sprintf("%s-%2d-%02d %s %s", t.Format("Jan"), t.Day(), year%100, t.Format("15:04:05"), zone)
}

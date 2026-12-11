// Package unreal is the Unreal Engine 2 master-server wire format spoken by
// Unreal Tournament 2003 and 2004: u32 length-prefixed frames, little-endian
// integers, compact indexes and FStrings. docs/services/utmaster.md
// describes it.
package unreal

import (
	"bufio"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// MaxFrame bounds a received frame's body.
const MaxFrame = 64 * 1024

// ErrFrameTooLarge is returned for a frame longer than the limit.
var ErrFrameTooLarge = errors.New("unreal: frame too large")

// ReadFrame reads one frame (u32 LE body length, then the body). A zero
// length yields an empty body.
func ReadFrame(r *bufio.Reader, limit int) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(head[:])
	if uint64(n) > uint64(limit) {
		return nil, fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return body, nil
}

// Frame prefixes body with its u32 LE length.
func Frame(body []byte) []byte {
	out := make([]byte, 4, 4+len(body))
	binary.LittleEndian.PutUint32(out, uint32(len(body)))
	return append(out, body...)
}

// Reader decodes a frame body. Like upstream's OS::Buffer, a read past the
// end returns zero without consuming anything; Short reports that it happened.
type Reader struct {
	b     []byte
	off   int
	short bool
}

// NewReader reads b.
func NewReader(b []byte) *Reader { return &Reader{b: b} }

// Remaining is the number of unread bytes.
func (r *Reader) Remaining() int { return len(r.b) - r.off }

// Short reports a read that ran past the end.
func (r *Reader) Short() bool { return r.short }

func (r *Reader) take(n int) []byte {
	if r.Remaining() < n {
		r.short = true
		return nil
	}
	p := r.b[r.off : r.off+n]
	r.off += n
	return p
}

// Byte reads a u8.
func (r *Reader) Byte() byte {
	if p := r.take(1); p != nil {
		return p[0]
	}
	return 0
}

// Uint16 reads a little-endian u16.
func (r *Reader) Uint16() uint16 {
	if p := r.take(2); p != nil {
		return binary.LittleEndian.Uint16(p)
	}
	return 0
}

// Uint32 reads a little-endian u32.
func (r *Reader) Uint32() uint32 {
	if p := r.take(4); p != nil {
		return binary.LittleEndian.Uint32(p)
	}
	return 0
}

// CompactInt reads an Unreal compact index: sign and 6 bits, then up to four
// bytes of 7 bits, each continued by its top bit.
func (r *Reader) CompactInt() int {
	b0 := r.Byte()
	v := 0
	if b0&0x40 != 0 {
		var more [4]byte
		n := 0
		for n < 4 {
			b := r.Byte()
			more[n] = b
			n++
			if n == 4 || b&0x80 == 0 {
				break
			}
		}
		for i := n - 1; i >= 0; i-- {
			if i == 3 {
				v = int(more[i])
			} else {
				v = v<<7 + int(more[i]&0x7f)
			}
		}
	}
	v = v<<6 + int(b0&0x3f)
	if b0&0x80 != 0 {
		v = -v
	}
	return v
}

// String reads an FString: a compact length counting the trailing NUL, then
// the bytes; a negative length means that many UTF-16LE code units. The NUL
// is dropped. A length past the end yields "" and consumes only the length.
// With skipColours, colour codes (0x1B and three bytes) are removed.
func (r *Reader) String(skipColours bool) string {
	n := r.CompactInt()
	var raw []byte
	switch {
	case n >= 0 && n <= r.Remaining():
		raw = r.take(n)
	case n < 0 && -n <= r.Remaining()/2:
		units := r.take(-n * 2)
		raw = make([]byte, 0, -n)
		for i := 0; i+1 < len(units); i += 2 {
			u := binary.LittleEndian.Uint16(units[i:])
			if u > 0xff {
				u = '?'
			}
			raw = append(raw, byte(u))
		}
	default:
		return ""
	}
	if len(raw) > 0 && raw[len(raw)-1] == 0 {
		raw = raw[:len(raw)-1]
	}
	if !skipColours {
		return string(raw)
	}
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == 0x1b {
			i += 3
			continue
		}
		out = append(out, raw[i])
	}
	return string(out)
}

// Writer builds a frame body.
type Writer struct{ b []byte }

// Bytes returns the body built so far.
func (w *Writer) Bytes() []byte { return w.b }

// Frame returns the body framed for sending.
func (w *Writer) Frame() []byte { return Frame(w.b) }

// Byte appends a u8.
func (w *Writer) Byte(v byte) *Writer { w.b = append(w.b, v); return w }

// Uint16 appends a little-endian u16.
func (w *Writer) Uint16(v uint16) *Writer { w.b = binary.LittleEndian.AppendUint16(w.b, v); return w }

// Uint32 appends a little-endian u32.
func (w *Writer) Uint32(v uint32) *Writer { w.b = binary.LittleEndian.AppendUint32(w.b, v); return w }

// Raw appends bytes as given.
func (w *Writer) Raw(p []byte) *Writer { w.b = append(w.b, p...); return w }

// CompactInt appends an Unreal compact index.
func (w *Writer) CompactInt(v int) *Writer {
	abs := v
	var b0 byte
	if v < 0 {
		abs, b0 = -v, 0x80
	}
	if abs < 0x40 {
		w.b = append(w.b, b0|byte(abs))
		return w
	}
	w.b = append(w.b, b0|0x40|byte(abs&0x3f))
	abs >>= 6
	for i := 0; i < 4; i++ {
		if i == 3 || abs < 0x80 {
			w.b = append(w.b, byte(abs))
			return w
		}
		w.b = append(w.b, 0x80|byte(abs&0x7f))
		abs >>= 7
	}
	return w
}

// String appends an ANSI FString: compact length including the NUL, the
// bytes, then the NUL.
func (w *Writer) String(s string) *Writer {
	w.CompactInt(len(s) + 1)
	w.b = append(w.b, s...)
	w.b = append(w.b, 0)
	return w
}

// CDKeyHash is the client's first challenge field: the lowercase hex MD5 of
// its CD key (as os-serverlist-sync's UT2K engine computes it).
func CDKeyHash(cdkey string) string {
	sum := md5.Sum([]byte(cdkey))
	return hex.EncodeToString(sum[:])
}

// CDKeyResponse is the second challenge field: hex MD5 of the CD key followed
// by the server's challenge string.
func CDKeyResponse(cdkey, challenge string) string {
	sum := md5.Sum([]byte(cdkey + challenge))
	return hex.EncodeToString(sum[:])
}

// Latin1 converts a wire string (one byte per character) to UTF-8.
func Latin1(s string) string {
	if isASCII(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) * 2)
	for i := 0; i < len(s); i++ {
		b.WriteRune(rune(s[i]))
	}
	return b.String()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

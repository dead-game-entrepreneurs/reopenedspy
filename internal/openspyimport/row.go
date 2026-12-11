package openspyimport

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/openspyimport/mysqldump"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// rowReader reads typed columns of one dump row; the first conversion
// problem is kept in bad (a skip reason) and later reads still return zero.
type rowReader struct {
	index map[string]int
	row   mysqldump.Row
	bad   string
}

func (r *rowReader) value(col string) (mysqldump.Value, bool) {
	i, ok := r.index[col]
	if !ok {
		return mysqldump.Value{}, false
	}
	return r.row.Values[i], true
}

func (r *rowReader) fail(reason string) {
	if r.bad == "" {
		r.bad = reason
	}
}

func (r *rowReader) isNull(col string) bool {
	v, ok := r.value(col)
	return !ok || v.Kind == mysqldump.Null
}

// bytes is a column's raw bytes (nil for NULL or a missing column).
func (r *rowReader) bytes(col string) []byte {
	v, ok := r.value(col)
	if !ok || v.Kind == mysqldump.Null {
		return nil
	}
	return v.Data
}

// str is a text column; PostgreSQL text needs valid UTF-8 without NUL.
func (r *rowReader) str(col string) string {
	b := r.bytes(col)
	if !utf8.Valid(b) || strings.IndexByte(string(b), 0) >= 0 {
		r.fail("text not valid UTF-8 or contains NUL")
		return ""
	}
	return string(b)
}

// integer converts numbers, numeric strings and big-endian binary (BIT).
func (r *rowReader) integer(col string, lo, hi int64) int64 {
	v, ok := r.value(col)
	if !ok || v.Kind == mysqldump.Null {
		return 0
	}
	var n int64
	if v.Kind == mysqldump.Binary {
		b := new(big.Int).SetBytes(v.Data)
		if !b.IsInt64() {
			r.fail("number out of range")
			return 0
		}
		n = b.Int64()
	} else {
		var err error
		n, err = strconv.ParseInt(strings.TrimSpace(string(v.Data)), 10, 64)
		if err != nil {
			f, ferr := strconv.ParseFloat(strings.TrimSpace(string(v.Data)), 64)
			if ferr != nil || f != math.Trunc(f) || f < math.MinInt64 || f > math.MaxInt64 {
				r.fail("not an integer")
				return 0
			}
			n = int64(f)
		}
	}
	if n < lo || n > hi {
		r.fail("number out of range")
		return 0
	}
	return n
}

func (r *rowReader) i32(col string) int { return int(r.integer(col, math.MinInt32, math.MaxInt32)) }
func (r *rowReader) i64(col string) int64 {
	return r.integer(col, math.MinInt64, math.MaxInt64)
}

func (r *rowReader) boolean(col string) bool {
	return r.integer(col, math.MinInt64, math.MaxInt64) != 0
}

func (r *rowReader) float(col string) float64 {
	v, ok := r.value(col)
	if !ok || v.Kind == mysqldump.Null {
		return 0
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(string(v.Data)), 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		r.fail("not a number")
		return 0
	}
	return f
}

// optInt is a nullable integer column.
func (r *rowReader) optInt(col string) *int {
	if r.isNull(col) {
		return nil
	}
	n := r.i32(col)
	return &n
}

// timestamp reads DATETIME/TIMESTAMP text as UTC (OpenSpy wrote UtcNow);
// NULL and MySQL's zero date are the zero time.
func (r *rowReader) timestamp(col string) time.Time {
	s := strings.TrimSpace(r.str(col))
	if s == "" || strings.HasPrefix(s, "0000-00-00") {
		return time.Time{}
	}
	for _, layout := range []string{"2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t
		}
	}
	r.fail("invalid date or time")
	return time.Time{}
}

// date reads a DATE column; an unparsable or zero date is "not set".
func (r *rowReader) date(col string) storage.Date {
	s := strings.TrimSpace(r.str(col))
	if len(s) < 10 {
		return storage.Date{}
	}
	y, err1 := strconv.Atoi(s[0:4])
	m, err2 := strconv.Atoi(s[5:7])
	d, err3 := strconv.Atoi(s[8:10])
	if err1 != nil || err2 != nil || err3 != nil {
		return storage.Date{}
	}
	if out := (storage.Date{Year: y, Month: m, Day: d}); out.Valid() {
		return out
	}
	return storage.Date{}
}

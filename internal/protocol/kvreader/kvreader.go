// Package kvreader parses \key\value text exactly as upstream's OS::KVReader
// does, for QR version 1 and SB version 1: a repeated key keeps its first
// value, and a trailing key without a value takes the previous pair's value.
package kvreader

import "strings"

// Pair is one key and value.
type Pair struct{ Key, Value string }

// Reader is a parsed message in order.
type Reader struct{ Pairs []Pair }

// Parse splits s on backslashes after dropping one leading backslash.
func Parse(s string) Reader {
	var r Reader
	if s == "" {
		return r
	}
	s = strings.TrimPrefix(s, `\`)
	// std::getline yields no empty token after a final delimiter.
	tokens := strings.Split(s, `\`)
	if len(tokens) > 0 && tokens[len(tokens)-1] == "" {
		tokens = tokens[:len(tokens)-1]
	}
	var key, value string
	for i, tok := range tokens {
		if i%2 == 0 {
			key = tok
			continue
		}
		value = tok
		if !r.Has(key) {
			r.Pairs = append(r.Pairs, Pair{key, value})
		}
		key = ""
	}
	if key != "" {
		r.Pairs = append(r.Pairs, Pair{key, value})
	}
	return r
}

// Len is the number of pairs.
func (r Reader) Len() int { return len(r.Pairs) }

// Key is the n-th key, or "".
func (r Reader) Key(n int) string {
	if n < 0 || n >= len(r.Pairs) {
		return ""
	}
	return r.Pairs[n].Key
}

// ValueAt is the n-th value, or "".
func (r Reader) ValueAt(n int) string {
	if n < 0 || n >= len(r.Pairs) {
		return ""
	}
	return r.Pairs[n].Value
}

// Get returns key's value.
func (r Reader) Get(key string) (string, bool) {
	for _, p := range r.Pairs {
		if p.Key == key {
			return p.Value, true
		}
	}
	return "", false
}

// Value returns key's value, or "".
func (r Reader) Value(key string) string {
	v, _ := r.Get(key)
	return v
}

// Has reports whether key is present.
func (r Reader) Has(key string) bool {
	_, ok := r.Get(key)
	return ok
}

// Atoi is C atoi: optional sign and leading digits, 0 otherwise.
func Atoi(s string) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	n := int64(0)
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		n = n*10 + int64(s[i]-'0')
		if n > 1<<31 {
			n = 1 << 31
		}
	}
	if neg {
		n = -n
	}
	return int(int32(n))
}

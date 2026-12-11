package peerchat

import "strings"

// Pair is one key and value.
type Pair struct{ Key, Value string }

// ParseKV reads \key\value\... as OS::KVReader does: a trailing key gets an
// empty value and the first of a repeated key wins.
func ParseKV(s string) []Pair {
	s = strings.TrimPrefix(s, `\`)
	if s == "" {
		return nil
	}
	tokens := strings.Split(s, `\`)
	if tokens[len(tokens)-1] == "" {
		tokens = tokens[:len(tokens)-1]
	}
	var out []Pair
	seen := map[string]bool{}
	add := func(k, v string) {
		if !seen[k] {
			seen[k] = true
			out = append(out, Pair{k, v})
		}
	}
	for i := 0; i+1 < len(tokens); i += 2 {
		add(tokens[i], tokens[i+1])
	}
	if len(tokens)%2 == 1 && tokens[len(tokens)-1] != "" {
		add(tokens[len(tokens)-1], "")
	}
	return out
}

// Get returns the first value for key.
func Get(pairs []Pair, key string) (string, bool) {
	for _, p := range pairs {
		if p.Key == key {
			return p.Value, true
		}
	}
	return "", false
}

// KeyList splits \key1\key2 into its non-empty, distinct names, as the
// GETKEY family does (OS::KeyStringToVector, then a KVReader).
func KeyList(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range strings.Split(s, `\`) {
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// Values formats \value1\value2 (KVReader::ToString(true)).
func Values(pairs []Pair) string {
	var b strings.Builder
	for _, p := range pairs {
		b.WriteByte('\\')
		b.WriteString(p.Value)
	}
	return b.String()
}

// Format formats \key1\value1\key2\value2.
func Format(pairs []Pair) string {
	var b strings.Builder
	for _, p := range pairs {
		b.WriteByte('\\')
		b.WriteString(p.Key)
		b.WriteByte('\\')
		b.WriteString(p.Value)
	}
	return b.String()
}

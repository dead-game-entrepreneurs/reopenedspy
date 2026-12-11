package peerchat

// MatchName matches an IRC mask ('*', '?', '_' for a space, ASCII case
// ignored) like upstream match.cpp match2.
func MatchName(mask, name string) bool {
	at := func(s string, i int) byte {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	m, n := 0, 0
	ma, na := -1, 0
	for {
		if at(mask, m) == '*' {
			for at(mask, m) == '*' {
				m++
			}
			ma, na = m, n
		}
		if m >= len(mask) {
			if n >= len(name) {
				return true
			}
			if ma < 0 {
				return false
			}
			for m--; m > 0 && mask[m] == '?'; m-- {
			}
			if mask[m] == '*' {
				return true
			}
			m = ma
			na++
			n = na
		} else if n >= len(name) {
			for at(mask, m) == '*' {
				m++
			}
			return m >= len(mask)
		}
		mc, nc := at(mask, m), at(name, n)
		if n >= len(name) || (lower(mc) != lower(nc) && !(mc == '_' && nc == ' ') && mc != '?') {
			if ma < 0 {
				return false
			}
			m = ma
			na++
			n = na
			if n > len(name) {
				return false
			}
		} else {
			m++
			n++
		}
	}
}

// Match is MatchName where a mask starting "*!" or "*@" first skips name
// past its first '!' or '@' (upstream match.cpp match).
func Match(mask, name string) bool {
	for _, sep := range []byte{'!', '@'} {
		if len(mask) >= 2 && mask[0] == '*' && mask[1] == sep {
			mask = mask[2:]
			i := indexByte(name, sep)
			if i < 0 {
				return false
			}
			name = name[i+1:]
		}
	}
	return MatchName(mask, name)
}

func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// ToLower lowercases ASCII letters only, as upstream's tolower in the C
// locale does for nicks and channel names.
func ToLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		b[i] = lower(c)
	}
	return string(b)
}

// ToUpper uppercases ASCII letters only (command names).
func ToUpper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

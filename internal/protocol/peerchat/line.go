package peerchat

import "strings"

// MaxNameLen is the longest nick or channel name (upstream NICKLEN).
const MaxNameLen = 32

// Clean removes every whitespace character except the space, as upstream
// strips CR, tabs and the like from each line (OS::strip_whitespace).
func Clean(line string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\t', '\n', '\v', '\f', '\r':
			return -1
		}
		return r
	}, line)
}

// Fields splits a line on spaces, dropping empty fields; commands rejoin a
// ":" field themselves with Trailing.
func Fields(line string) []string {
	return strings.FieldsFunc(line, func(r rune) bool { return r == ' ' })
}

// Trailing returns field i, or with a leading ':' dropped the rest of the
// line from it (upstream do_combine); "" when missing.
func Trailing(fields []string, i int) string {
	if i >= len(fields) {
		return ""
	}
	s := fields[i]
	if !strings.HasPrefix(s, ":") {
		return s
	}
	return strings.Join(append([]string{s[1:]}, fields[i+1:]...), " ")
}

// StripColon drops one leading ':' when s is longer than one byte (the
// rule upstream applies to key strings and USER realnames).
func StripColon(s string) string {
	if len(s) > 1 && s[0] == ':' {
		return s[1:]
	}
	return s
}

// Character classes of upstream irc_common.cpp char_atribs.
const (
	classDigit = 1 << iota
	classAlpha
	classGamespy
	classBlockStart
)

var classes = func() (t [256]uint8) {
	for c := '0'; c <= '9'; c++ {
		t[c] = classDigit
	}
	for c := 'A'; c <= '^'; c++ {
		t[c] = classAlpha
	}
	for c := 'a'; c <= '~'; c++ {
		t[c] = classAlpha
	}
	for _, c := range "#$%&()*+,-./:;@" {
		t[c] |= classGamespy
	}
	for _, c := range "#+:@" {
		t[c] |= classBlockStart
	}
	return t
}()

func nickChar(c byte) bool {
	return (c >= 'A' && c < '~') || classes[c]&(classDigit|classGamespy) != 0 || c == '-'
}

// ValidNick is upstream is_nick_valid: at most 32 bytes, not "*", no
// leading # + : @, and a valid first character.
func ValidNick(nick string) bool {
	if len(nick) > MaxNameLen || nick == "*" || nick == "" {
		return false
	}
	if classes[nick[0]]&classBlockStart != 0 {
		return false
	}
	return nickChar(nick[0])
}

// ValidChannel applies upstream is_chan_valid: at most 32 bytes, a leading
// '#' and at least one letter or digit after it.
func ValidChannel(name string) bool {
	if len(name) > MaxNameLen && len(name) > 1 {
		return false
	}
	if len(name) < 2 || name[0] != '#' {
		return false
	}
	return classes[name[1]]&(classDigit|classAlpha) != 0
}

// Package filter is the server-list filter language SB clients send
// ("numplayers>0 and hostname like '%x%'"), ported quirk for quirk from
// upstream serverbrowsing/filter/CToken.cpp: tokenizer, shunting-yard
// conversion and stack evaluation. docs/services/sb.md lists the quirks.
package filter

import (
	"strconv"
	"strings"
)

type kind int

const (
	none kind = iota - 1
	variable
	equals
	notEquals
	greater
	greaterEquals
	less
	lessEquals
	or
	and
	leftBracket
	rightBracket
	integer
	str
	float
	add
	subtract
	multiply
	divide
	like
	not
)

type token struct {
	kind kind
	i    int32
	s    string
}

// Filter is a parsed filter in reverse Polish order.
type Filter struct{ rpn []token }

// Parse tokenizes and orders s; nothing in a filter is ever rejected.
func Parse(s string) Filter { return Filter{rpn: toRPN(tokenize(s))} }

// Empty reports a filter that matches everything.
func (f Filter) Empty() bool { return len(f.rpn) == 0 }

// Variables lists the server keys the filter reads, in order.
func (f Filter) Variables() []string {
	var out []string
	for _, t := range f.rpn {
		if t.kind == variable {
			out = append(out, t.s)
		}
	}
	return out
}

func hasFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// multi is upstream checkMultiCharToken; it returns the token and how many
// extra bytes it used.
func multi(s string) (token, int, bool) {
	switch {
	case strings.HasPrefix(s, "=="):
		return token{kind: equals}, 1, true
	case hasFold(s, "is"):
		return token{kind: equals}, 1, true
	case strings.HasPrefix(s, "="):
		return token{kind: equals}, 0, true
	case strings.HasPrefix(s, "!="), strings.HasPrefix(s, "<>"):
		return token{kind: notEquals}, 1, true
	case strings.HasPrefix(s, ">="):
		return token{kind: greaterEquals}, 1, true
	case strings.HasPrefix(s, "<="):
		return token{kind: lessEquals}, 1, true
	case strings.HasPrefix(s, "<"):
		return token{kind: less}, 0, true
	case strings.HasPrefix(s, ">"):
		return token{kind: greater}, 0, true
	case strings.HasPrefix(s, "||"), hasFold(s, "OR"):
		return token{kind: or}, 1, true
	case strings.HasPrefix(s, "&&"):
		return token{kind: and}, 1, true
	case hasFold(s, "AND"):
		return token{kind: and}, 2, true
	case strings.HasPrefix(s, "("):
		return token{kind: leftBracket}, 0, true
	case strings.HasPrefix(s, ")"):
		return token{kind: rightBracket}, 0, true
	case hasFold(s, "null"):
		return token{kind: integer}, 3, true
	case hasFold(s, "LIKE"):
		return token{kind: like}, 3, true
	case hasFold(s, "NOT"):
		return token{kind: not}, 2, true
	case strings.HasPrefix(s, "!"):
		return token{kind: not}, 0, true
	}
	return token{}, 0, false
}

func isSpace(c byte) bool { return c == ' ' || (c >= '\t' && c <= '\r') }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isAlnum(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func tokenize(s string) []token {
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	var out []token
	last := token{kind: none}
	push := func(t token) {
		last = t
		out = append(out, t)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isSpace(c) {
			continue
		}
		if t, extra, ok := multi(s[i:]); ok {
			push(t)
			i += extra
			continue
		}
		switch {
		case c == '\'' || c == '"':
			j := i + 1
			for j < len(s) && s[j] != c {
				j++
			}
			push(token{kind: str, s: s[i+1 : j]})
			i = j
		case c == '-':
			push(token{kind: subtract})
		case c == '+':
			push(token{kind: add})
		case c == '/':
			push(token{kind: divide})
		case c == '*':
			push(token{kind: multiply})
		case isDigit(c):
			var digits strings.Builder
			isFloat := false
			j := i
			for ; j < len(s); j++ {
				if s[j] == 'f' || s[j] == '.' {
					isFloat = true
					continue
				}
				if !isDigit(s[j]) {
					break
				}
				digits.WriteByte(s[j])
			}
			i = j - 1
			if isFloat {
				// Upstream never builds float tokens: it repeats the last one.
				out = append(out, last)
				continue
			}
			push(token{kind: integer, i: atoi(digits.String())})
		default:
			j := i
			for j < len(s) && (isAlnum(s[j]) || s[j] == '.' || s[j] == '_') {
				j++
			}
			if j == i {
				continue
			}
			push(token{kind: variable, s: s[i:j]})
			i = j - 1
		}
	}
	return out
}

func isOperator(k kind) bool {
	switch k {
	case equals, notEquals, greater, greaterEquals, less, lessEquals, or, and, multiply, divide, add, subtract,
		like, not:
		return true
	}
	return false
}

func isOperand(k kind) bool { return k == variable || k == integer || k == str || k == float }

func precedence(k kind) int {
	switch k {
	case or:
		return 1
	case and:
		return 2
	case equals, notEquals, greater, greaterEquals, less, lessEquals, like:
		return 3
	case not, add, subtract:
		return 4
	case multiply, divide:
		return 5
	}
	return 0
}

func toRPN(in []token) []token {
	var out, ops []token
	for _, t := range in {
		switch {
		case t.kind == variable || t.kind == integer || t.kind == str:
			out = append(out, t)
		case isOperator(t.kind):
			for len(ops) > 0 && isOperator(ops[len(ops)-1].kind) &&
				precedence(ops[len(ops)-1].kind) >= precedence(t.kind) {
				out = append(out, ops[len(ops)-1])
				ops = ops[:len(ops)-1]
			}
			ops = append(ops, t)
		case t.kind == leftBracket:
			ops = append(ops, t)
		case t.kind == rightBracket:
			for len(ops) > 0 && ops[len(ops)-1].kind != leftBracket {
				out = append(out, ops[len(ops)-1])
				ops = ops[:len(ops)-1]
			}
			if len(ops) > 0 {
				ops = ops[:len(ops)-1]
			}
		}
	}
	for len(ops) > 0 {
		out = append(out, ops[len(ops)-1])
		ops = ops[:len(ops)-1]
	}
	return out
}

// atoi is C atoi: leading digits, saturating like strtol, truncated to int.
func atoi(s string) int32 {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg, s = s[0] == '-', s[1:]
	}
	j := 0
	for j < len(s) && isDigit(s[j]) {
		j++
	}
	n, err := strconv.ParseInt(s[:j], 10, 64)
	if err != nil && j > 0 {
		n = 1<<63 - 1
	}
	if neg {
		n = -n
	}
	return int32(n)
}

// Match evaluates the filter against a server's keys; an empty filter
// matches. A key the server lacks reads as 0.
func (f Filter) Match(kv map[string]string) bool {
	if len(f.rpn) == 0 {
		return true
	}
	var st []token
	pop2 := func() (token, token, bool) {
		if len(st) < 2 {
			return token{}, token{}, false
		}
		t2, t1 := st[len(st)-1], st[len(st)-2]
		st = st[:len(st)-2]
		return t1, t2, true
	}
	for _, t := range f.rpn {
		if isOperand(t.kind) {
			if t.kind == variable {
				t = resolve(kv[t.s])
			}
			st = append(st, t)
			continue
		}
		if !isOperator(t.kind) {
			continue
		}
		var r token
		switch t.kind {
		case add, subtract, multiply, divide:
			r = token{kind: none}
			if lh, rh, ok := pop2(); ok && lh.kind == integer {
				switch t.kind {
				case add:
					r = token{kind: integer, i: lh.i + rh.i}
				case subtract:
					r = token{kind: integer, i: lh.i - rh.i}
				case multiply:
					r = token{kind: integer, i: lh.i * rh.i}
				case divide:
					if rh.i != 0 {
						r = token{kind: integer, i: lh.i / rh.i}
					}
				}
			}
		case equals, notEquals, like, greaterEquals, lessEquals:
			r = boolean(compare(t.kind, pop2))
		case less, greater, and, or:
			val := true
			if t1, t2, ok := pop2(); ok && t1.kind == integer && t2.kind == integer {
				switch t.kind {
				case less:
					val = t1.i < t2.i
				case greater:
					val = t1.i > t2.i
				case and:
					val = t1.i != 0 && t2.i != 0
				case or:
					val = t1.i != 0 || t2.i != 0
				}
			}
			r = boolean(val)
		case not:
			r = token{kind: integer}
			if len(st) >= 1 {
				x := st[len(st)-1]
				st = st[:len(st)-1]
				if x.kind == integer && x.i == 0 {
					r.i = 1
				}
			}
		}
		st = append(st, r)
	}
	if len(st) == 0 {
		return false
	}
	top := st[len(st)-1]
	return top.kind == integer && top.i != 0
}

// compare is upstream DEFINE_BOOLEAN_OPERATION: integers compare by value;
// with a string involved, s1 is the right operand and s2 the left.
func compare(k kind, pop2 func() (token, token, bool)) bool {
	t1, t2, ok := pop2()
	if !ok {
		return true
	}
	if t1.kind == integer && t2.kind == integer {
		switch k {
		case equals, like:
			return t1.i == t2.i
		case notEquals:
			return t1.i != t2.i
		case greaterEquals:
			return t1.i >= t2.i
		case lessEquals:
			return t1.i <= t2.i
		}
	}
	if t1.kind != str && t2.kind != str {
		return true
	}
	s2, s1 := text(t1), text(t2)
	switch k {
	case equals:
		return s1 == s2
	case notEquals:
		return s1 != s2
	case like:
		return match(s1, s2)
	case greaterEquals:
		return len(s1) >= len(s2)
	case lessEquals:
		return len(s1) <= len(s2)
	}
	return true
}

func boolean(v bool) token {
	if v {
		return token{kind: integer, i: 1}
	}
	return token{kind: integer}
}

func text(t token) string {
	if t.kind == integer {
		return strconv.Itoa(int(t.i))
	}
	return t.s
}

// resolve is upstream resolve_variable: all digits (or empty) is an
// integer, anything else a string.
func resolve(v string) token {
	for i := 0; i < len(v); i++ {
		if !isDigit(v[i]) {
			return token{kind: str, s: v}
		}
	}
	return token{kind: integer, i: atoi(v)}
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// match is upstream OS::match2 with '%' wildcards: '?' matches one byte,
// '_' in the mask matches a space, letters ignore case.
func match(mask, name string) bool {
	const wild = '%'
	at := func(s string, i int) byte {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	m, n := 0, 0
	ma, na := -1, 0
	for {
		if at(mask, m) == wild {
			for at(mask, m) == wild {
				m++
			}
			ma, na = m, n
		}
		if at(mask, m) == 0 {
			if at(name, n) == 0 {
				return true
			}
			if ma < 0 {
				return false
			}
			m--
			for m > 0 && at(mask, m) == '?' {
				m--
			}
			if at(mask, m) == wild {
				return true
			}
			m = ma
			na++
			n = na
		} else if at(name, n) == 0 {
			for at(mask, m) == wild {
				m++
			}
			return at(mask, m) == 0
		}
		mc, nc := at(mask, m), at(name, n)
		if lower(mc) != lower(nc) && !(mc == '_' && nc == ' ') && mc != '?' {
			if ma < 0 {
				return false
			}
			m = ma
			na++
			n = na
		} else {
			m++
			n++
		}
	}
}

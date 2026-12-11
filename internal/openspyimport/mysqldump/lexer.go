package mysqldump

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
)

type tokKind uint8

const (
	tokEOF    tokKind = iota
	tokWord           // bare word: keyword, identifier, NULL, charset introducer
	tokIdent          // `quoted identifier`
	tokString         // '...' or "..."
	tokNumber         // integer or decimal literal, text kept
	tokBinary         // 0x.., X'..', b'..', 0b..
	tokPunct          // any other single byte
)

type token struct {
	kind tokKind
	text []byte
	off  int64
	line int
}

func (t token) is(kind tokKind, text string) bool {
	if t.kind != kind || len(t.text) != len(text) {
		return false
	}
	for i := range len(text) {
		if lower(t.text[i]) != lower(text[i]) {
			return false
		}
	}
	return true
}

func (t token) punct(c byte) bool { return t.kind == tokPunct && len(t.text) == 1 && t.text[0] == c }

// lexer splits MySQL dump text into tokens, skipping whitespace and comments
// (including /*!NNNNN ... */ version comments, whose content is not needed).
type lexer struct {
	r    *bufio.Reader
	off  int64 // offset of the next byte
	line int
	// discard drops string contents (indexing only needs boundaries).
	discard bool
}

func newLexer(r io.Reader, off int64, line int) *lexer {
	return &lexer{r: bufio.NewReaderSize(r, 1<<16), off: off, line: line}
}

// SyntaxError reports malformed dump text; it never quotes the text.
type SyntaxError struct {
	Line int
	Msg  string
}

func (e *SyntaxError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

func (l *lexer) fail(msg string) error { return &SyntaxError{Line: l.line, Msg: msg} }

func (l *lexer) read() (byte, error) {
	c, err := l.r.ReadByte()
	if err != nil {
		return 0, err
	}
	l.off++
	if c == '\n' {
		l.line++
	}
	return c, nil
}

func (l *lexer) unread() {
	_ = l.r.UnreadByte()
	l.off--
	if b, _ := l.r.Peek(1); len(b) == 1 && b[0] == '\n' {
		l.line--
	}
}

func (l *lexer) peek(n int) []byte {
	b, _ := l.r.Peek(n)
	return b
}

func (l *lexer) next() (token, error) {
	for {
		c, err := l.read()
		if errors.Is(err, io.EOF) {
			return token{kind: tokEOF, off: l.off, line: l.line}, nil
		}
		if err != nil {
			return token{}, err
		}
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			continue
		case c == '#':
			if err := l.skipLine(); err != nil {
				return token{}, err
			}
			continue
		case c == '-' && l.lineComment():
			if err := l.skipLine(); err != nil {
				return token{}, err
			}
			continue
		case c == '/' && string(l.peek(1)) == "*":
			if err := l.skipBlock(); err != nil {
				return token{}, err
			}
			continue
		}
		t := token{off: l.off - 1, line: l.line}
		switch {
		case c == '\'' || c == '"':
			t.kind = tokString
			t.text, err = l.quoted(c, true)
		case c == '`':
			t.kind = tokIdent
			t.text, err = l.quoted('`', false)
		case isDigit(c) || ((c == '-' || c == '+' || c == '.') && l.numberFollows(c)):
			t.kind, t.text, err = l.number(c)
		case isWordByte(c):
			t.kind, t.text, err = l.word(c)
		default:
			t.kind, t.text = tokPunct, []byte{c}
		}
		if err != nil {
			return token{}, err
		}
		return t, nil
	}
}

// lineComment reports "--" followed by whitespace, a control byte or EOF.
func (l *lexer) lineComment() bool {
	b := l.peek(2)
	return len(b) >= 1 && b[0] == '-' && (len(b) == 1 || b[1] <= ' ')
}

func (l *lexer) skipLine() error {
	for {
		c, err := l.read()
		if errors.Is(err, io.EOF) || c == '\n' {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (l *lexer) skipBlock() error {
	if _, err := l.read(); err != nil { // the '*'
		return err
	}
	star := false
	for {
		c, err := l.read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return l.fail("unterminated comment")
			}
			return err
		}
		if star && c == '/' {
			return nil
		}
		star = c == '*'
	}
}

func (l *lexer) numberFollows(c byte) bool {
	b := l.peek(2)
	if len(b) == 0 {
		return false
	}
	if isDigit(b[0]) {
		return true
	}
	return c != '.' && b[0] == '.' && len(b) == 2 && isDigit(b[1])
}

// quoted reads up to the closing quote q: a doubled quote stands for itself,
// and in strings backslash escapes are MySQL's.
func (l *lexer) quoted(q byte, escapes bool) ([]byte, error) {
	var buf []byte
	start := l.line
	keep := !l.discard || q == '`'
	add := func(b ...byte) {
		if keep {
			buf = append(buf, b...)
		}
	}
	for {
		c, err := l.read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, &SyntaxError{Line: start, Msg: "unterminated quoted value"}
			}
			return nil, err
		}
		switch {
		case c == q:
			if b := l.peek(1); len(b) == 1 && b[0] == q {
				_, _ = l.read()
				add(q)
				continue
			}
			if buf == nil {
				buf = []byte{}
			}
			return buf, nil
		case c == '\\' && escapes:
			e, err := l.read()
			if err != nil {
				return nil, &SyntaxError{Line: start, Msg: "unterminated quoted value"}
			}
			switch e {
			case '0':
				add(0)
			case 'b':
				add('\b')
			case 'n':
				add('\n')
			case 'r':
				add('\r')
			case 't':
				add('\t')
			case 'Z':
				add(0x1a)
			case '%', '_': // MySQL keeps the backslash for these
				add('\\', e)
			default:
				add(e)
			}
		default:
			add(c)
		}
	}
}

func (l *lexer) number(first byte) (tokKind, []byte, error) {
	if first == '0' {
		if b := l.peek(1); len(b) == 1 && (b[0] == 'x' || b[0] == 'X' || b[0] == 'b' || b[0] == 'B') {
			_, _ = l.read()
			digits := l.run(isHexDigit)
			v, err := l.binary(b[0]|0x20 == 'x', digits)
			return tokBinary, v, err
		}
	}
	text := []byte{first}
	prev := first
	for {
		c, err := l.read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return 0, nil, err
		}
		if isDigit(c) || c == '.' || c == 'e' || c == 'E' ||
			((c == '-' || c == '+') && (prev == 'e' || prev == 'E')) {
			text = append(text, c)
			prev = c
			continue
		}
		l.unread()
		break
	}
	return tokNumber, text, nil
}

func (l *lexer) run(ok func(byte) bool) []byte {
	var out []byte
	for {
		c, err := l.read()
		if err != nil {
			return out
		}
		if !ok(c) {
			l.unread()
			return out
		}
		out = append(out, c)
	}
}

func (l *lexer) word(first byte) (tokKind, []byte, error) {
	text := append([]byte{first}, l.run(isWordByte)...)
	if b := l.peek(1); len(text) == 1 && len(b) == 1 && b[0] == '\'' {
		switch first | 0x20 {
		case 'x', 'b':
			_, _ = l.read()
			digits, err := l.quoted('\'', false)
			if err != nil {
				return 0, nil, err
			}
			v, err := l.binary(first|0x20 == 'x', digits)
			return tokBinary, v, err
		case 'n': // national string
			_, _ = l.read()
			s, err := l.quoted('\'', true)
			return tokString, s, err
		}
	}
	return tokWord, text, nil
}

func (l *lexer) binary(isHex bool, digits []byte) ([]byte, error) {
	if l.discard {
		return nil, nil
	}
	if isHex {
		if len(digits)%2 == 1 {
			digits = append([]byte{'0'}, digits...)
		}
		out := make([]byte, len(digits)/2)
		if _, err := hex.Decode(out, digits); err != nil {
			return nil, l.fail("invalid hex literal")
		}
		return out, nil
	}
	n, ok := new(big.Int).SetString(string(digits), 2)
	if !ok && len(digits) > 0 {
		return nil, l.fail("invalid bit literal")
	}
	if !ok || n.Sign() == 0 {
		return []byte{0}, nil
	}
	return n.Bytes(), nil
}

func isDigit(c byte) bool    { return c >= '0' && c <= '9' }
func isHexDigit(c byte) bool { return isDigit(c) || (c|0x20 >= 'a' && c|0x20 <= 'f') }
func isWordByte(c byte) bool {
	return isDigit(c) || (c|0x20 >= 'a' && c|0x20 <= 'z') || c == '_' || c == '$' || c >= 0x80
}
func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 32
	}
	return c
}

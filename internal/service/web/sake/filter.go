package sake

import (
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// The SAKE filter language as OpenSpy parsed it (modules/Tokenizer): a
// tokenizer, a precedence-only shunting yard and a MongoDB match document.

type tokenKind int

const (
	tokNone tokenKind = iota
	tokString
	tokInt
	tokVariable
	tokEquals
	tokAnd
	tokOr
	tokGreater
	tokGreaterEqual
	tokLess
	tokLessEqual
)

type token struct {
	kind tokenKind
	str  string
	num  int64
}

func (t token) isOperator() bool { return t.kind >= tokEquals }
func (t token) isOperand() bool  { return t.kind >= tokString && t.kind <= tokVariable }

func (t token) precedence() int {
	switch t.kind {
	case tokAnd:
		return 2
	case tokOr:
		return 1
	}
	return 3
}

// operators in upstream's matching order (TryReadOperand's dict order).
var operators = []struct {
	text string
	kind tokenKind
}{
	{"==", tokEquals}, {"=", tokEquals}, {"&&", tokAnd}, {"and", tokAnd}, {"||", tokOr}, {"or", tokOr},
	{">=", tokGreaterEqual}, {">", tokGreater}, {"<=", tokLessEqual}, {"<", tokLess},
}

// tryOperator matches an operator after leading whitespace, case-insensitively.
func tryOperator(s string) (tokenKind, int, bool) {
	trimmed := strings.TrimLeftFunc(s, unicode.IsSpace)
	lead := len(s) - len(trimmed)
	for _, op := range operators {
		if len(trimmed) >= len(op.text) && strings.EqualFold(trimmed[:len(op.text)], op.text) {
			return op.kind, len(op.text) + lead, true
		}
	}
	return tokNone, 0, false
}

type parseState int

const (
	readValue parseState = iota
	readVariable
	readInt
	readString
)

var errFilter = errors.New("sake: bad filter")

// tokenize ports TokenParser.ParseTokens; a nil token is upstream's None.
func tokenize(filter string) ([]*token, error) {
	var out []*token
	rest := filter
	for rest != "" {
		if kind, n, ok := tryOperator(rest); ok {
			out = append(out, &token{kind: kind})
			rest = rest[n:]
			continue
		}
		state := readValue
		var acc strings.Builder
		skip := 0
		for _, c := range rest {
			cont := true
			if state == readValue {
				if unicode.IsLetter(c) {
					state = readVariable
				}
				if unicode.IsDigit(c) {
					state = readInt
				}
				if c == '\'' || c == '"' {
					state = readString
					skip += utf8.RuneLen(c)
					continue
				}
				if c == ' ' {
					skip++
					continue
				}
			}
			switch {
			case state == readString && (c == '\'' || c == '"'):
				skip += utf8.RuneLen(c)
				cont = false
			case state == readInt && !unicode.IsDigit(c):
				cont = false
			case state == readVariable && !(unicode.IsLetter(c) || unicode.IsDigit(c) || c == '_'):
				cont = false
			}
			if !cont {
				break
			}
			acc.WriteRune(c)
			skip += utf8.RuneLen(c)
		}
		value := strings.TrimSpace(acc.String())
		var tok *token
		switch state {
		case readVariable:
			if kind, _, ok := tryOperator(value); ok {
				tok = &token{kind: kind}
			} else {
				tok = &token{kind: tokVariable, str: value}
			}
		case readInt:
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return nil, errFilter
			}
			tok = &token{kind: tokInt, num: n}
		case readString:
			tok = &token{kind: tokString, str: value}
		}
		out = append(out, tok)
		if skip == 0 {
			return nil, errFilter // upstream loops forever here
		}
		rest = rest[min(skip, len(rest)):]
	}
	return out, nil
}

// toRPN ports RPNConverter: no parentheses, left-associative by precedence.
func toRPN(tokens []*token) []*token {
	var out, stack []*token
	for _, t := range tokens {
		switch {
		case t == nil:
		case t.isOperand():
			out = append(out, t)
		case t.isOperator():
			for len(stack) > 0 && stack[len(stack)-1].precedence() >= t.precedence() {
				out = append(out, stack[len(stack)-1])
				stack = stack[:len(stack)-1]
			}
			stack = append(stack, t)
		}
	}
	for i := len(stack) - 1; i >= 0; i-- {
		out = append(out, stack[i])
	}
	return out
}

// node is a converted token: a value (path, literal) or an operator.
type node struct {
	tok         *token
	left, right *node
}

// Filter is a parsed SAKE filter.
type Filter struct{ root *node }

// ParseFilter parses a filter; errors are request failures (HTTP 500).
func ParseFilter(s string) (*Filter, error) {
	tokens, err := tokenize(s)
	if err != nil {
		return nil, err
	}
	var stack []*node
	for _, t := range toRPN(tokens) {
		if t.isOperand() {
			stack = append(stack, &node{tok: t})
			continue
		}
		if len(stack) < 2 {
			return nil, errFilter
		}
		r, l := stack[len(stack)-1], stack[len(stack)-2]
		stack = append(stack[:len(stack)-2], &node{tok: t, left: l, right: r})
	}
	if len(stack) != 1 {
		return nil, errFilter
	}
	f := &Filter{root: stack[0]}
	if err := f.root.validate(); err != nil {
		return nil, err
	}
	return f, nil
}

// validate rejects documents MongoDB refused: logical operands that are not
// documents and comparisons keyed by a number or a document.
func (n *node) validate() error {
	switch n.tok.kind {
	case tokAnd, tokOr:
		for _, c := range []*node{n.left, n.right} {
			if !c.tok.isOperator() {
				return errFilter
			}
			if err := c.validate(); err != nil {
				return err
			}
		}
	case tokEquals, tokGreater, tokGreaterEqual, tokLess, tokLessEqual:
		if n.left.tok.kind != tokVariable && n.left.tok.kind != tokString {
			return errFilter
		}
	default:
		return errFilter // a bare value is not a match document
	}
	return nil
}

// reservedKeys are record attributes rather than fields.
func isReserved(name string) bool {
	switch name {
	case "ownerid", "tableid", "recordid", "row":
		return true
	}
	return false
}

// path is the MongoDB field path a variable stood for.
func variablePath(name string) string {
	if isReserved(name) {
		return name
	}
	return "data." + name + ".value"
}

// Mongo-style value: kinds are ordered as MongoDB's BSON comparison order.
type mval struct {
	kind int // 1 null, 2 number, 3 string, 8 bool, 9 date
	num  float64
	str  string
	b    bool
	t    time.Time
}

const (
	kindMissing = 0
	kindNull    = 1
	kindNumber  = 2
	kindString  = 3
	kindDoc     = 4
	kindBool    = 8
	kindDate    = 9
)

// fieldValue is a stored field as MongoDB held it.
func fieldValue(f storage.SakeField) mval {
	switch f.Type {
	case "ascii", "unicode", "binary":
		if f.Null {
			return mval{kind: kindNull}
		}
		return mval{kind: kindString, str: f.Value}
	case "byte", "short", "int", "float":
		v, err := strconv.ParseFloat(f.Value, 64)
		if err != nil {
			return mval{kind: kindNull}
		}
		return mval{kind: kindNumber, num: v}
	case "boolean":
		return mval{kind: kindBool, b: f.Value == "true"}
	case "datetime":
		t, err := time.Parse(time.RFC3339Nano, f.Value)
		if err != nil {
			return mval{kind: kindNull}
		}
		return mval{kind: kindDate, t: t}
	}
	return mval{kind: kindMissing}
}

// lookup resolves a MongoDB path on a record.
func lookup(r storage.SakeRecord, path string) mval {
	switch path {
	case "ownerid":
		return mval{kind: kindNumber, num: float64(r.OwnerID)}
	case "recordid":
		return mval{kind: kindNumber, num: float64(r.RecordID)}
	case "tableid":
		return mval{kind: kindString, str: r.Table}
	case "gameid":
		return mval{kind: kindNumber, num: float64(r.GameID)}
	}
	if name, ok := strings.CutPrefix(path, "data."); ok {
		if name, ok := strings.CutSuffix(name, ".value"); ok {
			if f, ok := r.Fields[name]; ok {
				return fieldValue(f)
			}
		}
	}
	return mval{kind: kindMissing}
}

func literal(n *node) mval {
	switch n.tok.kind {
	case tokInt:
		return mval{kind: kindNumber, num: float64(n.tok.num)}
	case tokString:
		return mval{kind: kindString, str: n.tok.str}
	case tokVariable:
		return mval{kind: kindString, str: variablePath(n.tok.str)}
	}
	return mval{kind: kindDoc}
}

// compare orders a and b as MongoDB does (type order, then value).
func compare(a, b mval) int {
	ka, kb := a.kind, b.kind
	if ka == kindMissing {
		ka = kindNull
	}
	if kb == kindMissing {
		kb = kindNull
	}
	if ka != kb {
		return cmpInt(ka, kb)
	}
	switch ka {
	case kindNumber:
		switch {
		case a.num < b.num:
			return -1
		case a.num > b.num:
			return 1
		}
	case kindString:
		return strings.Compare(a.str, b.str)
	case kindBool:
		if a.b != b.b {
			if !a.b {
				return -1
			}
			return 1
		}
	case kindDate:
		return a.t.Compare(b.t)
	}
	return 0
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Match reports whether the record matches the filter.
func (f *Filter) Match(r storage.SakeRecord) bool { return f.root.match(r) }

func (n *node) match(r storage.SakeRecord) bool {
	switch n.tok.kind {
	case tokAnd:
		return n.left.match(r) && n.right.match(r)
	case tokOr:
		return n.left.match(r) || n.right.match(r)
	}
	var field mval
	if n.left.tok.kind == tokVariable {
		field = lookup(r, variablePath(n.left.tok.str))
	} else {
		field = lookup(r, n.left.tok.str)
	}
	want := literal(n.right)
	if want.kind == kindDoc {
		return false
	}
	// Comparisons match only values of the same type class.
	if field.kind != want.kind {
		return false
	}
	c := compare(field, want)
	switch n.tok.kind {
	case tokEquals:
		return c == 0
	case tokGreater:
		return c > 0
	case tokGreaterEqual:
		return c >= 0
	case tokLess:
		return c < 0
	case tokLessEqual:
		return c <= 0
	}
	return false
}

// SortKey is one term of a sort string.
type SortKey struct {
	Path string
	Desc bool
}

// ParseSort ports MongoSortFactory: "a desc, b" by comma; a repeated key
// keeps its first position and its last direction, as a Python dict does.
func ParseSort(s string) []SortKey {
	var out []SortKey
	for _, group := range strings.Split(s, ",") {
		items := strings.Split(strings.TrimSpace(group), " ")
		k := SortKey{Path: variablePath(items[0])}
		if len(items) > 1 && strings.ToLower(items[1]) == "desc" {
			k.Desc = true
		}
		dup := false
		for i := range out {
			if out[i].Path == k.Path {
				out[i].Desc, dup = k.Desc, true
			}
		}
		if !dup {
			out = append(out, k)
		}
	}
	return out
}

// lessBySort orders records by keys, then by record ID.
func lessBySort(keys []SortKey, a, b storage.SakeRecord) int {
	for _, k := range keys {
		c := compare(lookup(a, k.Path), lookup(b, k.Path))
		if k.Desc {
			c = -c
		}
		if c != 0 {
			return c
		}
	}
	return cmpInt64(a.RecordID, b.RecordID)
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

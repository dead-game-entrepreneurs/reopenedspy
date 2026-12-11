// Package mysqldump reads the rows of mysqldump SQL files without a MySQL
// server: CREATE TABLE column lists and INSERT (or REPLACE) statements with
// extended inserts, MySQL string escapes, NULL, hex, bit and _binary
// literals. Everything else in the file is skipped.
package mysqldump

import (
	"fmt"
	"io"
	"strings"
)

// Kind is a literal's type.
type Kind uint8

const (
	Null   Kind = iota
	Number      // Data is the literal's text
	String      // Data is the unescaped bytes
	Binary      // Data is the decoded bytes (0x.., X'..', b'..', _binary '..')
)

// Value is one column value of a row.
type Value struct {
	Kind Kind
	Data []byte
}

// Row is one inserted row. Columns are lowercased names in Values order.
type Row struct {
	Table   string
	Columns []string
	Values  []Value
	// Line is the line of the row's INSERT statement.
	Line int
}

type position struct {
	off  int64
	line int
}

type table struct {
	columns []string
	inserts []position
}

// Dump is an indexed dump file: OpenDump reads it once to find each table's
// columns and INSERT statements; Rows reads one table's rows.
type Dump struct {
	r      io.ReadSeeker
	tables map[string]*table
	order  []string
}

// OpenDump indexes r. Table names are lowercased, without a database
// qualifier.
func OpenDump(r io.ReadSeeker) (*Dump, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	d := &Dump{r: r, tables: map[string]*table{}}
	l := newLexer(r, 0, 1)
	for {
		t, err := l.next()
		if err != nil {
			return nil, err
		}
		switch {
		case t.kind == tokEOF:
			return d, nil
		case t.punct(';'):
			continue
		case t.is(tokWord, "CREATE"):
			err = d.indexCreate(l)
		case t.is(tokWord, "INSERT") || t.is(tokWord, "REPLACE"):
			l.discard = true
			var name string
			if name, err = insertTable(l); err == nil {
				tb := d.table(name)
				tb.inserts = append(tb.inserts, position{t.off, t.line})
				err = skipStatement(l)
			}
			l.discard = false
		default:
			l.discard = true
			err = skipStatement(l)
			l.discard = false
		}
		if err != nil {
			return nil, err
		}
	}
}

func (d *Dump) table(name string) *table {
	tb := d.tables[name]
	if tb == nil {
		tb = &table{}
		d.tables[name] = tb
		d.order = append(d.order, name)
	}
	return tb
}

// Tables lists the tables the dump creates or inserts into, in file order.
func (d *Dump) Tables() []string { return append([]string(nil), d.order...) }

// Has reports whether the dump creates or inserts into a table.
func (d *Dump) Has(name string) bool { return d.tables[strings.ToLower(name)] != nil }

// Columns is the table's CREATE TABLE column list (nil without one).
func (d *Dump) Columns(name string) []string {
	if tb := d.tables[strings.ToLower(name)]; tb != nil {
		return append([]string(nil), tb.columns...)
	}
	return nil
}

// Inserts counts the table's INSERT statements.
func (d *Dump) Inserts(name string) int {
	if tb := d.tables[strings.ToLower(name)]; tb != nil {
		return len(tb.inserts)
	}
	return 0
}

// Rows calls fn for each row inserted into the table, in file order. An
// INSERT without a column list uses the CREATE TABLE columns.
func (d *Dump) Rows(name string, fn func(Row) error) error {
	name = strings.ToLower(name)
	tb := d.tables[name]
	if tb == nil {
		return nil
	}
	for _, pos := range tb.inserts {
		if _, err := d.r.Seek(pos.off, io.SeekStart); err != nil {
			return err
		}
		l := newLexer(d.r, pos.off, pos.line)
		if _, err := l.next(); err != nil { // INSERT or REPLACE
			return err
		}
		if err := insertRows(l, name, tb.columns, pos.line, fn); err != nil {
			return err
		}
	}
	return nil
}

// name reads a possibly qualified table name and returns its last part.
func name(l *lexer, first token) (string, token, error) {
	var last string
	t := first
	for {
		if t.kind != tokWord && t.kind != tokIdent {
			return "", t, l.fail("expected a table name")
		}
		last = strings.ToLower(string(t.text))
		next, err := l.next()
		if err != nil || !next.punct('.') {
			return last, next, err
		}
		if t, err = l.next(); err != nil {
			return "", t, err
		}
	}
}

func insertTable(l *lexer) (string, error) {
	n, _, err := insertHeader(l)
	return n, err
}

// insertHeader reads "[modifiers] [INTO] name" and returns the token after.
func insertHeader(l *lexer) (string, token, error) {
	t, err := l.next()
	for err == nil && (t.is(tokWord, "LOW_PRIORITY") || t.is(tokWord, "DELAYED") ||
		t.is(tokWord, "HIGH_PRIORITY") || t.is(tokWord, "IGNORE") || t.is(tokWord, "INTO")) {
		t, err = l.next()
	}
	if err != nil {
		return "", t, err
	}
	return name(l, t)
}

func skipStatement(l *lexer) error {
	for {
		t, err := l.next()
		if err != nil || t.kind == tokEOF || t.punct(';') {
			return err
		}
	}
}

var constraintWords = map[string]bool{
	"primary": true, "key": true, "index": true, "unique": true, "constraint": true, "foreign": true,
	"fulltext": true, "spatial": true, "check": true, "period": true,
}

// indexCreate records a CREATE TABLE statement's column names.
func (d *Dump) indexCreate(l *lexer) error {
	t, err := l.next()
	if err == nil && t.is(tokWord, "TEMPORARY") {
		t, err = l.next()
	}
	if err != nil || !t.is(tokWord, "TABLE") {
		if err == nil {
			err = skipStatement(l)
		}
		return err
	}
	if t, err = l.next(); err != nil {
		return err
	}
	if t.is(tokWord, "IF") { // IF NOT EXISTS
		for range 2 {
			if _, err = l.next(); err != nil {
				return err
			}
		}
		if t, err = l.next(); err != nil {
			return err
		}
	}
	n, t, err := name(l, t)
	if err != nil {
		return err
	}
	if !t.punct('(') { // CREATE TABLE ... LIKE / AS SELECT
		return skipStatement(l)
	}
	var cols []string
	depth, itemStart := 1, true
	for depth > 0 {
		if t, err = l.next(); err != nil {
			return err
		}
		switch {
		case t.kind == tokEOF:
			return l.fail("unterminated CREATE TABLE")
		case t.punct('('):
			depth++
		case t.punct(')'):
			depth--
		case t.punct(',') && depth == 1:
			itemStart = true
			continue
		case itemStart && depth == 1 && t.kind == tokIdent:
			cols = append(cols, strings.ToLower(string(t.text)))
		case itemStart && depth == 1 && t.kind == tokWord && !constraintWords[strings.ToLower(string(t.text))]:
			cols = append(cols, strings.ToLower(string(t.text)))
		}
		itemStart = false
	}
	d.table(n).columns = cols
	return skipStatement(l)
}

// insertRows parses one INSERT statement after its first keyword.
func insertRows(l *lexer, table string, created []string, line int, fn func(Row) error) error {
	_, t, err := insertHeader(l)
	if err != nil {
		return err
	}
	cols := created
	if t.punct('(') {
		cols = nil
		for {
			if t, err = l.next(); err != nil {
				return err
			}
			if t.kind != tokIdent && t.kind != tokWord {
				return l.fail("expected a column name")
			}
			cols = append(cols, strings.ToLower(string(t.text)))
			if t, err = l.next(); err != nil {
				return err
			}
			if t.punct(')') {
				break
			}
			if !t.punct(',') {
				return l.fail("expected , or ) in the column list")
			}
		}
		if t, err = l.next(); err != nil {
			return err
		}
	}
	if !t.is(tokWord, "VALUES") && !t.is(tokWord, "VALUE") {
		return l.fail("only INSERT ... VALUES statements are supported")
	}
	if cols == nil {
		return fmt.Errorf("line %d: table %s: INSERT without a column list and no CREATE TABLE before it", line, table)
	}
	for {
		if t, err = l.next(); err != nil {
			return err
		}
		if !t.punct('(') {
			return l.fail("expected ( before a row")
		}
		vals, err := tuple(l)
		if err != nil {
			return err
		}
		if len(vals) != len(cols) {
			return fmt.Errorf("line %d: table %s: a row has %d values for %d columns", line, table, len(vals), len(cols))
		}
		if err := fn(Row{Table: table, Columns: cols, Values: vals, Line: line}); err != nil {
			return err
		}
		if t, err = l.next(); err != nil {
			return err
		}
		switch {
		case t.punct(','):
			continue
		case t.punct(';') || t.kind == tokEOF:
			return nil
		case t.is(tokWord, "ON"): // ON DUPLICATE KEY UPDATE
			return skipStatement(l)
		default:
			return l.fail("expected , or ; after a row")
		}
	}
}

func tuple(l *lexer) ([]Value, error) {
	var vals []Value
	for {
		v, err := value(l)
		if err != nil {
			return nil, err
		}
		vals = append(vals, v)
		t, err := l.next()
		if err != nil {
			return nil, err
		}
		if t.punct(')') {
			return vals, nil
		}
		if !t.punct(',') {
			return nil, l.fail("expected , or ) in a row")
		}
	}
}

func value(l *lexer) (Value, error) {
	t, err := l.next()
	if err != nil {
		return Value{}, err
	}
	switch t.kind {
	case tokString:
		return Value{Kind: String, Data: t.text}, nil
	case tokNumber:
		return Value{Kind: Number, Data: t.text}, nil
	case tokBinary:
		return Value{Kind: Binary, Data: t.text}, nil
	case tokWord:
		switch {
		case t.is(tokWord, "NULL"):
			return Value{Kind: Null}, nil
		case t.is(tokWord, "TRUE"):
			return Value{Kind: Number, Data: []byte("1")}, nil
		case t.is(tokWord, "FALSE"):
			return Value{Kind: Number, Data: []byte("0")}, nil
		case t.text[0] == '_': // charset introducer: _binary '...', _utf8mb4 0x...
			v, err := value(l)
			if err != nil {
				return Value{}, err
			}
			if v.Kind == Null || v.Kind == Number {
				return Value{}, l.fail("expected a string after a charset introducer")
			}
			if t.is(tokWord, "_binary") {
				v.Kind = Binary
			} else {
				v.Kind = String
			}
			return v, nil
		}
	case tokEOF:
		return Value{}, l.fail("unexpected end of file in a row")
	}
	return Value{}, l.fail("unsupported value in a row")
}

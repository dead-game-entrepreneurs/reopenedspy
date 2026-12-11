// Package openspyimport copies an OpenSpy MySQL database, given as mysqldump
// files, into ReOpenedSpy's storage once, at cutover (docs/import.md). It keeps
// upstream IDs, skips and counts rows that break ReOpenedSpy's rules, and never
// prints emails, passwords, CD keys or hashes.
package openspyimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/openspyimport/mysqldump"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Store is the storage the import writes through (storage.Postgres in
// production, storage.Memory in tests).
type Store interface {
	AnyUsers(ctx context.Context) (bool, error)
	ImportUser(ctx context.Context, u storage.User) (bool, error)
	ImportProfile(ctx context.Context, p storage.Profile) (bool, error)
	AddBuddy(ctx context.Context, from, to int64) error
	AddBlock(ctx context.Context, from, to int64) error
	ImportPersistData(ctx context.Context, k storage.PersistKey, d storage.PersistData) (bool, error)
	ImportPersistValue(ctx context.Context, k storage.PersistKey, v storage.PersistValue) (bool, error)
	ImportCDKey(ctx context.Context, k storage.CDKey) (bool, error)
	ImportProfileCDKey(ctx context.Context, id, cdkeyID int64, profileID int) (bool, error)
	SetCDKeyRule(ctx context.Context, gameID int, failIfNotFound bool) error
	ImportPeerchatUsermode(ctx context.Context, m storage.PeerchatUsermode) (bool, error)
	ImportPeerchatChanprops(ctx context.Context, p storage.PeerchatChanprops) (bool, error)
	SetPeerchatOper(ctx context.Context, profileID, flags int) error
}

// Options selects the dumps and the mode.
type Options struct {
	// GameTracker, KeyMaster and Peerchat are mysqldump paths (empty: skip);
	// one file holding several databases may be given for each.
	GameTracker, KeyMaster, Peerchat string
	// DryRun parses and checks everything and writes nothing; the store
	// may then be nil.
	DryRun bool
	// AllowNonEmpty imports into a store that already has users; rows whose
	// IDs exist are counted as present (this resumes an interrupted import).
	AllowNonEmpty bool
	// Now decides which usermodes and chanprops have expired (zero: now).
	Now time.Time
	// Report, when set, receives each table's summary as it finishes.
	Report io.Writer
	// Seal, when set, encrypts each imported password for proofs that need
	// it (the server's REOPENEDSPY_PASSWORD_KEY_FILE vault).
	Seal func(password string) []byte
}

// ErrNotEmpty refuses an import into a store that already has users.
var ErrNotEmpty = errors.New("the database already has users; import into a new database, or pass -allow-nonempty to resume an interrupted import")

// Result is the outcome per table, in import order.
type Result struct {
	DryRun bool
	Tables []TableResult
	// IgnoredTables lists, per dump, tables it holds that have no place in
	// ReOpenedSpy.
	IgnoredTables map[string][]string
}

// Table returns one table's result.
func (r *Result) Table(name string) TableResult {
	for _, t := range r.Tables {
		if t.Table == name {
			return t
		}
	}
	return TableResult{Table: name}
}

// TableResult counts one table's rows. Every row is imported, present or
// skipped; Notes count imported rows that were adjusted.
type TableResult struct {
	Dump, Table string
	// Absent: the dump has neither a CREATE TABLE nor rows for it.
	Absent                  bool
	Rows, Imported, Present int
	Skipped, Notes          map[string]int
	// IgnoredColumns are dump columns this importer does not read.
	IgnoredColumns []string
}

// SkippedTotal sums the skip reasons.
func (t TableResult) SkippedTotal() int {
	n := 0
	for _, c := range t.Skipped {
		n += c
	}
	return n
}

func (t *TableResult) skip(reason string) {
	if t.Skipped == nil {
		t.Skipped = map[string]int{}
	}
	t.Skipped[reason]++
}

func (t *TableResult) note(reason string) {
	if t.Notes == nil {
		t.Notes = map[string]int{}
	}
	t.Notes[reason]++
}

// spec describes one upstream table: the columns read, those required, and
// the row handler, which returns only errors that abort the import.
type spec struct {
	table    string
	known    []string
	required []string
	row      func(im *importer, r *rowReader, t *TableResult) error
}

type dumpSpec struct {
	name   string // flag name without the dash
	path   string
	tables []spec
}

// Import runs the import. Errors (ErrNotEmpty, a bad dump, storage failures)
// keep rows written before them; a rerun with AllowNonEmpty continues.
func Import(ctx context.Context, store Store, opts Options) (*Result, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if !opts.DryRun {
		if store == nil {
			return nil, errors.New("openspyimport: no store")
		}
		found, err := store.AnyUsers(ctx)
		if err != nil {
			return nil, err
		}
		if found && !opts.AllowNonEmpty {
			return nil, ErrNotEmpty
		}
	} else {
		store = nil
	}
	dumps := []dumpSpec{
		{"gametracker", opts.GameTracker, gameTrackerTables},
		{"keymaster", opts.KeyMaster, keyMasterTables},
		{"peerchat", opts.Peerchat, peerchatTables},
	}
	// Index every dump first so a file that does not parse stops the import
	// before anything is written.
	opened := map[string]*mysqldump.Dump{}
	for _, ds := range dumps {
		if ds.path == "" {
			continue
		}
		f, err := os.Open(ds.path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		d, err := mysqldump.OpenDump(f)
		if err != nil {
			return nil, fmt.Errorf("%s dump: %w", ds.name, err)
		}
		opened[ds.name] = d
	}
	if len(opened) == 0 {
		return nil, errors.New("no dump given")
	}
	im := newImporter(ctx, store, opts)
	res := &Result{DryRun: opts.DryRun, IgnoredTables: map[string][]string{}}
	if opts.Report != nil && opts.DryRun {
		fmt.Fprintln(opts.Report, "dry run: nothing is written")
	}
	for _, ds := range dumps {
		d := opened[ds.name]
		if d == nil {
			continue
		}
		handled := map[string]bool{}
		for _, sp := range ds.tables {
			handled[sp.table] = true
			t, err := im.table(d, ds.name, sp)
			if err != nil {
				return res, err
			}
			res.Tables = append(res.Tables, t)
			if opts.Report != nil {
				writeTable(opts.Report, t)
			}
		}
		for _, name := range d.Tables() {
			if !handled[name] && d.Inserts(name) > 0 {
				res.IgnoredTables[ds.name] = append(res.IgnoredTables[ds.name], name)
			}
		}
		if ignored := res.IgnoredTables[ds.name]; len(ignored) > 0 && opts.Report != nil {
			fmt.Fprintf(opts.Report, "%s: tables not imported (no place in ReOpenedSpy): %s\n", ds.name,
				strings.Join(ignored, ", "))
		}
	}
	return res, nil
}

func (im *importer) table(d *mysqldump.Dump, dumpName string, sp spec) (TableResult, error) {
	t := TableResult{Dump: dumpName, Table: sp.table}
	if !d.Has(sp.table) {
		t.Absent = true
		return t, nil
	}
	known := map[string]bool{}
	for _, c := range sp.known {
		known[c] = true
	}
	ignored := map[string]bool{}
	var lastCols []string
	var index map[string]int
	err := d.Rows(sp.table, func(row mysqldump.Row) error {
		if !slices.Equal(row.Columns, lastCols) {
			lastCols, index = row.Columns, map[string]int{}
			for i, c := range row.Columns {
				index[c] = i
				if !known[c] {
					ignored[c] = true
				}
			}
			for _, c := range sp.required {
				if _, ok := index[c]; !ok {
					return fmt.Errorf("%s dump: line %d: table %s has no column %s", dumpName, row.Line, sp.table, c)
				}
			}
		}
		t.Rows++
		if t.Rows%1000 == 0 {
			if err := im.ctx.Err(); err != nil {
				return err
			}
		}
		r := &rowReader{index: index, row: row}
		if err := sp.row(im, r, &t); err != nil {
			return fmt.Errorf("%s dump: table %s (line %d): %w", dumpName, sp.table, row.Line, err)
		}
		return nil
	})
	t.IgnoredColumns = slices.Sorted(maps.Keys(ignored))
	return t, err
}

// write stores a checked row and reports whether it is now stored. Rule
// violations against pre-existing data are skips; other errors abort.
func (im *importer) write(t *TableResult, f func() (bool, error)) (bool, error) {
	if im.store == nil {
		t.Imported++
		return true, nil
	}
	created, err := f()
	switch {
	case err == nil && created:
		t.Imported++
		return true, nil
	case err == nil:
		t.Present++
		return true, nil
	case errors.Is(err, storage.ErrConflict):
		t.skip("conflicts with stored data")
	case errors.Is(err, storage.ErrNotFound):
		t.skip("references data not in the store")
	case errors.Is(err, storage.ErrInvalid):
		t.skip("rejected by storage as invalid")
	default:
		return false, err
	}
	return false, nil
}

func writeTable(w io.Writer, t TableResult) {
	label := t.Dump + "." + t.Table
	if t.Absent {
		fmt.Fprintf(w, "%-32s absent\n", label)
		return
	}
	fmt.Fprintf(w, "%-32s rows %d, imported %d, present %d, skipped %d\n", label, t.Rows, t.Imported,
		t.Present, t.SkippedTotal())
	for _, k := range slices.Sorted(maps.Keys(t.Skipped)) {
		fmt.Fprintf(w, "    skipped, %s: %d\n", k, t.Skipped[k])
	}
	for _, k := range slices.Sorted(maps.Keys(t.Notes)) {
		fmt.Fprintf(w, "    note, %s: %d\n", k, t.Notes[k])
	}
	if len(t.IgnoredColumns) > 0 {
		fmt.Fprintf(w, "    columns not read: %s\n", strings.Join(t.IgnoredColumns, ", "))
	}
}

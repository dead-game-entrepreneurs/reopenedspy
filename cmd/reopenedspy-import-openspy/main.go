// Command reopenedspy-import-openspy copies an OpenSpy database, given as mysqldump
// files, into ReOpenedSpy's PostgreSQL once, at cutover (docs/import.md):
//
//	REOPENEDSPY_DATABASE_URL=postgres://... reopenedspy-import-openspy -gametracker GameTracker.sql \
//	    -keymaster KeyMaster.sql -peerchat Peerchat.sql [-dry-run] [-allow-nonempty]
//
// The password comes from PGPASSWORD. -dry-run needs no database. Only counts
// per table are printed: no emails, passwords, CD keys or hashes.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/openspyimport"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	stop()
	var usage usageError
	switch {
	case errors.As(err, &usage):
		fmt.Fprintln(os.Stderr, "reopenedspy-import-openspy:", err)
		os.Exit(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, "reopenedspy-import-openspy:", err)
		os.Exit(1)
	}
}

type usageError struct{ error }

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	flags := flag.NewFlagSet("reopenedspy-import-openspy", flag.ContinueOnError)
	var opts openspyimport.Options
	flags.StringVar(&opts.GameTracker, "gametracker", "", "mysqldump of the GameTracker database (users, profiles, buddies, blocks, persist data)")
	flags.StringVar(&opts.KeyMaster, "keymaster", "", "mysqldump of the KeyMaster database (CD keys)")
	flags.StringVar(&opts.Peerchat, "peerchat", "", "mysqldump of the Peerchat database (usermodes, chanprops, operators)")
	flags.BoolVar(&opts.DryRun, "dry-run", false, "parse and check the dumps and write nothing (no database needed)")
	flags.BoolVar(&opts.AllowNonEmpty, "allow-nonempty", false, "import into a database that already has users (resumes an interrupted import)")
	if err := flags.Parse(args); err != nil {
		return usageError{err}
	}
	if flags.NArg() != 0 || (opts.GameTracker == "" && opts.KeyMaster == "" && opts.Peerchat == "") {
		flags.Usage()
		return usageError{errors.New("give at least one of -gametracker, -keymaster, -peerchat and no other arguments")}
	}
	opts.Report = out
	if opts.DryRun {
		_, err := openspyimport.Import(ctx, nil, opts)
		return err
	}
	if path := getenv("REOPENEDSPY_PASSWORD_KEY_FILE"); path != "" {
		vault, err := accounts.LoadPasswordVault(path)
		if err != nil {
			return fmt.Errorf("REOPENEDSPY_PASSWORD_KEY_FILE: %w", err)
		}
		opts.Seal = vault.Seal
	} else {
		fmt.Fprintln(out, "REOPENEDSPY_PASSWORD_KEY_FILE is not set: passwords are imported as MD5 only")
	}
	url := getenv("REOPENEDSPY_DATABASE_URL")
	if url == "" {
		return usageError{errors.New("REOPENEDSPY_DATABASE_URL is not set (the password goes in PGPASSWORD)")}
	}
	store, err := storage.OpenPostgres(ctx, url)
	if err != nil {
		return err
	}
	defer store.Close()
	_, err = openspyimport.Import(ctx, store, opts)
	return err
}

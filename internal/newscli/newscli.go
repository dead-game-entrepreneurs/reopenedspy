// Package newscli is reopenedspy-news: it lists, adds and removes the operator
// messages games fetch (docs/games/blkhwkdnps2/announcements.md, docs/games/mkarmps2).
package newscli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// UsageError is a bad command line or setup.
type UsageError struct{ error }

// Usage wraps err as a UsageError.
func Usage(err error) error { return UsageError{err} }

// Env is what Run needs besides the arguments; Now defaults to time.Now.
type Env struct {
	Store   storage.News
	Catalog *catalog.Catalog
	In      io.Reader
	Out     io.Writer
	Now     func() time.Time
}

const usage = `usage:
  reopenedspy-news list   -game NAME
  reopenedspy-news add    -game NAME [-game NAME...] [-date YYYY-MM-DD] (-text TEXT | -file PATH | -file -)
  reopenedspy-news remove -game NAME -id ID`

type games []string

func (g *games) String() string     { return strings.Join(*g, ",") }
func (g *games) Set(v string) error { *g = append(*g, v); return nil }

// Run executes one command.
func Run(ctx context.Context, args []string, env Env) error {
	if env.Now == nil {
		env.Now = time.Now
	}
	if len(args) == 0 {
		return UsageError{errors.New(usage)}
	}
	cmd := args[0]
	fs := flag.NewFlagSet("reopenedspy-news "+cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var names games
	fs.Var(&names, "game", "gamename from the catalog (repeat to add to several games)")
	date := fs.String("date", "", "date the game shows, YYYY-MM-DD (default today, UTC)")
	text := fs.String("text", "", "message text; its first line is the list headline")
	file := fs.String("file", "", "file holding the message text, or - for standard input")
	id := fs.Int64("id", 0, "message ID, as list prints it")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return UsageError{fmt.Errorf("%s: bad arguments\n%s", cmd, usage)}
	}
	var ids []int
	for _, n := range names {
		g, ok := env.Catalog.ByName(n)
		if !ok {
			return UsageError{fmt.Errorf("unknown game %q (use its gamename, e.g. blkhwkdnps2)", n)}
		}
		ids = append(ids, g.ID)
	}
	switch {
	case cmd == "list" && len(ids) == 1:
		return list(ctx, env, names[0], ids[0])
	case cmd == "add" && len(ids) > 0:
		return add(ctx, env, names, ids, *date, *text, *file)
	case cmd == "remove" && len(ids) == 1 && *id > 0:
		if err := env.Store.DeleteNews(ctx, ids[0], *id); err != nil {
			return fmt.Errorf("remove %s message %d: %w", names[0], *id, err)
		}
		fmt.Fprintf(env.Out, "removed %s message %d\n", names[0], *id)
		return nil
	}
	return UsageError{errors.New(usage)}
}

func list(ctx context.Context, env Env, name string, gameID int) error {
	msgs, err := env.Store.NewsMessages(ctx, gameID)
	if err != nil {
		return err
	}
	if len(msgs) == 0 {
		fmt.Fprintf(env.Out, "%s: no messages (the game gets the built-in welcome)\n", name)
		return nil
	}
	for _, m := range msgs {
		head, _, _ := strings.Cut(m.Body, "\n")
		if len(head) > 60 {
			head = head[:57] + "..."
		}
		fmt.Fprintf(env.Out, "%d\t%s\t%s\n", m.ID, m.Published.Format(time.DateOnly), head)
	}
	return nil
}

func add(ctx context.Context, env Env, names []string, ids []int, date, text, file string) error {
	switch {
	case (text == "") == (file == ""):
		return UsageError{errors.New("give exactly one of -text and -file")}
	case file == "-":
		b, err := io.ReadAll(env.In)
		if err != nil {
			return err
		}
		text = string(b)
	case file != "":
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		text = string(b)
	}
	published := env.Now().UTC()
	if date != "" {
		d, err := time.Parse(time.DateOnly, date)
		if err != nil {
			return UsageError{fmt.Errorf("-date %q: want YYYY-MM-DD", date)}
		}
		published = d
	}
	for i, gameID := range ids {
		m, err := env.Store.AddNews(ctx, storage.NewsMessage{GameID: gameID, Published: published, Body: text})
		if errors.Is(err, storage.ErrInvalid) {
			return UsageError{errors.New("the message is empty or dated before 2000")}
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(env.Out, "added %s message %d (%s)\n", names[i], m.ID, m.Published.Format(time.DateOnly))
	}
	return nil
}

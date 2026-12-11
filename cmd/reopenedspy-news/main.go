// Command reopenedspy-news manages the operator messages games fetch, such as
// Black Hawk Down's ANNOUNCEMENTS (docs/games/blkhwkdnps2/announcements.md).
// It uses the server's database settings; inside the container:
//
//	docker compose exec game-service /reopenedspy-news list -game blkhwkdnps2
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/newscli"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	var usage newscli.UsageError
	switch {
	case errors.As(err, &usage):
		fmt.Fprintln(os.Stderr, "reopenedspy-news:", err)
		os.Exit(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, "reopenedspy-news:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cat, err := catalog.Load()
	if err != nil {
		return err
	}
	url := os.Getenv("REOPENEDSPY_DATABASE_URL")
	if url == "" {
		return newscli.Usage(errors.New("REOPENEDSPY_DATABASE_URL is not set (the password goes in PGPASSWORD)"))
	}
	store, err := storage.OpenPostgres(ctx, url)
	if err != nil {
		return err
	}
	defer store.Close()
	return newscli.Run(ctx, os.Args[1:], newscli.Env{Store: store, Catalog: cat, In: os.Stdin, Out: os.Stdout})
}

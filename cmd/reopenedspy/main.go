// Command reopenedspy runs ReOpenedSpy, the GameSpy revival server: the services enabled
// by REOPENEDSPY_SERVICES and the health listener. Configuration comes from REOPENEDSPY_*
// environment variables.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/app"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/server"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// databaseStartupTimeout bounds connecting and migrating.
const databaseStartupTimeout = time.Minute

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check the local health listener and exit")
	flag.Parse()
	if *healthcheck {
		bind, port, err := app.HTTPEndpoint(os.LookupEnv)
		if err == nil {
			if bind.IsUnspecified() {
				bind = netip.AddrFrom4([4]byte{127, 0, 0, 1})
			}
			err = server.Healthcheck(netip.AddrPortFrom(bind, uint16(port)).String(), 3*time.Second)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	cfg, err := app.LoadConfig(os.LookupEnv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "reopenedspy: configuration:", err)
		os.Exit(2)
	}
	log := app.NewLogger(os.Stdout, cfg.LogLevel)
	cat, err := catalog.Load()
	if err != nil {
		log.Error("game catalog invalid", "err", err)
		os.Exit(1)
	}
	var enabled []string
	for _, s := range app.Services {
		if cfg.Enabled[s] {
			enabled = append(enabled, s)
		}
	}
	log.Info("starting", "services", enabled, "games", cat.Len(), "log_level", cfg.LogLevel.String())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startup, cancelStartup := context.WithTimeout(ctx, databaseStartupTimeout)
	defer cancelStartup()
	store, err := storage.OpenPostgres(startup, cfg.DatabaseURL)
	switch {
	case errors.Is(err, storage.ErrDatabaseURL):
		log.Error("database configuration invalid", "reason", "REOPENEDSPY_DATABASE_URL does not parse")
		os.Exit(2)
	case err != nil && startup.Err() == context.DeadlineExceeded:
		log.Error("database unavailable", "reason", "not ready within "+databaseStartupTimeout.String())
		os.Exit(1)
	case err != nil:
		log.Error("database unavailable", "err", err)
		os.Exit(1)
	}
	defer store.Close()
	cancelStartup()
	err = server.Run(ctx, server.Options{Config: cfg, Catalog: cat, Store: store, Log: log})
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Error("server failed", "err", err)
		os.Exit(1)
	}
	log.Info("stopped")
}

package kombat

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// PageStore lists a game's stats pages (storage.Sake satisfies it).
type PageStore interface {
	PlayerProgressPages(ctx context.Context, gameID int, pageKey string) ([]storage.PlayerProgressPage, error)
}

// LobbyKeys serves each player's current stats as the lobby keys
// b_<type>_0..5 (a peerchat KeyOverlay). Armageddon publishes these only from
// the copy it took at lobby sign-in (docs/games/mkarmps2/README.md#lobby-keys),
// so without this the lobby shows stats as of sign-in.
type LobbyKeys struct {
	log   *slog.Logger
	store PageStore
	every time.Duration
	games []*Game

	mu   sync.RWMutex
	keys map[int]map[int]map[string]string // game ID, profile ID, key
}

// NewLobbyKeys returns the overlay for games; Run keeps it current every
// interval (15s).
func NewLobbyKeys(log *slog.Logger, store PageStore, every time.Duration, games ...*Game) *LobbyKeys {
	if log == nil {
		log = slog.Default()
	}
	if every <= 0 {
		every = 15 * time.Second
	}
	return &LobbyKeys{log: log, store: store, every: every, games: games, keys: map[int]map[int]map[string]string{}}
}

// ChannelKeys are a profile's current lobby stat keys, nil when it has none.
func (l *LobbyKeys) ChannelKeys(gameID, profileID int) map[string]string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.keys[gameID][profileID]
}

// Run refreshes the keys until ctx ends.
func (l *LobbyKeys) Run(ctx context.Context) error {
	t := time.NewTicker(l.every)
	defer t.Stop()
	for {
		if err := l.Refresh(ctx); err != nil && ctx.Err() == nil {
			l.log.Error("mortal kombat lobby keys refresh failed", "err", err.Error())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Refresh rebuilds every game's keys from the stats pages.
func (l *LobbyKeys) Refresh(ctx context.Context) error {
	next := map[int]map[int]map[string]string{}
	for _, g := range l.games {
		if err := l.refresh(ctx, g, next); err != nil {
			return err
		}
	}
	l.mu.Lock()
	l.keys = next
	l.mu.Unlock()
	return nil
}

func (l *LobbyKeys) refresh(ctx context.Context, g *Game, next map[int]map[int]map[string]string) error {
	for _, gameID := range g.GameIDs() {
		pages, err := l.store.PlayerProgressPages(ctx, gameID, PageKey)
		if err != nil {
			return err
		}
		byID, standings, err := Rankings(pages, len(g.Modes))
		if err != nil {
			return err
		}
		game := map[int]map[string]string{}
		for pid, page := range byID {
			keys := map[string]string{}
			for gt := range g.Modes {
				st := Standing{ProfileID: pid, Mode: page.Modes[gt], Place: -1}
				for _, s := range standings[gt] {
					if s.ProfileID == pid {
						st = s
					}
				}
				for i, v := range gameStats(st) {
					keys["b_"+strconv.Itoa(gt)+"_"+strconv.Itoa(i)] = v
				}
			}
			game[int(pid)] = keys
		}
		next[gameID] = game
	}
	return nil
}

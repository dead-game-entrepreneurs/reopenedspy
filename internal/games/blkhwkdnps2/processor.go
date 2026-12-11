package blkhwkdnps2

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// PageKey is the player progress page holding a profile's Totals.
const PageKey = "stats"

// Snapshots are the gstats snapshots (storage.Persist satisfies it).
type Snapshots interface {
	GameSnapshots(ctx context.Context, f storage.GameSnapshotFilter) ([]storage.GameSnapshot, error)
	SetGameSnapshotProcessed(ctx context.Context, id int64, processed bool) error
}

// Pages stores the totals (storage.Sake satisfies it).
type Pages interface {
	UpdatePlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string, update func(old json.RawMessage) (json.RawMessage, error)) error
}

// Profiles finds profiles (storage.Accounts satisfies it).
type Profiles interface {
	ProfileByID(ctx context.Context, id int64) (storage.Profile, error)
}

// ProcessorDeps are the processor's dependencies.
type ProcessorDeps struct {
	Snapshots Snapshots
	Pages     Pages
	Profiles  Profiles
}

// ProcessorOptions configure the processor.
type ProcessorOptions struct {
	// GameIDs default to GameIDs, PollInterval to 30s, Batch to 50 and
	// Abandon (age after which an unfinished snapshot is dropped) to 6h.
	GameIDs      []int
	PollInterval time.Duration
	Batch        int
	Abandon      time.Duration
	Now          func() time.Time
}

// Processor adds completed snapshots to the players' totals.
type Processor struct {
	log  *slog.Logger
	deps ProcessorDeps
	opts ProcessorOptions
}

// NewProcessor returns a processor.
func NewProcessor(log *slog.Logger, deps ProcessorDeps, opts ProcessorOptions) *Processor {
	if opts.GameIDs == nil {
		opts.GameIDs = GameIDs
	}
	if opts.PollInterval == 0 {
		opts.PollInterval = 30 * time.Second
	}
	if opts.Batch == 0 {
		opts.Batch = 50
	}
	if opts.Abandon == 0 {
		opts.Abandon = 6 * time.Hour
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Processor{log: log.With("component", "blkhwkdnps2-stats"), deps: deps, opts: opts}
}

// Run processes pending snapshots every PollInterval until ctx ends.
func (p *Processor) Run(ctx context.Context) error {
	t := time.NewTicker(p.opts.PollInterval)
	defer t.Stop()
	for {
		for _, id := range p.opts.GameIDs {
			if _, err := p.ProcessPending(ctx, id); err != nil && ctx.Err() == nil {
				p.log.Warn("snapshot processing failed", "gameid", id, "err", err.Error())
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// ProcessPending handles one batch of a game's unprocessed snapshots and
// returns how many it applied.
func (p *Processor) ProcessPending(ctx context.Context, gameID int) (int, error) {
	unprocessed := false
	// A wider window: young unfinished snapshots are skipped, not counted.
	snaps, err := p.deps.Snapshots.GameSnapshots(ctx, storage.GameSnapshotFilter{GameID: &gameID, Processed: &unprocessed, Limit: 4 * p.opts.Batch})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, s := range snaps {
		if n == p.opts.Batch {
			break
		}
		done := len(s.Updates) > 0 && s.Updates[len(s.Updates)-1].Completed
		if !done {
			if p.opts.Now().Sub(s.Created) < p.opts.Abandon {
				continue
			}
			p.log.Debug("unfinished snapshot dropped", "snapshot", s.ID, "gameid", gameID)
		} else {
			if err := p.apply(ctx, s); err != nil {
				return n, err
			}
			n++
		}
		if err := p.deps.Snapshots.SetGameSnapshotProcessed(ctx, s.ID, true); err != nil {
			return n, err
		}
	}
	return n, nil
}

// apply adds the last (complete) update's players to their totals.
func (p *Processor) apply(ctx context.Context, s storage.GameSnapshot) error {
	rounds := ParseSnapshot(s.Updates[len(s.Updates)-1].Data)
	added := 0
	for _, r := range rounds {
		prof, err := p.deps.Profiles.ProfileByID(ctx, r.ProfileID)
		if errors.Is(err, storage.ErrNotFound) {
			p.log.Debug("snapshot player has no profile", "snapshot", s.ID, "profileid", r.ProfileID)
			continue
		}
		if err != nil {
			return err
		}
		err = p.deps.Pages.UpdatePlayerProgress(ctx, s.GameID, r.ProfileID, PageKey, func(old json.RawMessage) (json.RawMessage, error) {
			var t Totals
			if old != nil {
				if err := json.Unmarshal(old, &t); err != nil {
					return nil, err
				}
			}
			t.Add(r.Totals)
			return json.Marshal(t)
		})
		if err != nil {
			return err
		}
		p.log.Debug("player stats added", "snapshot", s.ID, "profileid", r.ProfileID, "user", prof.Uniquenick)
		added++
	}
	p.log.Info("game snapshot applied", "snapshot", s.ID, "gameid", s.GameID, "host_profileid", s.ProfileID, "players", added)
	return nil
}

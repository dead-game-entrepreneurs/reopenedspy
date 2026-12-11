package snapstats

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Ruleset is one game's stats rules. Its methods run on the processor's
// goroutine only.
type Ruleset interface {
	// PageKey names the player progress page holding a profile's totals.
	PageKey() string
	// Accept reports whether a round counts at all (for example, ranked only).
	Accept(r Round) bool
	// Add folds one player's round into their page (old is nil for none).
	Add(old json.RawMessage, r Round, p Player) (json.RawMessage, error)
	// Persist lists the server-written persist slots derived from a page;
	// nil when the game reads none.
	Persist(page json.RawMessage) ([]Slot, error)
}

// Slot is one server-written gstats persist slot of the page's profile.
type Slot struct {
	Type, Index int
	Data        []byte
}

// Snapshots are the stored gstats snapshots (storage.Persist satisfies it).
type Snapshots interface {
	GameSnapshot(ctx context.Context, id int64) (storage.GameSnapshot, error)
	GameSnapshots(ctx context.Context, f storage.GameSnapshotFilter) ([]storage.GameSnapshot, error)
	SetGameSnapshotProcessed(ctx context.Context, id int64, processed bool) error
}

// Pages store totals (storage.Sake satisfies it).
type Pages interface {
	UpdatePlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string, update func(old json.RawMessage) (json.RawMessage, error)) error
	PlayerProgressPages(ctx context.Context, gameID int, pageKey string) ([]storage.PlayerProgressPage, error)
}

// Profiles finds profiles (storage.Accounts satisfies it).
type Profiles interface {
	ProfileByID(ctx context.Context, id int64) (storage.Profile, error)
}

// Persist writes server-owned persist slots (storage.Persist satisfies it).
type Persist interface {
	SetPersistData(ctx context.Context, k storage.PersistKey, data []byte) (time.Time, error)
}

// Deps are the processor's dependencies.
type Deps struct {
	Snapshots Snapshots
	Pages     Pages
	Profiles  Profiles
	Persist   Persist
}

// Options configure the processor; zero values take the defaults.
type Options struct {
	// Rulesets are the games processed, by catalog game ID.
	Rulesets map[int]Ruleset
	// PollInterval (30s) is the sweep for snapshots not pushed; Batch (50)
	// bounds one sweep; Abandon (6h) is when an unfinished snapshot is dropped.
	PollInterval time.Duration
	Batch        int
	Abandon      time.Duration
	Now          func() time.Time
}

// queueSize bounds pushed snapshots waiting; the sweep picks up any dropped.
const queueSize = 256

// Processor applies completed snapshots to their players' pages.
type Processor struct {
	log   *slog.Logger
	deps  Deps
	opts  Options
	queue chan int64
}

// New returns a processor.
func New(log *slog.Logger, deps Deps, opts Options) *Processor {
	if opts.PollInterval <= 0 {
		opts.PollInterval = 30 * time.Second
	}
	if opts.Batch <= 0 {
		opts.Batch = 50
	}
	if opts.Abandon <= 0 {
		opts.Abandon = 6 * time.Hour
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Processor{log: log.With("component", "snapstats"), deps: deps, opts: opts, queue: make(chan int64, queueSize)}
}

// Handles reports whether gameID has a ruleset.
func (p *Processor) Handles(gameID int) bool { _, ok := p.opts.Rulesets[gameID]; return ok }

// SnapshotCompleted queues a completed snapshot (gstats.SnapshotProcessor);
// it never blocks the connection that reported it.
func (p *Processor) SnapshotCompleted(_ context.Context, s storage.GameSnapshot) {
	if !p.Handles(s.GameID) {
		return
	}
	select {
	case p.queue <- s.ID:
	default:
		p.log.Debug("snapshot queue full; left for the sweep", "snapshot", s.ID)
	}
}

// Run rewrites every page's persist slots (so rule changes apply), then
// processes pushed snapshots and sweeps every PollInterval until ctx ends.
func (p *Processor) Run(ctx context.Context) error {
	for id := range p.opts.Rulesets {
		if err := p.SyncPersist(ctx, id); err != nil && ctx.Err() == nil {
			p.log.Warn("persist sync failed", "gameid", id, "err", err.Error())
		}
	}
	t := time.NewTicker(p.opts.PollInterval)
	defer t.Stop()
	for {
		for id := range p.opts.Rulesets {
			if _, err := p.ProcessPending(ctx, id); err != nil && ctx.Err() == nil {
				p.log.Warn("snapshot processing failed", "gameid", id, "err", err.Error())
			}
		}
	wait:
		select {
		case <-ctx.Done():
			return ctx.Err()
		case id := <-p.queue:
			if err := p.ProcessSnapshot(ctx, id); err != nil && ctx.Err() == nil {
				p.log.Warn("snapshot processing failed", "snapshot", id, "err", err.Error())
			}
			goto wait
		case <-t.C:
		}
	}
}

// ProcessSnapshot applies one snapshot unless it is processed or unfinished.
func (p *Processor) ProcessSnapshot(ctx context.Context, id int64) error {
	s, err := p.deps.Snapshots.GameSnapshot(ctx, id)
	if err != nil || s.Processed {
		return err
	}
	if _, ok := ParseRound(s); !ok {
		return nil
	}
	return p.handle(ctx, s)
}

// ProcessPending handles one batch of a game's unprocessed snapshots and
// returns how many it applied.
func (p *Processor) ProcessPending(ctx context.Context, gameID int) (int, error) {
	if !p.Handles(gameID) {
		return 0, nil
	}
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
		if _, ok := ParseRound(s); !ok {
			if p.opts.Now().Sub(s.Created) < p.opts.Abandon {
				continue
			}
			p.log.Debug("unfinished snapshot dropped", "snapshot", s.ID, "gameid", gameID)
			if err := p.deps.Snapshots.SetGameSnapshotProcessed(ctx, s.ID, true); err != nil {
				return n, err
			}
			continue
		}
		if err := p.handle(ctx, s); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// handle applies a completed snapshot, then marks it processed.
func (p *Processor) handle(ctx context.Context, s storage.GameSnapshot) error {
	rules := p.opts.Rulesets[s.GameID]
	r, _ := ParseRound(s)
	if rules != nil && rules.Accept(r) {
		if err := p.apply(ctx, rules, r); err != nil {
			return err
		}
	} else {
		p.log.Debug("snapshot not counted", "snapshot", s.ID, "gameid", s.GameID)
	}
	return p.deps.Snapshots.SetGameSnapshotProcessed(ctx, s.ID, true)
}

func (p *Processor) apply(ctx context.Context, rules Ruleset, r Round) error {
	added := 0
	seen := map[int64]bool{}
	for _, pl := range r.Players {
		if pl.ProfileID == 0 || seen[pl.ProfileID] {
			continue
		}
		seen[pl.ProfileID] = true
		prof, err := p.deps.Profiles.ProfileByID(ctx, pl.ProfileID)
		if errors.Is(err, storage.ErrNotFound) {
			p.log.Debug("snapshot player has no profile", "snapshot", r.SnapshotID, "profileid", pl.ProfileID)
			continue
		}
		if err != nil {
			return err
		}
		var page json.RawMessage
		err = p.deps.Pages.UpdatePlayerProgress(ctx, r.GameID, pl.ProfileID, rules.PageKey(), func(old json.RawMessage) (json.RawMessage, error) {
			var err error
			page, err = rules.Add(old, r, pl)
			return page, err
		})
		if err != nil {
			return err
		}
		if err := p.writePersist(ctx, rules, r.GameID, pl.ProfileID, page); err != nil {
			return err
		}
		p.log.Debug("player stats added", "snapshot", r.SnapshotID, "profileid", pl.ProfileID, "user", prof.Uniquenick)
		added++
	}
	p.log.Info("game snapshot applied", "snapshot", r.SnapshotID, "gameid", r.GameID, "host_profileid", r.HostProfileID, "players", added)
	return nil
}

// SyncPersist rewrites the persist slots of every page of a game.
func (p *Processor) SyncPersist(ctx context.Context, gameID int) error {
	rules := p.opts.Rulesets[gameID]
	if rules == nil || p.deps.Persist == nil {
		return nil
	}
	pages, err := p.deps.Pages.PlayerProgressPages(ctx, gameID, rules.PageKey())
	if err != nil {
		return err
	}
	for _, pg := range pages {
		if err := p.writePersist(ctx, rules, gameID, pg.ProfileID, pg.Data); err != nil {
			return err
		}
	}
	p.log.Debug("persist slots synced", "gameid", gameID, "profiles", len(pages))
	return nil
}

func (p *Processor) writePersist(ctx context.Context, rules Ruleset, gameID int, profileID int64, page json.RawMessage) error {
	if p.deps.Persist == nil {
		return nil
	}
	slots, err := rules.Persist(page)
	if err != nil {
		return err
	}
	for _, s := range slots {
		k := storage.PersistKey{ProfileID: int(profileID), GameID: gameID, Type: s.Type, Index: s.Index}
		if _, err := p.deps.Persist.SetPersistData(ctx, k, s.Data); err != nil {
			return err
		}
	}
	return nil
}

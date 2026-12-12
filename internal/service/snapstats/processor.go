package snapstats

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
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
	// Refresh brings a stored page up to the current rules (a medal added
	// since), stamped now; nil when nothing changed.
	Refresh(page json.RawMessage, now time.Time) (json.RawMessage, error)
	// Persist lists the server-written persist slots derived from a page;
	// nil when the game reads none.
	Persist(page json.RawMessage) ([]Slot, error)
}

// appliedKey lists, in each page (a JSON object), the last snapshots added
// to it, so a retry after a partial failure never adds a round twice.
const (
	appliedKey  = "snapstats_applied"
	appliedKeep = 32
)

// PlayerLister is an optional Ruleset hook naming the players a round updates,
// for games that name them by other keys than pid_<n> (Mortal Kombat: Armageddon).
type PlayerLister interface {
	Players(r Round) []Player
}

// Verifier is an optional Ruleset hook checking the sender's proof in a round
// before it counts (docs/services/snapstats.md#proofs).
type Verifier interface {
	Verify(ctx context.Context, r Round) (Verdict, error)
}

// Matcher is an optional Ruleset hook telling a played match from other
// snapshots (a profile update), for NAT negotiation's success signal.
type Matcher interface {
	IsMatch(r Round) bool
}

// Verdict is a Verifier's answer.
type Verdict int

const (
	// Unchecked rounds carry nothing to check (older snapshots) and count unverified.
	Unchecked Verdict = iota
	Verified
	// Rejected rounds are marked processed without counting.
	Rejected
)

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
	PlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string) (storage.PlayerProgressPage, error)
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
	queue chan pushed
}

// pushed is a completed snapshot handed over by gstats.
type pushed struct {
	id     int64
	gameID int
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
	return &Processor{log: log.With("component", "snapstats"), deps: deps, opts: opts, queue: make(chan pushed, queueSize)}
}

// Handles reports whether gameID has a ruleset.
func (p *Processor) Handles(gameID int) bool { _, ok := p.opts.Rulesets[gameID]; return ok }

// IsMatch reports whether a completed snapshot is a played match: its
// ruleset's Matcher says so, and any snapshot counts without one.
func (p *Processor) IsMatch(s storage.GameSnapshot) bool {
	m, ok := p.opts.Rulesets[s.GameID].(Matcher)
	if !ok {
		return true
	}
	r, ok := ParseRound(s)
	return ok && m.IsMatch(r)
}

// SnapshotCompleted queues a completed snapshot (gstats.SnapshotProcessor);
// it never blocks the connection that reported it.
func (p *Processor) SnapshotCompleted(_ context.Context, s storage.GameSnapshot) {
	if !p.Handles(s.GameID) {
		return
	}
	select {
	case p.queue <- pushed{s.ID, s.GameID}:
	default:
		p.log.Debug("snapshot queue full; left for the sweep", "snapshot", s.ID)
	}
}

// Run rewrites every page's persist slots (so rule changes apply), then
// processes pushed snapshots and sweeps every PollInterval until ctx ends.
// A game whose rewrite fails is retried at each sweep.
func (p *Processor) Run(ctx context.Context) error {
	unsynced := map[int]bool{}
	for id := range p.opts.Rulesets {
		unsynced[id] = true
	}
	t := time.NewTicker(p.opts.PollInterval)
	defer t.Stop()
	for {
		for id := range unsynced {
			if err := p.SyncPersist(ctx, id); err == nil {
				delete(unsynced, id)
			} else if ctx.Err() == nil {
				p.log.Error("persist sync failed", "game_id", id, "err", err.Error())
			}
		}
		for id := range p.opts.Rulesets {
			p.drain(ctx, id)
		}
	wait:
		select {
		case <-ctx.Done():
			return ctx.Err()
		case s := <-p.queue:
			// Older snapshots of the game (a retry, an overflow) go first, so
			// results apply in play order; while one fails, newer ones wait too.
			if !p.drain(ctx, s.gameID) {
				goto wait
			}
			if err := p.ProcessSnapshot(ctx, s.id); err != nil && ctx.Err() == nil {
				p.log.Error("snapshot processing failed", "snapshot", s.id, "err", err.Error())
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

// drain applies a game's backlog oldest first, batch after batch, until a
// batch makes no more progress (only young unfinished snapshots remain). It
// reports false when a snapshot failed and stays ahead of newer ones.
func (p *Processor) drain(ctx context.Context, gameID int) bool {
	for ctx.Err() == nil {
		_, handled, err := p.pending(ctx, gameID)
		if err != nil {
			if ctx.Err() == nil {
				p.log.Error("snapshot processing failed", "game_id", gameID, "err", err.Error())
			}
			return false
		}
		if handled < p.opts.Batch {
			return true
		}
	}
	return false
}

// ProcessPending handles one batch of a game's unprocessed snapshots and
// returns how many it applied.
func (p *Processor) ProcessPending(ctx context.Context, gameID int) (int, error) {
	n, _, err := p.pending(ctx, gameID)
	return n, err
}

// pending is ProcessPending that also counts the abandoned snapshots it
// marked, so a drain keeps going past them.
func (p *Processor) pending(ctx context.Context, gameID int) (applied, handled int, err error) {
	if !p.Handles(gameID) {
		return 0, 0, nil
	}
	unprocessed := false
	// Pages past young unfinished snapshots, which are skipped, not counted, so
	// a completed one behind a full window of them is still reached in order.
	limit := 4 * p.opts.Batch
	for after := int64(0); ; {
		snaps, err := p.deps.Snapshots.GameSnapshots(ctx, storage.GameSnapshotFilter{GameID: &gameID, Processed: &unprocessed,
			AfterID: after, Limit: limit})
		if err != nil {
			return applied, handled, err
		}
		for _, s := range snaps {
			if applied == p.opts.Batch {
				return applied, handled, nil
			}
			after = s.ID
			if _, ok := ParseRound(s); !ok {
				if p.opts.Now().Sub(s.Created) < p.opts.Abandon {
					continue
				}
				p.log.Debug("unfinished snapshot dropped", "snapshot", s.ID, "game_id", gameID)
				if err := p.deps.Snapshots.SetGameSnapshotProcessed(ctx, s.ID, true); err != nil {
					return applied, handled, err
				}
				handled++
				continue
			}
			if err := p.handle(ctx, s); err != nil {
				return applied, handled, err
			}
			applied++
			handled++
		}
		if len(snaps) < limit {
			return applied, handled, nil
		}
	}
}

// handle applies a completed snapshot, then marks it processed.
func (p *Processor) handle(ctx context.Context, s storage.GameSnapshot) error {
	rules := p.opts.Rulesets[s.GameID]
	r, _ := ParseRound(s)
	accepted := rules != nil && rules.Accept(r)
	if v, ok := rules.(Verifier); ok && accepted {
		verdict, err := v.Verify(ctx, r)
		if err != nil {
			return err
		}
		if verdict == Rejected {
			// A retry after a partial apply passed before (a password may have
			// changed since), so it is finished rather than half counted.
			started, err := p.partlyApplied(ctx, rules, r)
			if err != nil {
				return err
			}
			if !started {
				p.log.Info("snapshot not counted", "snapshot", s.ID, "game_id", s.GameID, "reason", "proof rejected")
				return p.deps.Snapshots.SetGameSnapshotProcessed(ctx, s.ID, true)
			}
			verdict = Verified
		}
		r.Verified = verdict == Verified
	}
	if accepted {
		if err := p.apply(ctx, rules, r); err != nil {
			return err
		}
	} else {
		p.log.Debug("snapshot not counted", "snapshot", s.ID, "game_id", s.GameID)
	}
	return p.deps.Snapshots.SetGameSnapshotProcessed(ctx, s.ID, true)
}

// partlyApplied reports whether any page of the round's players already
// lists the round, which only happens once it passed its checks.
func (p *Processor) partlyApplied(ctx context.Context, rules Ruleset, r Round) (bool, error) {
	players := r.Players
	if l, ok := rules.(PlayerLister); ok {
		players = l.Players(r)
	}
	for _, pl := range players {
		if pl.ProfileID == 0 {
			continue
		}
		pg, err := p.deps.Pages.PlayerProgress(ctx, r.GameID, pl.ProfileID, rules.PageKey())
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		ids, err := applied(pg.Data)
		if err != nil {
			return false, err
		}
		if slices.Contains(ids, r.SnapshotID) {
			return true, nil
		}
	}
	return false, nil
}

func (p *Processor) apply(ctx context.Context, rules Ruleset, r Round) error {
	added := 0
	seen := map[int64]bool{}
	players := r.Players
	if l, ok := rules.(PlayerLister); ok {
		players = l.Players(r)
	}
	for _, pl := range players {
		if pl.ProfileID == 0 || seen[pl.ProfileID] {
			continue
		}
		seen[pl.ProfileID] = true
		prof, err := p.deps.Profiles.ProfileByID(ctx, pl.ProfileID)
		if errors.Is(err, storage.ErrNotFound) {
			p.log.Debug("snapshot player has no profile", "snapshot", r.SnapshotID, "profile_id", pl.ProfileID)
			continue
		}
		if err != nil {
			return err
		}
		var page json.RawMessage
		err = p.deps.Pages.UpdatePlayerProgress(ctx, r.GameID, pl.ProfileID, rules.PageKey(), func(old json.RawMessage) (json.RawMessage, error) {
			ids, err := applied(old)
			if err != nil {
				return nil, err
			}
			if slices.Contains(ids, r.SnapshotID) {
				page = old // added before a later step failed: only the slots are redone
				return nil, nil
			}
			next, err := rules.Add(old, r, pl)
			if err != nil {
				return nil, err
			}
			ids = append(ids, r.SnapshotID)
			page, err = withApplied(next, ids[max(0, len(ids)-appliedKeep):])
			return page, err
		})
		if err != nil {
			return err
		}
		if err := p.writePersist(ctx, rules, r.GameID, pl.ProfileID, page); err != nil {
			return err
		}
		p.log.Debug("player stats added", "snapshot", r.SnapshotID, "profile_id", pl.ProfileID, "user", prof.Uniquenick)
		added++
	}
	p.log.Info("game snapshot applied", "snapshot", r.SnapshotID, "game_id", r.GameID, "host_profile_id", r.HostProfileID, "players", added)
	return nil
}

// SyncPersist saves each page of a game brought up to the current rules
// (Ruleset.Refresh), then rewrites its persist slots.
func (p *Processor) SyncPersist(ctx context.Context, gameID int) error {
	rules := p.opts.Rulesets[gameID]
	if rules == nil {
		return nil
	}
	pages, err := p.deps.Pages.PlayerProgressPages(ctx, gameID, rules.PageKey())
	if err != nil {
		return err
	}
	refreshed := 0
	for _, pg := range pages {
		page := pg.Data
		next, err := rules.Refresh(page, p.opts.Now())
		if err != nil {
			return err
		}
		if next != nil {
			err = p.deps.Pages.UpdatePlayerProgress(ctx, gameID, pg.ProfileID, rules.PageKey(), func(old json.RawMessage) (json.RawMessage, error) {
				page = old
				next, err := rules.Refresh(old, p.opts.Now())
				if next == nil || err != nil {
					return nil, err
				}
				ids, err := applied(old)
				if err != nil {
					return nil, err
				}
				page, err = withApplied(next, ids)
				return page, err
			})
			if err != nil {
				return err
			}
			refreshed++
		}
		if err := p.writePersist(ctx, rules, gameID, pg.ProfileID, page); err != nil {
			return err
		}
	}
	p.log.Debug("persist slots synced", "game_id", gameID, "profiles", len(pages), "refreshed", refreshed)
	return nil
}

// applied reads a page's recently added snapshot IDs.
func applied(page json.RawMessage) ([]int64, error) {
	if page == nil {
		return nil, nil
	}
	var obj struct {
		IDs []int64 `json:"snapstats_applied"`
	}
	err := json.Unmarshal(page, &obj)
	return obj.IDs, err
}

// withApplied sets a page's applied list; the ruleset's own keys are kept.
func withApplied(page json.RawMessage, ids []int64) (json.RawMessage, error) {
	if len(ids) == 0 {
		return page, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(page, &obj); err != nil || obj == nil {
		return nil, errors.Join(errors.New("snapstats: a page must be a JSON object"), err)
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	obj[appliedKey] = raw
	return json.Marshal(obj)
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

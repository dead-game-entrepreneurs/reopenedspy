package snapstats_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

const gameID = 4242

// countRules sums each player's "k" key into {"k": n, "rounds": n} and
// publishes the sum as a public persist slot.
type countRules struct{ accept func(snapstats.Round) bool }

type page struct {
	K      int `json:"k"`
	Rounds int `json:"rounds"`
}

func (countRules) PageKey() string { return "count" }

func (c countRules) Accept(r snapstats.Round) bool { return c.accept == nil || c.accept(r) }

func (countRules) Add(old json.RawMessage, _ snapstats.Round, p snapstats.Player) (json.RawMessage, error) {
	var pg page
	if old != nil {
		if err := json.Unmarshal(old, &pg); err != nil {
			return nil, err
		}
	}
	pg.K += int(snapstats.Number(p.Keys["k"]))
	pg.Rounds++
	return json.Marshal(pg)
}

func (countRules) Refresh(json.RawMessage, time.Time) (json.RawMessage, error) { return nil, nil }

func (countRules) Persist(raw json.RawMessage) ([]snapstats.Slot, error) {
	var pg page
	if err := json.Unmarshal(raw, &pg); err != nil {
		return nil, err
	}
	return []snapstats.Slot{{Type: storage.PersistPublicRO, Index: 3, Data: []byte(`\k\` + strconv.Itoa(pg.K) + "\x00")}}, nil
}

type fixture struct {
	store *storage.Memory
	flaky *flaky
	proc  *snapstats.Processor
	a, b  int64
	now   time.Time
}

// flaky fails the next failPersist slot writes and failPages page listings.
type flaky struct {
	*storage.Memory
	failPersist, failPages atomic.Int32
}

var errFlaky = errors.New("synthetic storage failure")

func (f *flaky) SetPersistData(ctx context.Context, k storage.PersistKey, data []byte) (time.Time, error) {
	if f.failPersist.Add(-1) >= 0 {
		return time.Time{}, errFlaky
	}
	f.failPersist.Store(0)
	return f.Memory.SetPersistData(ctx, k, data)
}

func (f *flaky) PlayerProgressPages(ctx context.Context, gameID int, pageKey string) ([]storage.PlayerProgressPage, error) {
	if f.failPages.Add(-1) >= 0 {
		return nil, errFlaky
	}
	f.failPages.Store(0)
	return f.Memory.PlayerProgressPages(ctx, gameID, pageKey)
}

func setup(t *testing.T, rules snapstats.Ruleset) *fixture {
	ctx := context.Background()
	f := &fixture{store: storage.NewMemory(), now: time.Now()}
	f.flaky = &flaky{Memory: f.store}
	for i, p := range []*int64{&f.a, &f.b} {
		u, err := f.store.CreateUser(ctx, storage.User{Email: "synth-" + strconv.Itoa(i) + "@mail", PasswordMD5: "aa"})
		require.NoError(t, err)
		pr, err := f.store.CreateProfile(ctx, storage.Profile{UserID: u.ID, Nick: "synth" + strconv.Itoa(i), NamespaceID: 1})
		require.NoError(t, err)
		*p = pr.ID
	}
	f.proc = snapstats.New(nil, snapstats.Deps{Snapshots: f.store, Pages: f.flaky, Profiles: f.store, Persist: f.flaky},
		snapstats.Options{Rulesets: map[int]snapstats.Ruleset{gameID: rules}, PollInterval: 10 * time.Millisecond,
			Now: func() time.Time { return f.now }})
	return f
}

func (f *fixture) snapshot(t *testing.T, data map[string]string, done bool) int64 {
	ctx := context.Background()
	id, err := f.store.CreateGameSnapshot(ctx, gameID, int(f.a), "192.0.2.20:6500", "")
	require.NoError(t, err)
	require.NoError(t, f.store.AppendGameSnapshot(ctx, id, storage.GameSnapshotUpdate{GameID: gameID, Data: data, Completed: done}))
	return id
}

func (f *fixture) page(t *testing.T, pid int64) page {
	pg, err := f.store.PlayerProgress(context.Background(), gameID, pid, "count")
	require.NoError(t, err)
	var p page
	require.NoError(t, json.Unmarshal(pg.Data, &p))
	return p
}

func (f *fixture) processed(t *testing.T, id int64) bool {
	s, err := f.store.GameSnapshot(context.Background(), id)
	require.NoError(t, err)
	return s.Processed
}

func TestParseRound(t *testing.T) {
	r, ok := snapstats.ParseRound(storage.GameSnapshot{ID: 9, GameID: gameID, Updates: []storage.GameSnapshotUpdate{
		{Data: map[string]string{"pid_0": "5"}},
		{Data: map[string]string{"mapname": "m", "score_t0": "3", "pid_1": "7", "k_1": "2", "pid_0": "x", "k_0": "1",
			"t_+1": "y", "big_256": "z", "pid_2": "-4"}, Completed: true},
	}})
	require.True(t, ok)
	require.Equal(t, map[string]string{"mapname": "m", "score_t0": "3", "t_+1": "y", "big_256": "z"}, r.Game)
	require.Equal(t, []snapstats.Player{
		{Index: 0, Keys: map[string]string{"pid": "x", "k": "1"}},
		{Index: 1, ProfileID: 7, Keys: map[string]string{"pid": "7", "k": "2"}},
		{Index: 2, Keys: map[string]string{"pid": "-4"}},
	}, r.Players, "players in index order; only positive pids identify a profile")

	_, ok = snapstats.ParseRound(storage.GameSnapshot{Updates: []storage.GameSnapshotUpdate{{Data: map[string]string{"pid_0": "5"}}}})
	require.False(t, ok, "an unfinished snapshot is no round")
	require.Zero(t, snapstats.Number("-3"))
	require.Zero(t, snapstats.Number("NaN"))
	require.Equal(t, 2.5, snapstats.Number(" 2.5 "))
}

func TestProcessPending(t *testing.T) {
	ctx := context.Background()
	f := setup(t, countRules{})
	a, b := strconv.FormatInt(f.a, 10), strconv.FormatInt(f.b, 10)
	done := f.snapshot(t, map[string]string{"pid_0": a, "k_0": "3", "pid_1": b, "k_1": "1", "pid_2": a, "k_2": "9", "pid_3": "999999"}, true)
	open := f.snapshot(t, map[string]string{"pid_0": a, "k_0": "50"}, false)

	n, err := f.proc.ProcessPending(ctx, gameID)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, page{K: 3, Rounds: 1}, f.page(t, f.a), "a profile listed twice in one round counts once")
	require.Equal(t, page{K: 1, Rounds: 1}, f.page(t, f.b))
	require.True(t, f.processed(t, done))
	require.False(t, f.processed(t, open), "young unfinished snapshots wait")

	d, err := f.store.PersistData(ctx, storage.PersistKey{ProfileID: int(f.a), GameID: gameID, Type: storage.PersistPublicRO, Index: 3}, time.Time{})
	require.NoError(t, err)
	require.Equal(t, "\\k\\3\x00", string(d.Data))

	f.now = f.now.Add(7 * time.Hour)
	n, err = f.proc.ProcessPending(ctx, gameID)
	require.NoError(t, err)
	require.Zero(t, n)
	require.True(t, f.processed(t, open), "unfinished snapshots are dropped after Abandon")
	require.Equal(t, page{K: 3, Rounds: 1}, f.page(t, f.a))

	n, err = f.proc.ProcessPending(ctx, 1)
	require.NoError(t, err)
	require.Zero(t, n, "games without a ruleset are left alone")
}

func TestRejectedRoundsAreMarked(t *testing.T) {
	ctx := context.Background()
	f := setup(t, countRules{accept: func(r snapstats.Round) bool { return r.Game["ranked"] == "1" }})
	id := f.snapshot(t, map[string]string{"pid_0": strconv.FormatInt(f.a, 10), "k_0": "3"}, true)
	require.NoError(t, f.proc.ProcessSnapshot(ctx, id))
	require.True(t, f.processed(t, id))
	_, err := f.store.PlayerProgress(ctx, gameID, f.a, "count")
	require.ErrorIs(t, err, storage.ErrNotFound)
}

func TestRetryAfterSlotWriteFails(t *testing.T) {
	ctx := context.Background()
	f := setup(t, countRules{})
	id := f.snapshot(t, map[string]string{"pid_0": strconv.FormatInt(f.a, 10), "k_0": "5"}, true)
	f.flaky.failPersist.Store(1)
	require.ErrorIs(t, f.proc.ProcessSnapshot(ctx, id), errFlaky)
	require.False(t, f.processed(t, id))
	require.Equal(t, page{K: 5, Rounds: 1}, f.page(t, f.a), "the page committed before the slot write")

	require.NoError(t, f.proc.ProcessSnapshot(ctx, id))
	require.True(t, f.processed(t, id))
	require.Equal(t, page{K: 5, Rounds: 1}, f.page(t, f.a), "the retry does not add the round again")
	d, err := f.store.PersistData(ctx, storage.PersistKey{ProfileID: int(f.a), GameID: gameID, Type: storage.PersistPublicRO, Index: 3}, time.Time{})
	require.NoError(t, err)
	require.Equal(t, "\\k\\5\x00", string(d.Data), "but repairs the slot")
}

func TestRunAppliesPushedSnapshots(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f := setup(t, countRules{})
	f.flaky.failPages.Store(1) // the startup rewrite is retried at the next sweep
	// A page from before the processor ran gets its persist slot on start.
	require.NoError(t, f.store.UpdatePlayerProgress(ctx, gameID, f.b, "count", func(json.RawMessage) (json.RawMessage, error) {
		return json.Marshal(page{K: 8, Rounds: 2})
	}))
	errc := make(chan error, 1)
	go func() { errc <- f.proc.Run(ctx) }()
	id := f.snapshot(t, map[string]string{"pid_0": strconv.FormatInt(f.a, 10), "k_0": "4"}, true)
	s, err := f.store.GameSnapshot(ctx, id)
	require.NoError(t, err)
	f.proc.SnapshotCompleted(ctx, s)
	require.Eventually(t, func() bool {
		s, err := f.store.GameSnapshot(ctx, id)
		return err == nil && s.Processed
	}, 5*time.Second, 5*time.Millisecond)
	var slot []byte
	require.Eventually(t, func() bool {
		d, err := f.store.PersistData(ctx, storage.PersistKey{ProfileID: int(f.b), GameID: gameID, Type: storage.PersistPublicRO, Index: 3}, time.Time{})
		slot = d.Data
		return err == nil
	}, 5*time.Second, 5*time.Millisecond, "the failed startup rewrite is retried")
	require.Equal(t, "\\k\\8\x00", string(slot))
	cancel()
	require.ErrorIs(t, <-errc, context.Canceled)
	require.Equal(t, page{K: 4, Rounds: 1}, f.page(t, f.a), "applied once, whether pushed or swept")
}

// orderRules records the order snapshots reach a page.
type orderRules struct{ countRules }

func (orderRules) PageKey() string { return "order" }

func (orderRules) Add(old json.RawMessage, r snapstats.Round, _ snapstats.Player) (json.RawMessage, error) {
	var pg struct {
		IDs []int64 `json:"ids"`
	}
	if old != nil {
		if err := json.Unmarshal(old, &pg); err != nil {
			return nil, err
		}
	}
	pg.IDs = append(pg.IDs, r.SnapshotID)
	return json.Marshal(pg)
}

func (orderRules) Persist(json.RawMessage) ([]snapstats.Slot, error) { return nil, nil }

func TestBacklogBeforePushed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f := setup(t, orderRules{})
	f.proc = snapstats.New(nil, snapstats.Deps{Snapshots: f.store, Pages: f.store, Profiles: f.store},
		snapstats.Options{Rulesets: map[int]snapstats.Ruleset{gameID: orderRules{}}, Batch: 2, PollInterval: time.Hour})
	var want []int64
	for range 5 {
		want = append(want, f.snapshot(t, map[string]string{"pid_0": strconv.FormatInt(f.a, 10)}, true))
	}
	// A newer completion is pushed before the processor starts on the backlog.
	live := f.snapshot(t, map[string]string{"pid_0": strconv.FormatInt(f.a, 10)}, true)
	s, err := f.store.GameSnapshot(ctx, live)
	require.NoError(t, err)
	f.proc.SnapshotCompleted(ctx, s)
	want = append(want, live)
	errc := make(chan error, 1)
	go func() { errc <- f.proc.Run(ctx) }()
	require.Eventually(t, func() bool { return f.processed(t, live) }, 5*time.Second, 5*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-errc, context.Canceled)
	pg, err := f.store.PlayerProgress(context.Background(), gameID, f.a, "order")
	require.NoError(t, err)
	var got struct {
		IDs []int64 `json:"ids"`
	}
	require.NoError(t, json.Unmarshal(pg.Data, &got))
	require.Equal(t, want, got.IDs, "oldest first, the pushed one last")
}

// verifyRules answers Verify with whatever *verdict holds.
type verifyRules struct {
	countRules
	verdict *snapstats.Verdict
}

func (v verifyRules) Verify(context.Context, snapstats.Round) (snapstats.Verdict, error) {
	return *v.verdict, nil
}

func TestRetryKeepsAnEarlierVerdict(t *testing.T) {
	ctx := context.Background()
	verdict := snapstats.Verified
	f := setup(t, verifyRules{verdict: &verdict})
	id := f.snapshot(t, map[string]string{"pid_0": strconv.FormatInt(f.a, 10), "k_0": "2",
		"pid_1": strconv.FormatInt(f.b, 10), "k_1": "1"}, true)
	f.flaky.failPersist.Store(1) // a's page is written, then its slot write fails
	require.ErrorIs(t, f.proc.ProcessSnapshot(ctx, id), errFlaky)
	require.False(t, f.processed(t, id))

	verdict = snapstats.Rejected // say a's password changed before the retry
	require.NoError(t, f.proc.ProcessSnapshot(ctx, id))
	require.True(t, f.processed(t, id))
	require.Equal(t, page{K: 2, Rounds: 1}, f.page(t, f.a))
	require.Equal(t, page{K: 1, Rounds: 1}, f.page(t, f.b), "the retry finishes b instead of dropping it")

	other := f.snapshot(t, map[string]string{"pid_0": strconv.FormatInt(f.a, 10), "k_0": "5"}, true)
	require.NoError(t, f.proc.ProcessSnapshot(ctx, other))
	require.True(t, f.processed(t, other))
	require.Equal(t, page{K: 2, Rounds: 1}, f.page(t, f.a), "a fresh rejected round still does not count")
}

func TestDrainPastAbandoned(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f := setup(t, orderRules{})
	for range 8 {
		f.snapshot(t, map[string]string{"pid_0": strconv.FormatInt(f.a, 10)}, false) // never finished
	}
	older := f.snapshot(t, map[string]string{"pid_0": strconv.FormatInt(f.a, 10)}, true)
	live := f.snapshot(t, map[string]string{"pid_0": strconv.FormatInt(f.a, 10)}, true)
	later := time.Now().Add(7 * time.Hour) // every unfinished snapshot is past Abandon
	f.proc = snapstats.New(nil, snapstats.Deps{Snapshots: f.store, Pages: f.store, Profiles: f.store},
		snapstats.Options{Rulesets: map[int]snapstats.Ruleset{gameID: orderRules{}}, Batch: 2, PollInterval: time.Hour,
			Now: func() time.Time { return later }})
	s, err := f.store.GameSnapshot(ctx, live)
	require.NoError(t, err)
	f.proc.SnapshotCompleted(ctx, s)
	errc := make(chan error, 1)
	go func() { errc <- f.proc.Run(ctx) }()
	require.Eventually(t, func() bool { return f.processed(t, live) }, 5*time.Second, 5*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-errc, context.Canceled)
	pg, err := f.store.PlayerProgress(context.Background(), gameID, f.a, "order")
	require.NoError(t, err)
	var got struct {
		IDs []int64 `json:"ids"`
	}
	require.NoError(t, json.Unmarshal(pg.Data, &got))
	require.Equal(t, []int64{older, live}, got.IDs, "the drain gets past a window of abandoned snapshots")
}

// slotRules records order like orderRules and writes a persist slot, so a
// failing slot write fails the round.
type slotRules struct{ orderRules }

func (slotRules) Persist(json.RawMessage) ([]snapstats.Slot, error) {
	return []snapstats.Slot{{Type: storage.PersistPublicRO, Index: 3, Data: []byte("x\x00")}}, nil
}

func TestPushedWaitsForAFailingOlder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f := setup(t, slotRules{})
	pid := strconv.FormatInt(f.a, 10)
	older := f.snapshot(t, map[string]string{"pid_0": pid}, true)
	f.flaky.failPersist.Store(1 << 20) // older keeps failing
	f.proc = snapstats.New(nil, snapstats.Deps{Snapshots: f.store, Pages: f.store, Profiles: f.store, Persist: f.flaky},
		snapstats.Options{Rulesets: map[int]snapstats.Ruleset{gameID: slotRules{}}, Batch: 2, PollInterval: time.Hour})
	errc := make(chan error, 1)
	go func() { errc <- f.proc.Run(ctx) }()
	push := func(data map[string]string) int64 {
		id := f.snapshot(t, data, true)
		s, err := f.store.GameSnapshot(ctx, id)
		require.NoError(t, err)
		f.proc.SnapshotCompleted(ctx, s)
		return id
	}
	live := push(map[string]string{"pid_0": pid})
	require.Never(t, func() bool { return f.processed(t, live) }, 300*time.Millisecond, 20*time.Millisecond,
		"a newer snapshot does not pass an older one that keeps failing")

	f.flaky.failPersist.Store(0)
	next := push(map[string]string{"pid_0": pid})
	require.Eventually(t, func() bool { return f.processed(t, next) }, 5*time.Second, 5*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-errc, context.Canceled)
	pg, err := f.store.PlayerProgress(context.Background(), gameID, f.a, "order")
	require.NoError(t, err)
	var got struct {
		IDs []int64 `json:"ids"`
	}
	require.NoError(t, json.Unmarshal(pg.Data, &got))
	require.Equal(t, []int64{older, live, next}, got.IDs, "once the older one succeeds, all apply in order")
}

func TestFailingOlderBehindUnfinishedWindow(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f := setup(t, slotRules{})
	pid := strconv.FormatInt(f.a, 10)
	for range 8 { // Batch 2 reads 8 at a time: a full window of young unfinished rounds
		f.snapshot(t, map[string]string{"pid_0": pid}, false)
	}
	older := f.snapshot(t, map[string]string{"pid_0": pid}, true)
	f.flaky.failPersist.Store(1 << 20)
	f.proc = snapstats.New(nil, snapstats.Deps{Snapshots: f.store, Pages: f.store, Profiles: f.store, Persist: f.flaky},
		snapstats.Options{Rulesets: map[int]snapstats.Ruleset{gameID: slotRules{}}, Batch: 2, PollInterval: time.Hour})
	errc := make(chan error, 1)
	go func() { errc <- f.proc.Run(ctx) }()
	push := func() int64 {
		id := f.snapshot(t, map[string]string{"pid_0": pid}, true)
		s, err := f.store.GameSnapshot(ctx, id)
		require.NoError(t, err)
		f.proc.SnapshotCompleted(ctx, s)
		return id
	}
	live := push()
	require.Never(t, func() bool { return f.processed(t, live) }, 300*time.Millisecond, 20*time.Millisecond,
		"the failing snapshot behind the unfinished window still holds newer ones back")
	f.flaky.failPersist.Store(0)
	next := push()
	require.Eventually(t, func() bool { return f.processed(t, next) }, 5*time.Second, 5*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-errc, context.Canceled)
	pg, err := f.store.PlayerProgress(context.Background(), gameID, f.a, "order")
	require.NoError(t, err)
	var got struct {
		IDs []int64 `json:"ids"`
	}
	require.NoError(t, json.Unmarshal(pg.Data, &got))
	require.Equal(t, []int64{older, live, next}, got.IDs)
}

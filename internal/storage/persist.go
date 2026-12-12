package storage

import (
	"context"
	"time"
)

// Persist is gstats persistent data and game snapshots (docs/services/gstats.md).
// Its tables are created by migrations/0002_persist.sql.
type Persist interface {
	// PersistData returns a slot's blob modified at or after since (zero:
	// any time), or ErrNotFound.
	PersistData(ctx context.Context, k PersistKey, since time.Time) (PersistData, error)
	// SetPersistData stores a slot's blob; empty data deletes it. It returns
	// the modification time.
	SetPersistData(ctx context.Context, k PersistKey, data []byte) (time.Time, error)
	// PersistValues returns a slot's keyed values modified at or after since,
	// limited to keys when given, in key order.
	PersistValues(ctx context.Context, k PersistKey, keys []string, since time.Time) ([]PersistValue, error)
	// SetPersistValues creates or replaces each value (Modified is ignored)
	// and returns their modification time; ErrInvalid when values is empty.
	SetPersistValues(ctx context.Context, k PersistKey, values []PersistValue) (time.Time, error)
	// ImportPersistData stores a blob with its modification time unless the
	// slot has one, reporting whether it did; empty data is ErrInvalid.
	ImportPersistData(ctx context.Context, k PersistKey, d PersistData) (bool, error)
	// ImportPersistValue stores one keyed value with its modification time
	// unless the slot has that key; it reports whether it stored v.
	ImportPersistValue(ctx context.Context, k PersistKey, v PersistValue) (bool, error)

	// CreateGameSnapshot starts a snapshot and returns its ID.
	CreateGameSnapshot(ctx context.Context, gameID, profileID int, ip, challenge string) (int64, error)
	// AppendGameSnapshot adds an update (Created is set here), or ErrNotFound.
	AppendGameSnapshot(ctx context.Context, id int64, u GameSnapshotUpdate) error
	// GameSnapshot returns one snapshot with its updates, or ErrNotFound.
	GameSnapshot(ctx context.Context, id int64) (GameSnapshot, error)
	// GameSnapshots lists snapshots matching f, oldest first.
	GameSnapshots(ctx context.Context, f GameSnapshotFilter) ([]GameSnapshot, error)
	// SetGameSnapshotProcessed marks a snapshot handled by a stats processor.
	SetGameSnapshotProcessed(ctx context.Context, id int64, processed bool) error
}

// Persist types (gstats persisttype_t). The service enforces who may read and
// write each; storage keeps any type.
const (
	PersistPrivateRO = 0
	PersistPrivateRW = 1
	PersistPublicRO  = 2
	PersistPublicRW  = 3
)

// PersistKey identifies one storage slot.
type PersistKey struct {
	ProfileID, GameID, Type, Index int
}

// PersistData is a slot's binary blob.
type PersistData struct {
	Data     []byte
	Modified time.Time
}

// PersistValue is one keyed value of a slot.
type PersistValue struct {
	Key      string
	Value    []byte
	Modified time.Time
}

// GameSnapshot is a game's reported results: the game, the reporting profile
// and address, and every update in order.
type GameSnapshot struct {
	ID        int64
	GameID    int
	ProfileID int
	IP        string
	// Challenge is the gstats session challenge the snapshot was sent under
	// (players' proofs are made with it); empty for older snapshots.
	Challenge string
	Created   time.Time
	Processed bool
	Updates   []GameSnapshotUpdate
}

// GameSnapshotUpdate is one \updgame\ report.
type GameSnapshotUpdate struct {
	Created   time.Time         `json:"created"`
	ProfileID int               `json:"profileid"`
	GameID    int               `json:"gameid"`
	Data      map[string]string `json:"data"`
	Completed bool              `json:"completed"`
}

// GameSnapshotFilter selects snapshots; nil fields match any value.
type GameSnapshotFilter struct {
	GameID    *int
	Processed *bool
	// AfterID keeps snapshots with a greater ID, for paging (0: all).
	AfterID int64
	// Limit bounds the result (0: no limit).
	Limit int
}

// persistNow is the modification time stores record: UTC, whole seconds,
// as the wire carries Unix seconds.
func persistNow() time.Time { return time.Now().UTC().Truncate(time.Second) }

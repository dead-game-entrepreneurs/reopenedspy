package storage

import (
	"context"
	"time"
)

// FESL is EA FESL entitlements granted per account beyond a title's built-in
// ones (game features, object inventory); tables in migrations/0005_fesl.sql.
type FESL interface {
	// FESLGameFeatures lists a user's features for a game, by feature ID.
	FESLGameFeatures(ctx context.Context, userID int64, gameID int) ([]FESLGameFeature, error)
	// SetFESLGameFeature creates or replaces one feature.
	SetFESLGameFeature(ctx context.Context, f FESLGameFeature) error
	// DeleteFESLGameFeature removes one feature; ErrNotFound when absent.
	DeleteFESLGameFeature(ctx context.Context, userID int64, gameID, featureID int) error
	// FESLInventory lists a user's items matching the query, by date entitled
	// then entitle ID.
	FESLInventory(ctx context.Context, q FESLInventoryQuery) ([]FESLInventoryItem, error)
	// AddFESLInventoryItem stores an item; ErrConflict when its entitle ID is
	// already used for that user and game, ErrInvalid without an object ID.
	AddFESLInventoryItem(ctx context.Context, item FESLInventoryItem) error
	// DeleteFESLInventoryItem removes one item; ErrNotFound when absent.
	DeleteFESLInventoryItem(ctx context.Context, userID int64, gameID int, entitleID int64) error
}

// FESLGameFeature is an entitled game feature (upstream EntitledGameFeature).
type FESLGameFeature struct {
	UserID    int64
	GameID    int
	FeatureID int
	Status    int
	// ExpiresAt is the expiration date, nil for none.
	ExpiresAt *time.Time
	// ExpirationDays is nil for upstream's -1 (none).
	ExpirationDays *int
	Message        string
}

// FESLInventoryItem is one object inventory entitlement (upstream
// ObjectInventoryItem), scoped to a domain, subdomain and partition.
type FESLInventoryItem struct {
	UserID       int64
	GameID       int
	EntitleID    int64
	Domain       string
	Subdomain    string
	Partition    string
	ObjectID     string
	EditionNo    int
	DateEntitled time.Time
	UseCount     int
}

// FESLInventoryQuery selects a user's items in one partition with one of
// ObjectIDs (none matches nothing).
type FESLInventoryQuery struct {
	UserID    int64
	GameID    int
	Domain    string
	Subdomain string
	Partition string
	ObjectIDs []string
}

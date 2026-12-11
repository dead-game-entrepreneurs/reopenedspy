package storage

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"
)

type feslFeatureKey struct {
	user          int64
	game, feature int
}

type feslItemKey struct {
	user   int64
	game   int
	entitl int64
}

// memFESL is Memory's fesl domain.
type memFESL struct {
	mu       sync.Mutex
	features map[feslFeatureKey]FESLGameFeature
	items    map[feslItemKey]FESLInventoryItem
}

func newMemFESL() *memFESL {
	return &memFESL{features: map[feslFeatureKey]FESLGameFeature{}, items: map[feslItemKey]FESLInventoryItem{}}
}

func (m *memFESL) FESLGameFeatures(_ context.Context, userID int64, gameID int) ([]FESLGameFeature, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []FESLGameFeature
	for k, f := range m.features {
		if k.user == userID && k.game == gameID {
			out = append(out, cloneFeature(f))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FeatureID < out[j].FeatureID })
	return out, nil
}

func (m *memFESL) SetFESLGameFeature(_ context.Context, f FESLGameFeature) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.features[feslFeatureKey{f.UserID, f.GameID, f.FeatureID}] = cloneFeature(f)
	return nil
}

func (m *memFESL) DeleteFESLGameFeature(_ context.Context, userID int64, gameID, featureID int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := feslFeatureKey{userID, gameID, featureID}
	if _, ok := m.features[k]; !ok {
		return ErrNotFound
	}
	delete(m.features, k)
	return nil
}

func (m *memFESL) FESLInventory(_ context.Context, q FESLInventoryQuery) ([]FESLInventoryItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []FESLInventoryItem
	for _, it := range m.items {
		if it.UserID == q.UserID && it.GameID == q.GameID && it.Domain == q.Domain && it.Subdomain == q.Subdomain &&
			it.Partition == q.Partition && slices.Contains(q.ObjectIDs, it.ObjectID) {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].DateEntitled.Equal(out[j].DateEntitled) {
			return out[i].DateEntitled.Before(out[j].DateEntitled)
		}
		return out[i].EntitleID < out[j].EntitleID
	})
	return out, nil
}

func (m *memFESL) AddFESLInventoryItem(_ context.Context, it FESLInventoryItem) error {
	if it.ObjectID == "" {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	k := feslItemKey{it.UserID, it.GameID, it.EntitleID}
	if _, ok := m.items[k]; ok {
		return ErrConflict
	}
	if it.DateEntitled.IsZero() {
		it.DateEntitled = time.Now()
	}
	it.DateEntitled = it.DateEntitled.UTC().Truncate(time.Microsecond)
	m.items[k] = it
	return nil
}

func (m *memFESL) DeleteFESLInventoryItem(_ context.Context, userID int64, gameID int, entitleID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := feslItemKey{userID, gameID, entitleID}
	if _, ok := m.items[k]; !ok {
		return ErrNotFound
	}
	delete(m.items, k)
	return nil
}

func cloneFeature(f FESLGameFeature) FESLGameFeature {
	if f.ExpiresAt != nil {
		t := f.ExpiresAt.UTC().Truncate(time.Microsecond)
		f.ExpiresAt = &t
	}
	if f.ExpirationDays != nil {
		d := *f.ExpirationDays
		f.ExpirationDays = &d
	}
	return f
}

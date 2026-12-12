package storage

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"
)

// memPersist is Memory's persist domain.
type memPersist struct {
	mu        sync.Mutex
	data      map[PersistKey]PersistData
	values    map[PersistKey]map[string]PersistValue
	snapshots []*GameSnapshot
}

func newMemPersist() *memPersist {
	return &memPersist{data: map[PersistKey]PersistData{}, values: map[PersistKey]map[string]PersistValue{}}
}

func (m *memPersist) PersistData(_ context.Context, k PersistKey, since time.Time) (PersistData, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.data[k]
	if !ok || d.Modified.Before(since) {
		return PersistData{}, ErrNotFound
	}
	return PersistData{Data: slices.Clone(d.Data), Modified: d.Modified}, nil
}

func (m *memPersist) SetPersistData(_ context.Context, k PersistKey, data []byte) (time.Time, error) {
	now := persistNow()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(data) == 0 {
		delete(m.data, k)
	} else {
		m.data[k] = PersistData{Data: slices.Clone(data), Modified: now}
	}
	return now, nil
}

func (m *memPersist) PersistValues(_ context.Context, k PersistKey, keys []string, since time.Time) ([]PersistValue, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []PersistValue
	for _, name := range slices.Sorted(maps.Keys(m.values[k])) {
		v := m.values[k][name]
		if (len(keys) > 0 && !slices.Contains(keys, name)) || v.Modified.Before(since) {
			continue
		}
		out = append(out, PersistValue{Key: v.Key, Value: slices.Clone(v.Value), Modified: v.Modified})
	}
	return out, nil
}

func (m *memPersist) SetPersistValues(_ context.Context, k PersistKey, values []PersistValue) (time.Time, error) {
	if len(values) == 0 {
		return time.Time{}, ErrInvalid
	}
	now := persistNow()
	m.mu.Lock()
	defer m.mu.Unlock()
	slot := m.values[k]
	if slot == nil {
		slot = map[string]PersistValue{}
		m.values[k] = slot
	}
	for _, v := range values {
		slot[v.Key] = PersistValue{Key: v.Key, Value: slices.Clone(v.Value), Modified: now}
	}
	return now, nil
}

func (m *memPersist) ImportPersistData(_ context.Context, k PersistKey, d PersistData) (bool, error) {
	if len(d.Data) == 0 {
		return false, ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.data[k]; ok {
		return false, nil
	}
	m.data[k] = PersistData{Data: slices.Clone(d.Data), Modified: d.Modified.UTC()}
	return true, nil
}

func (m *memPersist) ImportPersistValue(_ context.Context, k PersistKey, v PersistValue) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	slot := m.values[k]
	if slot == nil {
		slot = map[string]PersistValue{}
		m.values[k] = slot
	}
	if _, ok := slot[v.Key]; ok {
		return false, nil
	}
	value := slices.Clone(v.Value)
	if value == nil {
		value = []byte{}
	}
	slot[v.Key] = PersistValue{Key: v.Key, Value: value, Modified: v.Modified.UTC()}
	return true, nil
}

func (m *memPersist) CreateGameSnapshot(_ context.Context, gameID, profileID int, ip, challenge string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := &GameSnapshot{ID: int64(len(m.snapshots) + 1), GameID: gameID, ProfileID: profileID, IP: ip,
		Challenge: challenge, Created: persistNow()}
	m.snapshots = append(m.snapshots, s)
	return s.ID, nil
}

func (m *memPersist) snapshot(id int64) *GameSnapshot {
	if id < 1 || id > int64(len(m.snapshots)) {
		return nil
	}
	return m.snapshots[id-1]
}

func (m *memPersist) AppendGameSnapshot(_ context.Context, id int64, u GameSnapshotUpdate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.snapshot(id)
	if s == nil {
		return ErrNotFound
	}
	u.Created = persistNow()
	u.Data = maps.Clone(u.Data)
	if u.Data == nil {
		u.Data = map[string]string{}
	}
	s.Updates = append(s.Updates, u)
	return nil
}

func memSnapshotCopy(s *GameSnapshot) GameSnapshot {
	c := *s
	c.Updates = make([]GameSnapshotUpdate, len(s.Updates))
	for i, u := range s.Updates {
		u.Data = maps.Clone(u.Data)
		c.Updates[i] = u
	}
	return c
}

func (m *memPersist) GameSnapshot(_ context.Context, id int64) (GameSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.snapshot(id)
	if s == nil {
		return GameSnapshot{}, ErrNotFound
	}
	return memSnapshotCopy(s), nil
}

func (m *memPersist) GameSnapshots(_ context.Context, f GameSnapshotFilter) ([]GameSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []GameSnapshot
	for _, s := range m.snapshots {
		if (f.GameID != nil && s.GameID != *f.GameID) || (f.Processed != nil && s.Processed != *f.Processed) || s.ID <= f.AfterID {
			continue
		}
		if f.Limit > 0 && len(out) == f.Limit {
			break
		}
		out = append(out, memSnapshotCopy(s))
	}
	return out, nil
}

func (m *memPersist) SetGameSnapshotProcessed(_ context.Context, id int64, processed bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.snapshot(id)
	if s == nil {
		return ErrNotFound
	}
	s.Processed = processed
	return nil
}

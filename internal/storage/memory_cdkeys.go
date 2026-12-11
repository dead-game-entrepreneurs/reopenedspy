package storage

import (
	"context"
	"errors"
	"sync"
)

// memCDKeys is Memory's cdkeys domain.
type memCDKeys struct {
	mu     sync.Mutex
	keys   []CDKey
	links  []memCDKeyLink
	rules  map[int]bool
	nextID int64
}

type memCDKeyLink struct {
	cdkeyID   int64
	profileID int
}

func newMemCDKeys() *memCDKeys { return &memCDKeys{rules: map[int]bool{}} }

func (m *memCDKeys) find(match func(CDKey) bool) (CDKey, error) {
	for _, k := range m.keys {
		if match(k) {
			return k, nil
		}
	}
	return CDKey{}, ErrNotFound
}

func (m *memCDKeys) create(gameID int, key string, byUser bool) (CDKey, error) {
	if err := cdkeyValidate(gameID, key); err != nil {
		return CDKey{}, err
	}
	hash := CDKeyHash(key)
	if _, err := m.find(func(k CDKey) bool { return k.GameID == gameID && k.Hash == hash }); err == nil {
		return CDKey{}, ErrConflict
	}
	m.nextID++
	k := CDKey{ID: m.nextID, GameID: gameID, Key: key, Hash: hash, InsertedByUser: byUser}
	m.keys = append(m.keys, k)
	return k, nil
}

func (m *memCDKeys) CreateCDKey(_ context.Context, gameID int, key string, insertedByUser bool) (CDKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.create(gameID, key, insertedByUser)
}

func (m *memCDKeys) findKey(gameID int, keyOrHash string) (CDKey, error) {
	hash := cdkeyNormalHash(keyOrHash)
	return m.find(func(k CDKey) bool { return k.GameID == gameID && (k.Key == keyOrHash || k.Hash == hash) })
}

func (m *memCDKeys) FindCDKey(_ context.Context, gameID int, keyOrHash string) (CDKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.findKey(gameID, keyOrHash)
}

func (m *memCDKeys) CDKeyByHash(_ context.Context, gameID int, hash string) (CDKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	hash = cdkeyNormalHash(hash)
	return m.find(func(k CDKey) bool { return k.GameID == gameID && k.Hash == hash })
}

func (m *memCDKeys) DeleteCDKey(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, k := range m.keys {
		if k.ID == id {
			m.keys = append(m.keys[:i], m.keys[i+1:]...)
			links := m.links[:0]
			for _, l := range m.links {
				if l.cdkeyID != id {
					links = append(links, l)
				}
			}
			m.links = links
			return nil
		}
	}
	return ErrNotFound
}

func (m *memCDKeys) CDKeyProfiles(_ context.Context, cdkeyID int64) ([]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []int
	for _, l := range m.links {
		if l.cdkeyID == cdkeyID {
			out = append(out, l.profileID)
		}
	}
	return out, nil
}

func (m *memCDKeys) profileKey(gameID, profileID int) (CDKey, error) {
	for _, l := range m.links {
		if l.profileID != profileID {
			continue
		}
		if k, err := m.find(func(k CDKey) bool { return k.ID == l.cdkeyID }); err == nil && k.GameID == gameID {
			return k, nil
		}
	}
	return CDKey{}, ErrNotFound
}

func (m *memCDKeys) ProfileCDKey(_ context.Context, gameID, profileID int) (CDKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.profileKey(gameID, profileID)
}

func (m *memCDKeys) AssociateCDKey(_ context.Context, gameID int, key string, profileID int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := cdkeyValidate(gameID, key); err != nil {
		return err
	}
	if _, err := m.profileKey(gameID, profileID); err == nil {
		return ErrCDKeyAlreadySet
	}
	k, err := m.findKey(gameID, key)
	if errors.Is(err, ErrNotFound) {
		if m.rules[gameID] {
			return ErrBadCDKey
		}
		k, err = m.create(gameID, key, true)
	}
	if err != nil {
		return err
	}
	m.links = append(m.links, memCDKeyLink{cdkeyID: k.ID, profileID: profileID})
	return nil
}

func (m *memCDKeys) CDKeyRule(_ context.Context, gameID int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rules[gameID], nil
}

func (m *memCDKeys) SetCDKeyRule(_ context.Context, gameID int, failIfNotFound bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rules[gameID] = failIfNotFound
	return nil
}

func (m *memCDKeys) CDKeyValid(_ context.Context, gameID int, keyOrHash string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.rules[gameID] {
		return true, nil
	}
	_, err := m.findKey(gameID, keyOrHash)
	return err == nil, nil
}

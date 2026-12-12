package storage

import (
	"context"
	"slices"
	"sync"
	"time"
)

// memNews is Memory's news domain.
type memNews struct {
	mu     sync.Mutex
	msgs   []NewsMessage
	nextID int64
}

func newMemNews() *memNews { return &memNews{} }

// NewsMessages lists a game's messages, newest first.
func (m *memNews) NewsMessages(_ context.Context, gameID int) ([]NewsMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []NewsMessage
	for _, n := range m.msgs {
		if n.GameID == gameID {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b NewsMessage) int {
		if c := b.Published.Compare(a.Published); c != 0 {
			return c
		}
		return int(b.ID - a.ID)
	})
	return out, nil
}

// NewsMessage returns one of a game's messages.
func (m *memNews) NewsMessage(_ context.Context, gameID int, id int64) (NewsMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.msgs {
		if n.GameID == gameID && n.ID == id {
			return n, nil
		}
	}
	return NewsMessage{}, ErrNotFound
}

// AddNews stores a message.
func (m *memNews) AddNews(_ context.Context, n NewsMessage) (NewsMessage, error) {
	n, err := newsValidate(n)
	if err != nil {
		return NewsMessage{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	n.ID, n.Created = m.nextID, time.Now().UTC()
	m.msgs = append(m.msgs, n)
	return n, nil
}

// DeleteNews removes one of a game's messages.
func (m *memNews) DeleteNews(_ context.Context, gameID int, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, n := range m.msgs {
		if n.GameID == gameID && n.ID == id {
			m.msgs = slices.Delete(m.msgs, i, i+1)
			return nil
		}
	}
	return ErrNotFound
}

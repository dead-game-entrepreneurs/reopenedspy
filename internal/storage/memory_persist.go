package storage

import "sync"

// memPersist is Memory's persist domain.
type memPersist struct {
	mu sync.Mutex
}

func newMemPersist() *memPersist { return &memPersist{} }

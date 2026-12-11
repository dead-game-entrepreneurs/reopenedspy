package storage

import "sync"

// memCDKeys is Memory's cdkeys domain.
type memCDKeys struct {
	mu sync.Mutex
}

func newMemCDKeys() *memCDKeys { return &memCDKeys{} }

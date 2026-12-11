package storage

import "sync"

// memFESL is Memory's fesl domain.
type memFESL struct {
	mu sync.Mutex
}

func newMemFESL() *memFESL { return &memFESL{} }

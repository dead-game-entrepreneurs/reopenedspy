package storage

import "sync"

// memAccounts is Memory's accounts domain.
type memAccounts struct {
	mu sync.Mutex
}

func newMemAccounts() *memAccounts { return &memAccounts{} }

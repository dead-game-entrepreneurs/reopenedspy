package storage

import "sync"

// memPeerchat is Memory's peerchat domain.
type memPeerchat struct {
	mu sync.Mutex
}

func newMemPeerchat() *memPeerchat { return &memPeerchat{} }

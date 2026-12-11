package storage

import "sync"

// memSake is Memory's sake domain.
type memSake struct {
	mu sync.Mutex
}

func newMemSake() *memSake { return &memSake{} }

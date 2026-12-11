// Package storage holds persistent data. Each domain has its own interface,
// PostgreSQL methods, memory implementation and migration:
//
//	accounts.go  users, profiles, buddy and block lists (0001)
//	persist.go   gstats persistent data and game snapshots (0002)
//	cdkeys.go    CD keys and their profiles (0003)
//	peerchat.go  peerchat usermodes, channel properties, operators (0004)
//	fesl.go      EA FESL entitlements and inventory (0005)
//	sake.go      web services: SAKE storage, competition (0006)
//	news.go      announcements and MOTDs games fetch (0008)
//
// PostgreSQL is the production store; Memory serves tests and quick runs.
package storage

import (
	"errors"
)

var (
	// ErrNotFound reports a missing record.
	ErrNotFound = errors.New("storage: not found")
	// ErrConflict reports a unique value already in use.
	ErrConflict = errors.New("storage: already in use")
	// ErrInvalid reports fields a domain's validation rejects.
	ErrInvalid = errors.New("storage: invalid fields")
)

// Store is every domain together; services take the narrow interface they need.
type Store interface {
	Accounts
	Persist
	CDKeys
	Peerchat
	FESL
	Sake
	News
}

package storage

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"strings"
)

// CDKeys is OpenSpy's KeyMaster: keys per game, their profiles and per-game
// rules (docs/services/cdkey.md). Tables: migrations/0003_cdkeys.sql.
type CDKeys interface {
	// CreateCDKey adds a game's key; ErrConflict if the game has it already.
	CreateCDKey(ctx context.Context, gameID int, key string, insertedByUser bool) (CDKey, error)
	// FindCDKey finds a game's key given as plaintext or as its hex MD5.
	FindCDKey(ctx context.Context, gameID int, keyOrHash string) (CDKey, error)
	// CDKeyByHash finds a game's key by its hex MD5 only.
	CDKeyByHash(ctx context.Context, gameID int, hash string) (CDKey, error)
	// DeleteCDKey removes a key and its registrations, or ErrNotFound.
	DeleteCDKey(ctx context.Context, id int64) error
	// CDKeyProfiles lists the profiles that registered a key, first
	// registration first (the first is the key's owner).
	CDKeyProfiles(ctx context.Context, cdkeyID int64) ([]int, error)
	// ProfileCDKey finds the key a profile registered for a game, or
	// ErrNotFound.
	ProfileCDKey(ctx context.Context, gameID, profileID int) (CDKey, error)
	// AssociateCDKey registers a key (added if unknown, unless the rule says
	// ErrBadCDKey) to an existing profile; ErrCDKeyAlreadySet if it has one.
	AssociateCDKey(ctx context.Context, gameID int, key string, profileID int) error
	// CDKeyRule reports whether a game refuses unknown keys (default false).
	CDKeyRule(ctx context.Context, gameID int) (failIfNotFound bool, err error)
	// SetCDKeyRule sets a game's rule.
	SetCDKeyRule(ctx context.Context, gameID int, failIfNotFound bool) error
	// CDKeyValid is TestCDKeyValid: any key passes unless the game's rule
	// fails unknown keys; then the key (plaintext or MD5) must be known.
	CDKeyValid(ctx context.Context, gameID int, keyOrHash string) (bool, error)

	// ImportCDKey inserts k with its ID, InsertedByUser and Hash (empty: the
	// key's MD5); false when the ID exists. ErrConflict: the game has the hash.
	ImportCDKey(ctx context.Context, k CDKey) (bool, error)
	// ImportProfileCDKey inserts a registration with its ID (the lowest is the
	// owner); false when the ID exists, ErrNotFound without the key.
	ImportProfileCDKey(ctx context.Context, id, cdkeyID int64, profileID int) (bool, error)
}

var (
	// ErrBadCDKey reports an unknown key for a game that refuses them
	// (upstream BadCdKeyException, GP "The cdkey is invalid.").
	ErrBadCDKey = errors.New("storage: bad cd key")
	// ErrCDKeyAlreadySet reports a profile that already registered a key
	// for the game (upstream CdKeyAlreadySetException).
	ErrCDKeyAlreadySet = errors.New("storage: profile already has a cd key")
)

// CDKey is one known key.
type CDKey struct {
	ID     int64
	GameID int
	Key    string
	// Hash is the lowercase hex MD5 of Key, which clients send.
	Hash string
	// InsertedByUser marks a key first seen in a registration.
	InsertedByUser bool
}

// CDKeyHash is the lowercase hex MD5 of a key.
func CDKeyHash(key string) string {
	sum := md5.Sum([]byte(key))
	return hex.EncodeToString(sum[:])
}

func cdkeyNormalHash(hash string) string { return strings.ToLower(hash) }

func cdkeyValidate(gameID int, key string) error {
	if gameID < 0 || key == "" {
		return ErrInvalid
	}
	return nil
}

package storage

import (
	"context"
	"strings"
	"time"
)

// PeerchatUsermode gives channel flags (op, voice, ban, gag) to users
// matching its masks (docs/services/peerchat.md).
type PeerchatUsermode struct {
	ID          int64
	ChannelMask string
	// HostMask matches the user's IP, MachineID the USER realname; empty
	// matches anyone.
	HostMask, MachineID string
	Comment             string
	// ProfileID 0 matches anyone.
	ProfileID int
	ModeFlags int
	// GameID nil matches any game; peerchat gives -2, -3 and -4 meanings.
	GameID *int
	// ExpiresAt zero never expires.
	ExpiresAt time.Time
	SetByNick string
	SetByHost string
	SetByPID  int
	SetAt     time.Time
}

// PeerchatChanprops is settings for channels matching ChannelMask (longest
// mask wins); the mask is stored lowercase and unique.
type PeerchatChanprops struct {
	ID          int64
	ChannelMask string
	Password    string
	EntryMsg    string
	Comment     string
	Topic       string
	GroupName   string
	Limit       int
	ModeFlags   int
	OnlyOwner   bool
	// ExpiresAt zero never expires.
	ExpiresAt time.Time
	SetByNick string
	SetByHost string
	SetByPID  int
	SetAt     time.Time
}

// Peerchat is peerchat usermodes, channel properties and global operators.
// Its tables are created by migrations/0004_peerchat.sql.
type Peerchat interface {
	// CreatePeerchatUsermode stores m and returns it with its ID and SetAt.
	// An empty channel mask is ErrInvalid.
	CreatePeerchatUsermode(ctx context.Context, m PeerchatUsermode) (PeerchatUsermode, error)
	// PeerchatUsermodes lists the usermodes not expired at now, by ID.
	PeerchatUsermodes(ctx context.Context, now time.Time) ([]PeerchatUsermode, error)
	// DeletePeerchatUsermode deletes one usermode and returns it, or
	// ErrNotFound.
	DeletePeerchatUsermode(ctx context.Context, id int64) (PeerchatUsermode, error)
	// SetPeerchatChanprops creates or replaces the chanprops for p's mask
	// (ignoring case) and returns the stored record.
	SetPeerchatChanprops(ctx context.Context, p PeerchatChanprops) (PeerchatChanprops, error)
	// PeerchatChanprops lists every chanprops record by ID.
	PeerchatChanprops(ctx context.Context) ([]PeerchatChanprops, error)
	// DeletePeerchatChanprops deletes the chanprops for mask (ignoring case),
	// or returns ErrNotFound.
	DeletePeerchatChanprops(ctx context.Context, mask string) error
	// PeerchatOperFlags returns a profile's global operator flags (0 when
	// it has none).
	PeerchatOperFlags(ctx context.Context, profileID int) (int, error)
	// SetPeerchatOper sets a profile's operator flags.
	SetPeerchatOper(ctx context.Context, profileID, flags int) error
	// DeletePeerchatOper removes a profile's operator flags, or returns
	// ErrNotFound.
	DeletePeerchatOper(ctx context.Context, profileID int) error

	// ImportPeerchatUsermode stores m keeping its ID and SetAt; false when
	// the ID exists.
	ImportPeerchatUsermode(ctx context.Context, m PeerchatUsermode) (bool, error)
	// ImportPeerchatChanprops stores p keeping its ID and SetAt; false when
	// the ID exists, ErrConflict when its mask already has chanprops.
	ImportPeerchatChanprops(ctx context.Context, p PeerchatChanprops) (bool, error)
}

func normalizeUsermode(m PeerchatUsermode) (PeerchatUsermode, error) {
	if m.ChannelMask == "" {
		return m, ErrInvalid
	}
	if m.SetAt.IsZero() {
		m.SetAt = time.Now()
	}
	m.SetAt = m.SetAt.UTC().Truncate(time.Microsecond)
	if !m.ExpiresAt.IsZero() {
		m.ExpiresAt = m.ExpiresAt.UTC().Truncate(time.Microsecond)
	}
	return m, nil
}

func normalizeChanprops(p PeerchatChanprops) (PeerchatChanprops, error) {
	p.ChannelMask = strings.ToLower(p.ChannelMask)
	if p.ChannelMask == "" {
		return p, ErrInvalid
	}
	if p.SetAt.IsZero() {
		p.SetAt = time.Now()
	}
	p.SetAt = p.SetAt.UTC().Truncate(time.Microsecond)
	if !p.ExpiresAt.IsZero() {
		p.ExpiresAt = p.ExpiresAt.UTC().Truncate(time.Microsecond)
	}
	return p, nil
}

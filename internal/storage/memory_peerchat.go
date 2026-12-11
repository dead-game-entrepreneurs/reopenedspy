package storage

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

// memPeerchat is Memory's peerchat domain.
type memPeerchat struct {
	mu        sync.Mutex
	usermodes []PeerchatUsermode
	chanprops []PeerchatChanprops
	opers     map[int]int
	nextMode  int64
	nextProps int64
}

func newMemPeerchat() *memPeerchat { return &memPeerchat{opers: map[int]int{}} }

func copyUsermode(m PeerchatUsermode) PeerchatUsermode {
	if m.GameID != nil {
		g := *m.GameID
		m.GameID = &g
	}
	return m
}

func (m *memPeerchat) CreatePeerchatUsermode(_ context.Context, um PeerchatUsermode) (PeerchatUsermode, error) {
	um, err := normalizeUsermode(um)
	if err != nil {
		return um, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextMode++
	um.ID = m.nextMode
	m.usermodes = append(m.usermodes, copyUsermode(um))
	return copyUsermode(um), nil
}

func (m *memPeerchat) PeerchatUsermodes(_ context.Context, now time.Time) ([]PeerchatUsermode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []PeerchatUsermode{}
	for _, um := range m.usermodes {
		if um.ExpiresAt.IsZero() || um.ExpiresAt.After(now) {
			out = append(out, copyUsermode(um))
		}
	}
	return out, nil
}

func (m *memPeerchat) DeletePeerchatUsermode(_ context.Context, id int64) (PeerchatUsermode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.usermodes, func(um PeerchatUsermode) bool { return um.ID == id })
	if i < 0 {
		return PeerchatUsermode{}, ErrNotFound
	}
	um := m.usermodes[i]
	m.usermodes = slices.Delete(m.usermodes, i, i+1)
	return um, nil
}

func (m *memPeerchat) SetPeerchatChanprops(_ context.Context, p PeerchatChanprops) (PeerchatChanprops, error) {
	p, err := normalizeChanprops(p)
	if err != nil {
		return p, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, old := range m.chanprops {
		if old.ChannelMask == p.ChannelMask {
			p.ID = old.ID
			m.chanprops[i] = p
			return p, nil
		}
	}
	m.nextProps++
	p.ID = m.nextProps
	m.chanprops = append(m.chanprops, p)
	return p, nil
}

func (m *memPeerchat) PeerchatChanprops(context.Context) ([]PeerchatChanprops, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]PeerchatChanprops{}, m.chanprops...), nil
}

func (m *memPeerchat) DeletePeerchatChanprops(_ context.Context, mask string) error {
	mask = strings.ToLower(mask)
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.chanprops, func(p PeerchatChanprops) bool { return p.ChannelMask == mask })
	if i < 0 {
		return ErrNotFound
	}
	m.chanprops = slices.Delete(m.chanprops, i, i+1)
	return nil
}

func (m *memPeerchat) PeerchatOperFlags(_ context.Context, profileID int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.opers[profileID], nil
}

func (m *memPeerchat) SetPeerchatOper(_ context.Context, profileID, flags int) error {
	if profileID <= 0 {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opers[profileID] = flags
	return nil
}

func (m *memPeerchat) DeletePeerchatOper(_ context.Context, profileID int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.opers[profileID]; !ok {
		return ErrNotFound
	}
	delete(m.opers, profileID)
	return nil
}

func (m *memPeerchat) ImportPeerchatUsermode(_ context.Context, um PeerchatUsermode) (bool, error) {
	um, err := normalizeUsermode(um)
	if err != nil || um.ID <= 0 {
		return false, ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i, found := slices.BinarySearchFunc(m.usermodes, um.ID,
		func(o PeerchatUsermode, id int64) int { return cmp.Compare(o.ID, id) })
	if found {
		return false, nil
	}
	m.usermodes = slices.Insert(m.usermodes, i, copyUsermode(um))
	m.nextMode = max(m.nextMode, um.ID)
	return true, nil
}

func (m *memPeerchat) ImportPeerchatChanprops(_ context.Context, p PeerchatChanprops) (bool, error) {
	p, err := normalizeChanprops(p)
	if err != nil || p.ID <= 0 {
		return false, ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i, found := slices.BinarySearchFunc(m.chanprops, p.ID,
		func(o PeerchatChanprops, id int64) int { return cmp.Compare(o.ID, id) })
	if found {
		return false, nil
	}
	if slices.ContainsFunc(m.chanprops, func(o PeerchatChanprops) bool { return o.ChannelMask == p.ChannelMask }) {
		return false, ErrConflict
	}
	m.chanprops = slices.Insert(m.chanprops, i, p)
	m.nextProps = max(m.nextProps, p.ID)
	return true, nil
}

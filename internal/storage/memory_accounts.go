package storage

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

// memAccounts is Memory's accounts domain.
type memAccounts struct {
	mu       sync.Mutex
	users    map[int64]*User
	profiles map[int64]*Profile
	buddies  map[[2]int64]time.Time
	blocks   map[[2]int64]time.Time
	requests map[[2]int64]BuddyRequest
	messages []OfflineMessage
	nextUser int64
	nextProf int64
	nextMsg  int64
}

func newMemAccounts() *memAccounts {
	return &memAccounts{
		users: map[int64]*User{}, profiles: map[int64]*Profile{}, buddies: map[[2]int64]time.Time{},
		blocks: map[[2]int64]time.Time{}, requests: map[[2]int64]BuddyRequest{},
	}
}

func (m *memAccounts) emailTaken(email string, partner int, except int64) bool {
	for _, u := range m.users {
		if !u.Deleted && u.ID != except && u.Email == email && u.PartnerCode == partner {
			return true
		}
	}
	return false
}

func (m *memAccounts) CreateUser(_ context.Context, u User) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u.Email = foldName(u.Email)
	if u.ID != 0 && m.users[u.ID] != nil {
		return User{}, ErrConflict
	}
	if m.emailTaken(u.Email, u.PartnerCode, 0) {
		return User{}, ErrConflict
	}
	if u.ID == 0 {
		m.nextUser++
		u.ID = m.nextUser
	}
	m.nextUser = max(m.nextUser, u.ID)
	u.Deleted = false
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	}
	c := u
	m.users[u.ID] = &c
	return u, nil
}

func (m *memAccounts) liveUser(id int64) *User {
	if u := m.users[id]; u != nil && !u.Deleted {
		return u
	}
	return nil
}

func (m *memAccounts) UserByID(_ context.Context, id int64) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u := m.liveUser(id); u != nil {
		return *u, nil
	}
	return User{}, ErrNotFound
}

func (m *memAccounts) UserByEmail(_ context.Context, email string, partner int) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	email = foldName(email)
	var best *User
	for _, u := range m.users {
		if u.Deleted || u.Email != email || (partner != AnyPartner && u.PartnerCode != partner) {
			continue
		}
		if best == nil || u.ID < best.ID {
			best = u
		}
	}
	if best == nil {
		return User{}, ErrNotFound
	}
	return *best, nil
}

func (m *memAccounts) UpdateUser(_ context.Context, u User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.liveUser(u.ID)
	if cur == nil {
		return ErrNotFound
	}
	email := foldName(u.Email)
	if m.emailTaken(email, cur.PartnerCode, u.ID) {
		return ErrConflict
	}
	cur.Email = email
	if u.PasswordMD5 != "" {
		cur.PasswordMD5 = u.PasswordMD5
	}
	cur.PublicMask, cur.VideoCard1RAM, cur.VideoCard2RAM = u.PublicMask, u.VideoCard1RAM, u.VideoCard2RAM
	cur.CPUSpeed, cur.CPUBrandID, cur.ConnectionID = u.CPUSpeed, u.CPUBrandID, u.ConnectionID
	cur.ConnectionSpeed, cur.HasNetwork, cur.EmailVerified = u.ConnectionSpeed, u.HasNetwork, u.EmailVerified
	return nil
}

func (m *memAccounts) DeleteUser(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.liveUser(id)
	if u == nil {
		return ErrNotFound
	}
	u.Deleted = true
	for _, p := range m.profiles {
		if p.UserID == id {
			p.Deleted = true
		}
	}
	return nil
}

func (m *memAccounts) uniquenickTaken(p Profile) bool {
	if p.NamespaceID == 0 || p.Uniquenick == "" {
		return false
	}
	key := foldName(p.Uniquenick)
	for _, o := range m.profiles {
		if !o.Deleted && o.ID != p.ID && o.NamespaceID == p.NamespaceID && o.PartnerCode == p.PartnerCode &&
			foldName(o.Uniquenick) == key {
			return true
		}
	}
	return false
}

func (m *memAccounts) CreateProfile(_ context.Context, p Profile) (Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.liveUser(p.UserID)
	if u == nil {
		return Profile{}, ErrNotFound
	}
	if p.ID != 0 && m.profiles[p.ID] != nil {
		return Profile{}, ErrConflict
	}
	p.PartnerCode = u.PartnerCode
	if m.uniquenickTaken(p) {
		return Profile{}, ErrConflict
	}
	if p.ID == 0 {
		m.nextProf++
		p.ID = m.nextProf
	}
	m.nextProf = max(m.nextProf, p.ID)
	if !p.Birthday.Valid() {
		p.Birthday = Date{}
	}
	p.Deleted = false
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now().UTC()
	}
	c := p
	m.profiles[p.ID] = &c
	return p, nil
}

func (m *memAccounts) liveProfile(id int64) *Profile {
	p := m.profiles[id]
	if p == nil || p.Deleted || m.liveUser(p.UserID) == nil {
		return nil
	}
	return p
}

func (m *memAccounts) ProfileByID(_ context.Context, id int64) (Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.liveProfile(id); p != nil {
		return *p, nil
	}
	return Profile{}, ErrNotFound
}

func (m *memAccounts) FindProfiles(_ context.Context, q ProfileQuery) ([]Profile, error) {
	if !q.narrow() {
		return nil, ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Profile
	for id := range m.profiles {
		p := m.liveProfile(id)
		if p == nil || (q.UserID != 0 && p.UserID != q.UserID) ||
			(q.Nick != "" && foldName(p.Nick) != foldName(q.Nick)) ||
			(q.Uniquenick != "" && foldName(p.Uniquenick) != foldName(q.Uniquenick)) ||
			(q.NamespaceIDs != nil && !slices.Contains(q.NamespaceIDs, p.NamespaceID)) ||
			(q.PartnerCode != AnyPartner && p.PartnerCode != q.PartnerCode) ||
			(q.SearchUniquenicks && (p.Uniquenick == "" ||
				!strings.Contains(foldName(p.Uniquenick), foldName(q.UniquenickContains)))) {
			continue
		}
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b Profile) int { return cmp.Compare(a.ID, b.ID) })
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

func (m *memAccounts) UpdateProfile(_ context.Context, p Profile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.liveProfile(p.ID)
	if cur == nil {
		return ErrNotFound
	}
	p.PartnerCode, p.UserID, p.CreatedAt, p.Admin = cur.PartnerCode, cur.UserID, cur.CreatedAt, cur.Admin
	if m.uniquenickTaken(p) {
		return ErrConflict
	}
	if !p.Birthday.Valid() {
		p.Birthday = Date{}
	}
	p.Deleted = false
	*cur = p
	return nil
}

func (m *memAccounts) DeleteProfile(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.liveProfile(id)
	if p == nil {
		return ErrNotFound
	}
	p.Deleted = true
	return nil
}

func (m *memAccounts) addPair(set map[[2]int64]time.Time, from, to int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.profiles[from] == nil || m.profiles[to] == nil {
		return ErrNotFound
	}
	if _, ok := set[[2]int64{from, to}]; !ok {
		set[[2]int64{from, to}] = time.Now()
	}
	return nil
}

func (m *memAccounts) removePair(set map[[2]int64]time.Time, from, to int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := set[[2]int64{from, to}]
	delete(set, [2]int64{from, to})
	return ok, nil
}

// pairs lists one side of set: the "to" side for from (reverse false) or the
// "from" side for to, ordered by ID, without deleted profiles.
func (m *memAccounts) pairs(set map[[2]int64]time.Time, id int64, reverse bool) []int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []int64
	for k := range set {
		mine, other := k[0], k[1]
		if reverse {
			mine, other = other, mine
		}
		if mine == id && m.liveProfile(other) != nil {
			out = append(out, other)
		}
	}
	slices.Sort(out)
	return out
}

func (m *memAccounts) AddBuddy(_ context.Context, from, to int64) error {
	return m.addPair(m.buddies, from, to)
}

func (m *memAccounts) RemoveBuddy(_ context.Context, from, to int64) (bool, error) {
	return m.removePair(m.buddies, from, to)
}

func (m *memAccounts) Buddies(_ context.Context, from int64) ([]int64, error) {
	return m.pairs(m.buddies, from, false), nil
}

func (m *memAccounts) BuddiesOf(_ context.Context, to int64) ([]int64, error) {
	return m.pairs(m.buddies, to, true), nil
}

func (m *memAccounts) AddBlock(_ context.Context, from, to int64) error {
	return m.addPair(m.blocks, from, to)
}

func (m *memAccounts) RemoveBlock(_ context.Context, from, to int64) (bool, error) {
	return m.removePair(m.blocks, from, to)
}

func (m *memAccounts) Blocks(_ context.Context, from int64) ([]int64, error) {
	return m.pairs(m.blocks, from, false), nil
}

func (m *memAccounts) BlockedBy(_ context.Context, to int64) ([]int64, error) {
	return m.pairs(m.blocks, to, true), nil
}

func (m *memAccounts) AddBuddyRequest(_ context.Context, r BuddyRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.profiles[r.From] == nil || m.profiles[r.To] == nil {
		return ErrNotFound
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	m.requests[[2]int64{r.From, r.To}] = r
	return nil
}

func (m *memAccounts) TakeBuddyRequest(_ context.Context, from, to int64, since time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.requests[[2]int64{from, to}]
	delete(m.requests, [2]int64{from, to})
	return ok && !r.CreatedAt.Before(since), nil
}

func (m *memAccounts) BuddyRequests(_ context.Context, to int64, since time.Time) ([]BuddyRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []BuddyRequest
	for _, r := range m.requests {
		if r.To == to && !r.CreatedAt.Before(since) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b BuddyRequest) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

func (m *memAccounts) PruneBuddyRequests(_ context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for k, r := range m.requests {
		if r.CreatedAt.Before(before) {
			delete(m.requests, k)
			n++
		}
	}
	return n, nil
}

func (m *memAccounts) AddOfflineMessage(_ context.Context, msg OfflineMessage, limit int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, o := range m.messages {
		if o.To == msg.To {
			n++
		}
	}
	if n >= limit {
		return false, nil
	}
	m.nextMsg++
	msg.ID = m.nextMsg
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = time.Now()
	}
	m.messages = append(m.messages, msg)
	return true, nil
}

func (m *memAccounts) TakeOfflineMessages(_ context.Context, to int64) ([]OfflineMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out, keep []OfflineMessage
	for _, o := range m.messages {
		if o.To == to {
			out = append(out, o)
		} else {
			keep = append(keep, o)
		}
	}
	m.messages = keep
	return out, nil
}

func (m *memAccounts) AnyUsers(context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.users) > 0, nil
}

func (m *memAccounts) ImportUser(_ context.Context, u User) (bool, error) {
	if u.ID <= 0 {
		return false, ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.users[u.ID] != nil {
		return false, nil
	}
	u.Email = foldName(u.Email)
	if !u.Deleted && m.emailTaken(u.Email, u.PartnerCode, 0) {
		return false, ErrConflict
	}
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	}
	m.nextUser = max(m.nextUser, u.ID)
	m.users[u.ID] = &u
	return true, nil
}

func (m *memAccounts) ImportProfile(_ context.Context, p Profile) (bool, error) {
	if p.ID <= 0 {
		return false, ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.users[p.UserID]
	if u == nil {
		return false, ErrNotFound
	}
	if m.profiles[p.ID] != nil {
		return false, nil
	}
	p.PartnerCode = u.PartnerCode
	if !p.Deleted && m.uniquenickTaken(p) {
		return false, ErrConflict
	}
	if !p.Birthday.Valid() {
		p.Birthday = Date{}
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now().UTC()
	}
	m.nextProf = max(m.nextProf, p.ID)
	m.profiles[p.ID] = &p
	return true, nil
}

func (m *memAccounts) SetUserPasswordEnc(_ context.Context, id int64, enc []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.liveUser(id)
	if cur == nil {
		return ErrNotFound
	}
	cur.PasswordEnc = append([]byte(nil), enc...)
	return nil
}

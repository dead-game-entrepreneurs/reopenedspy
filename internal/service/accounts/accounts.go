// Package accounts is the shared account service: registration, profile
// lookups and updates, password and GP-proof authentication, pre-auth tokens
// and auth sessions (login tickets). GP, search, peerchat, gstats, cdkey, FESL
// and the web services call it through their own interfaces.
//
// It is not tied to a Runtime: its in-memory state (auth sessions) has its
// own mutex, so runtimes may share it. Methods taking a context call storage
// and must run with Runtime.Mu released (Session.Storage); the others are
// memory-only and safe with a Runtime.Mu held. It never takes a Runtime.Mu.
// docs/services/accounts.md.
package accounts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Store is the storage the service uses (storage.Accounts).
type Store interface {
	storage.Accounts
}

// Errors, mapped from upstream's web-backend exceptions (Exception/*.cs).
var (
	ErrNoSuchUser              = errors.New("accounts: no such user")
	ErrInvalidCredentials      = errors.New("accounts: invalid credentials")
	ErrUserExists              = errors.New("accounts: user exists with another password")
	ErrNickInvalid             = errors.New("accounts: nick invalid")
	ErrNickInUse               = errors.New("accounts: nick in use")
	ErrUniquenickInvalid       = errors.New("accounts: uniquenick invalid")
	ErrUniquenickInUse         = errors.New("accounts: uniquenick in use")
	ErrEmailInvalid            = errors.New("accounts: email invalid")
	ErrCannotDeleteLastProfile = errors.New("accounts: cannot delete last profile")
)

// InUseError is ErrUniquenickInUse with the owner, when the caller may know
// it (register with the owner's password; upstream's extra profileid/userid).
type InUseError struct{ ProfileID, UserID int64 }

func (e *InUseError) Error() string        { return ErrUniquenickInUse.Error() }
func (e *InUseError) Is(target error) bool { return target == ErrUniquenickInUse }

// Options are the service's settings.
type Options struct {
	// SessionTTL is an auth session's (login ticket's) life; default 6 h.
	SessionTTL time.Duration
	// TicketTTL is a pre-auth token's life; default 24 h.
	TicketTTL time.Duration
	// BuddyRequestTTL is how long a buddy request waits; default 7 days.
	BuddyRequestTTL time.Duration
	// Signer signs pre-auth tokens; nil generates an ephemeral 512-bit key
	// (tokens then die with the process).
	Signer *Signer
	// Passwords keeps passwords encrypted for proofs that need them; nil
	// stores only the MD5, and those proofs fail.
	Passwords *PasswordVault
	// Now defaults to time.Now.
	Now func() time.Time
}

// Session is an auth session: GP's login ticket (\lt\) and upstream's
// /v1/Auth/Session.
type Session struct {
	Key               string
	UserID, ProfileID int64
	// App names the service that made it ("gp", "peerchat", ...).
	App       string
	ExpiresAt time.Time
}

// Service is the account service.
type Service struct {
	store  Store
	opts   Options
	log    *slog.Logger
	signer *Signer

	mu       sync.Mutex
	sessions map[string]Session
}

// New builds the service.
func New(store Store, log *slog.Logger, opts Options) (*Service, error) {
	if log == nil {
		log = slog.Default()
	}
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = 6 * time.Hour
	}
	if opts.TicketTTL <= 0 {
		opts.TicketTTL = 24 * time.Hour
	}
	if opts.BuddyRequestTTL <= 0 {
		opts.BuddyRequestTTL = 7 * 24 * time.Hour
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Service{store: store, opts: opts, log: log.With("service", "accounts"), signer: opts.Signer,
		sessions: map[string]Session{}}
	if s.signer == nil {
		k, err := GenerateSigner(512)
		if err != nil {
			return nil, err
		}
		s.signer = k
		s.log.Info("pre-auth key generated", "bits", 512, "persistent", false)
	}
	return s, nil
}

// Store is the underlying store.
func (s *Service) Store() Store { return s.store }

// BuddyRequestCutoff is the oldest creation time of a live buddy request.
func (s *Service) BuddyRequestCutoff() time.Time { return s.opts.Now().Add(-s.opts.BuddyRequestTTL) }

// Run drops expired sessions and buddy requests until ctx ends.
func (s *Service) Run(ctx context.Context) error {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
		now := s.opts.Now()
		s.mu.Lock()
		for k, v := range s.sessions {
			if !now.Before(v.ExpiresAt) {
				delete(s.sessions, k)
			}
		}
		s.mu.Unlock()
		if n, err := s.store.PruneBuddyRequests(ctx, s.BuddyRequestCutoff()); err != nil {
			s.log.Warn("buddy request prune failed", "err", err)
		} else if n > 0 {
			s.log.Debug("buddy requests expired", "count", n)
		}
	}
}

// sessionKey is 24 hex characters, the length upstream caps keys at for
// BF2142 (AuthSessionRepository.generateSessionKey).
func sessionKey() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// NewSession makes an auth session; ttl 0 uses SessionTTL.
func (s *Service) NewSession(userID, profileID int64, app string, ttl time.Duration) Session {
	if ttl <= 0 {
		ttl = s.opts.SessionTTL
	}
	sess := Session{Key: sessionKey(), UserID: userID, ProfileID: profileID, App: app,
		ExpiresAt: s.opts.Now().Add(ttl)}
	s.mu.Lock()
	s.sessions[sess.Key] = sess
	s.mu.Unlock()
	return sess
}

// SessionByKey returns a live session.
func (s *Service) SessionByKey(key string) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[key]
	if !ok || !s.opts.Now().Before(sess.ExpiresAt) {
		return Session{}, false
	}
	return sess, true
}

// DeleteSession ends a session and reports whether it existed.
func (s *Service) DeleteSession(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.sessions[key]
	delete(s.sessions, key)
	return ok
}

// LookupSession resolves a live session's user and profile.
func (s *Service) LookupSession(ctx context.Context, key string) (storage.User, storage.Profile, Session, error) {
	sess, ok := s.SessionByKey(key)
	if !ok {
		return storage.User{}, storage.Profile{}, Session{}, ErrInvalidCredentials
	}
	u, p, err := s.ProfileWithUser(ctx, sess.ProfileID)
	return u, p, sess, err
}

// notFound maps storage.ErrNotFound to e.
func notFound(err, e error) error {
	if errors.Is(err, storage.ErrNotFound) {
		return e
	}
	return err
}

// User returns a live user (ErrNoSuchUser).
func (s *Service) User(ctx context.Context, id int64) (storage.User, error) {
	u, err := s.store.UserByID(ctx, id)
	return u, notFound(err, ErrNoSuchUser)
}

// UserByEmail finds a user; partnerCode storage.AnyPartner matches any.
func (s *Service) UserByEmail(ctx context.Context, email string, partnerCode int) (storage.User, error) {
	u, err := s.store.UserByEmail(ctx, email, partnerCode)
	return u, notFound(err, ErrNoSuchUser)
}

// Profile returns a live profile (ErrNoSuchUser).
func (s *Service) Profile(ctx context.Context, id int64) (storage.Profile, error) {
	p, err := s.store.ProfileByID(ctx, id)
	return p, notFound(err, ErrNoSuchUser)
}

// ProfileWithUser returns a live profile and its user.
func (s *Service) ProfileWithUser(ctx context.Context, id int64) (storage.User, storage.Profile, error) {
	p, err := s.Profile(ctx, id)
	if err != nil {
		return storage.User{}, storage.Profile{}, err
	}
	u, err := s.User(ctx, p.UserID)
	return u, p, err
}

// FindProfiles searches profiles; an unnarrowed query finds nothing, as
// upstream's "wide" lookups.
func (s *Service) FindProfiles(ctx context.Context, q storage.ProfileQuery) ([]storage.Profile, error) {
	ps, err := s.store.FindProfiles(ctx, q)
	if errors.Is(err, storage.ErrInvalid) {
		return nil, nil
	}
	return ps, err
}

// ProfilesOfUser lists a user's profiles; namespaceID -1 means any.
func (s *Service) ProfilesOfUser(ctx context.Context, userID int64, namespaceID int) ([]storage.Profile, error) {
	q := storage.ProfileQuery{UserID: userID, PartnerCode: storage.AnyPartner}
	if namespaceID >= 0 {
		q.NamespaceIDs = []int{namespaceID}
	}
	return s.FindProfiles(ctx, q)
}

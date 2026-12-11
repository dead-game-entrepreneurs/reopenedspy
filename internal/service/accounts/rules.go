package accounts

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Field limits (GP_*_LEN less the terminator; upstream's column sizes).
const (
	MaxNick       = 30
	MaxUniquenick = 20
	MaxEmail      = 50
)

// NamespaceIGN has the strict uniquenick alphabet (ProfileRepository).
const NamespaceIGN = 15

func plainText(s string, limit int) bool {
	if s == "" || len(s) > limit {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == '\\' || s[i] == 0x7f {
			return false
		}
	}
	return true
}

// ValidEmail: 1-50 bytes without control characters or backslashes.
func ValidEmail(email string) bool { return plainText(email, MaxEmail) }

// ValidNick: 1-30 bytes without control characters or backslashes.
func ValidNick(nick string) bool { return plainText(nick, MaxNick) }

// ValidUniquenick is upstream's CheckUniqueNickValid plus the 20-byte limit;
// namespace 0 has no uniquenicks, so anything passes there.
func ValidUniquenick(uniquenick string, namespaceID int) bool {
	if namespaceID == 0 {
		return true
	}
	if uniquenick == "" || len(uniquenick) > MaxUniquenick {
		return false
	}
	if namespaceID == NamespaceIGN {
		for _, r := range uniquenick {
			if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
				return false
			}
		}
		return true
	}
	switch uniquenick[0] {
	case '@', '+', '#', ':':
		return false
	}
	for _, r := range uniquenick {
		if r <= 34 || r >= 126 || r == '\\' || r == ',' {
			return false
		}
	}
	return true
}

// PasswordMatches accepts the password or its hex MD5 (upstream's Login
// takes the MD5 from peerchat).
func PasswordMatches(u storage.User, password string) bool {
	return u.PasswordMD5 != "" && (gp.MD5Hex(password) == u.PasswordMD5 || strings.ToLower(password) == u.PasswordMD5)
}

// Registration is a new user and profile (upstream UserController register).
type Registration struct {
	Email string
	// Password is the plain password; PasswordMD5 may replace it.
	Password, PasswordMD5 string
	PartnerCode           int
	Nick, Uniquenick      string
	NamespaceID           int
}

func (r Registration) passwordMD5() string {
	if r.Password == "" && r.PasswordMD5 != "" {
		return strings.ToLower(r.PasswordMD5)
	}
	return gp.MD5Hex(r.Password)
}

// Register creates the user (or reuses it when the password matches) and a
// profile (or returns the user's existing one with that nick). Errors:
// ErrEmailInvalid, ErrNickInvalid, ErrUniquenickInvalid, *InUseError,
// ErrUserExists.
func (s *Service) Register(ctx context.Context, r Registration) (storage.User, storage.Profile, error) {
	r.Email = strings.ToLower(r.Email)
	if r.NamespaceID == 0 {
		r.Uniquenick = ""
	}
	if !ValidEmail(r.Email) {
		return storage.User{}, storage.Profile{}, ErrEmailInvalid
	}
	if err := checkNames(r.Nick, r.Uniquenick, r.NamespaceID); err != nil {
		return storage.User{}, storage.Profile{}, err
	}
	pw := r.passwordMD5()
	user, err := s.store.UserByEmail(ctx, r.Email, r.PartnerCode)
	exists := err == nil
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return storage.User{}, storage.Profile{}, err
	}
	if r.Uniquenick != "" {
		owner, inUse, err := s.UniquenickInUse(ctx, r.Uniquenick, r.NamespaceID, r.PartnerCode)
		if err != nil {
			return storage.User{}, storage.Profile{}, err
		}
		if inUse {
			if !exists {
				return storage.User{}, storage.Profile{}, &InUseError{}
			}
			if user.PasswordMD5 != pw {
				return user, storage.Profile{}, ErrUserExists
			}
			s.rememberPassword(ctx, user, r.Password)
			return user, storage.Profile{}, &InUseError{ProfileID: owner.ID, UserID: owner.UserID}
		}
	}
	if exists {
		if user.PasswordMD5 != pw {
			return user, storage.Profile{}, ErrUserExists
		}
		s.rememberPassword(ctx, user, r.Password)
	} else {
		user, err = s.store.CreateUser(ctx, storage.User{Email: r.Email, PasswordMD5: pw, PartnerCode: r.PartnerCode,
			PasswordEnc: s.sealFor(r.Password)})
		if errors.Is(err, storage.ErrConflict) {
			return storage.User{}, storage.Profile{}, ErrUserExists
		}
		if err != nil {
			return storage.User{}, storage.Profile{}, err
		}
	}
	p, err := s.createProfile(ctx, user, r.Nick, r.Uniquenick, r.NamespaceID)
	return user, p, err
}

func checkNames(nick, uniquenick string, namespaceID int) error {
	if nick == "" && uniquenick == "" {
		return ErrNickInvalid
	}
	if nick != "" && !ValidNick(nick) {
		return ErrNickInvalid
	}
	if uniquenick != "" && !ValidUniquenick(uniquenick, namespaceID) {
		return ErrUniquenickInvalid
	}
	return nil
}

// sameNames is upstream's PerformNickChecks match within one user and namespace.
func sameNames(p storage.Profile, nick, uniquenick string) bool {
	return (nick == "" || strings.EqualFold(p.Nick, nick)) && (uniquenick == "" || strings.EqualFold(p.Uniquenick, uniquenick))
}

func (s *Service) createProfile(ctx context.Context, user storage.User, nick, uniquenick string, ns int) (storage.Profile, error) {
	existing, err := s.ProfilesOfUser(ctx, user.ID, ns)
	if err != nil {
		return storage.Profile{}, err
	}
	for _, p := range existing {
		if sameNames(p, nick, uniquenick) {
			return p, nil
		}
	}
	if uniquenick != "" {
		owner, inUse, err := s.UniquenickInUse(ctx, uniquenick, ns, user.PartnerCode)
		if err != nil {
			return storage.Profile{}, err
		}
		if inUse {
			return storage.Profile{}, &InUseError{ProfileID: owner.ID, UserID: owner.UserID}
		}
	}
	p, err := s.store.CreateProfile(ctx, storage.Profile{UserID: user.ID, Nick: nick, Uniquenick: uniquenick, NamespaceID: ns})
	if errors.Is(err, storage.ErrConflict) {
		return storage.Profile{}, ErrUniquenickInUse
	}
	return p, notFound(err, ErrNoSuchUser)
}

// NewProfile adds a profile to a user, or returns the user's profile with
// that nick in the namespace (upstream ProfileRepository.Create).
func (s *Service) NewProfile(ctx context.Context, userID int64, nick, uniquenick string, namespaceID int) (storage.Profile, error) {
	if namespaceID == 0 {
		uniquenick = ""
	}
	if err := checkNames(nick, uniquenick, namespaceID); err != nil {
		return storage.Profile{}, err
	}
	u, err := s.User(ctx, userID)
	if err != nil {
		return storage.Profile{}, err
	}
	return s.createProfile(ctx, u, nick, uniquenick, namespaceID)
}

// UniquenickInUse finds the live profile holding a uniquenick in a namespace;
// partnerCode storage.AnyPartner matches any. Namespace 0 is never in use.
func (s *Service) UniquenickInUse(ctx context.Context, uniquenick string, namespaceID, partnerCode int) (storage.Profile, bool, error) {
	if namespaceID == 0 || uniquenick == "" {
		return storage.Profile{}, false, nil
	}
	ps, err := s.FindProfiles(ctx, storage.ProfileQuery{Uniquenick: uniquenick, NamespaceIDs: []int{namespaceID},
		PartnerCode: partnerCode, Limit: 1})
	if err != nil || len(ps) == 0 {
		return storage.Profile{}, false, err
	}
	return ps[0], true, nil
}

// UpdateProfile stores a profile's fields with the register rules: no
// uniquenick in namespace 0, valid names, and no clash with another of the
// user's profiles (ErrNickInUse) or another uniquenick holder (*InUseError).
func (s *Service) UpdateProfile(ctx context.Context, p storage.Profile) error {
	if p.NamespaceID == 0 {
		p.Uniquenick = ""
	}
	if p.Nick != "" && !ValidNick(p.Nick) {
		return ErrNickInvalid
	}
	if p.Uniquenick != "" && !ValidUniquenick(p.Uniquenick, p.NamespaceID) {
		return ErrUniquenickInvalid
	}
	cur, err := s.Profile(ctx, p.ID)
	if err != nil {
		return err
	}
	siblings, err := s.ProfilesOfUser(ctx, cur.UserID, p.NamespaceID)
	if err != nil {
		return err
	}
	for _, o := range siblings {
		if o.ID != p.ID && p.Nick != "" && sameNames(o, p.Nick, p.Uniquenick) {
			return ErrNickInUse
		}
	}
	if p.Uniquenick != "" {
		owner, inUse, err := s.UniquenickInUse(ctx, p.Uniquenick, p.NamespaceID, cur.PartnerCode)
		if err != nil {
			return err
		}
		if inUse && owner.ID != p.ID {
			return &InUseError{ProfileID: owner.ID, UserID: owner.UserID}
		}
	}
	err = s.store.UpdateProfile(ctx, p)
	if errors.Is(err, storage.ErrConflict) {
		return ErrUniquenickInUse
	}
	return notFound(err, ErrNoSuchUser)
}

// UpdateUser stores a user's fields; a new email must be free in the partner
// code (ErrUserExists) and resets email verification; password, when not
// empty, replaces the password.
func (s *Service) UpdateUser(ctx context.Context, u storage.User, password string) error {
	u.Email = strings.ToLower(u.Email)
	if !ValidEmail(u.Email) {
		return ErrEmailInvalid
	}
	cur, err := s.User(ctx, u.ID)
	if err != nil {
		return err
	}
	if u.Email != cur.Email {
		u.EmailVerified = false
	}
	u.PasswordMD5 = ""
	if password != "" {
		u.PasswordMD5 = gp.MD5Hex(password)
	}
	err = s.store.UpdateUser(ctx, u)
	if errors.Is(err, storage.ErrConflict) {
		return ErrUserExists
	}
	if err == nil && password != "" {
		// A new password replaces (or, without a vault, drops) the encrypted copy.
		err = s.store.SetUserPasswordEnc(ctx, u.ID, s.sealFor(password))
	}
	return notFound(err, ErrNoSuchUser)
}

// DeleteProfile soft-deletes a profile unless it is its user's last.
func (s *Service) DeleteProfile(ctx context.Context, profileID int64) error {
	p, err := s.Profile(ctx, profileID)
	if err != nil {
		return err
	}
	all, err := s.ProfilesOfUser(ctx, p.UserID, -1)
	if err != nil {
		return err
	}
	if len(all) <= 1 {
		return ErrCannotDeleteLastProfile
	}
	return notFound(s.store.DeleteProfile(ctx, profileID), ErrNoSuchUser)
}

// DeleteUser soft-deletes a user and its profiles.
func (s *Service) DeleteUser(ctx context.Context, userID int64) error {
	return notFound(s.store.DeleteUser(ctx, userID), ErrNoSuchUser)
}

// SuggestUniquenicks offers up to n free uniquenicks: the preferred one when
// free, then preferred_N with N in 0-999 (upstream GetNameSuggestions).
func (s *Service) SuggestUniquenicks(ctx context.Context, preferred string, namespaceID, n int) ([]string, error) {
	var out []string
	try := func(name string) error {
		for _, o := range out {
			if o == name {
				return nil
			}
		}
		_, inUse, err := s.UniquenickInUse(ctx, name, namespaceID, storage.AnyPartner)
		if err == nil && !inUse {
			out = append(out, name)
		}
		return err
	}
	if err := try(preferred); err != nil {
		return nil, err
	}
	for attempt := 0; len(out) < n && attempt < 20*n; attempt++ {
		if err := try(preferred + "_" + strconv.Itoa(rand.IntN(1000))); err != nil {
			return nil, err
		}
	}
	return out, nil
}

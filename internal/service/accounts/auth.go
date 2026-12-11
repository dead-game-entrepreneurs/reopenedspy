package accounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// UserLookup selects a user by ID or by email and partner code
// (storage.AnyPartner for any). Neither finds nothing.
type UserLookup struct {
	ID          int64
	Email       string
	PartnerCode int
}

func (s *Service) lookupUser(ctx context.Context, l UserLookup) (storage.User, error) {
	switch {
	case l.ID != 0:
		u, err := s.User(ctx, l.ID)
		if err == nil && l.Email != "" && u.Email != strings.ToLower(l.Email) {
			return storage.User{}, ErrNoSuchUser
		}
		return u, err
	case l.Email != "":
		return s.UserByEmail(ctx, l.Email, l.PartnerCode)
	}
	return storage.User{}, ErrNoSuchUser
}

// AuthUser checks a user's password (plain or hex MD5): upstream /v1/Auth/Login
// without a profile. Errors: ErrNoSuchUser, ErrInvalidCredentials.
func (s *Service) AuthUser(ctx context.Context, l UserLookup, password string) (storage.User, error) {
	u, err := s.lookupUser(ctx, l)
	if err != nil {
		return storage.User{}, err
	}
	if !PasswordMatches(u, password) {
		return storage.User{}, ErrInvalidCredentials
	}
	s.rememberPassword(ctx, u, password)
	return u, nil
}

// NickEmail names a profile by nick within a user. NamespaceID -1 is any
// namespace; PartnerCode storage.AnyPartner any partner.
type NickEmail struct {
	Nick, Email string
	PartnerCode int
	NamespaceID int
}

func (s *Service) nickEmail(ctx context.Context, l NickEmail) (storage.User, storage.Profile, error) {
	u, err := s.UserByEmail(ctx, l.Email, l.PartnerCode)
	if err != nil {
		return storage.User{}, storage.Profile{}, err
	}
	q := storage.ProfileQuery{UserID: u.ID, Nick: l.Nick, PartnerCode: storage.AnyPartner, Limit: 1}
	if l.NamespaceID >= 0 {
		q.NamespaceIDs = []int{l.NamespaceID}
	}
	if l.Nick == "" {
		return u, storage.Profile{}, ErrNickInvalid
	}
	ps, err := s.FindProfiles(ctx, q)
	if err != nil {
		return storage.User{}, storage.Profile{}, err
	}
	if len(ps) == 0 {
		return u, storage.Profile{}, ErrNickInvalid
	}
	return u, ps[0], nil
}

// AuthNickEmail checks a password for a nick and email (search \check\,
// peerchat). Errors: ErrNoSuchUser, ErrNickInvalid, ErrInvalidCredentials.
func (s *Service) AuthNickEmail(ctx context.Context, l NickEmail, password string) (storage.User, storage.Profile, error) {
	u, p, err := s.nickEmail(ctx, l)
	if err != nil {
		return storage.User{}, storage.Profile{}, err
	}
	if !PasswordMatches(u, password) {
		return storage.User{}, storage.Profile{}, ErrInvalidCredentials
	}
	s.rememberPassword(ctx, u, password)
	return u, p, nil
}

func (s *Service) uniquenick(ctx context.Context, uniquenick string, namespaceID, partnerCode int) (storage.User, storage.Profile, error) {
	q := storage.ProfileQuery{Uniquenick: uniquenick, PartnerCode: partnerCode, Limit: 1}
	if namespaceID >= 0 {
		q.NamespaceIDs = []int{namespaceID}
	}
	if uniquenick == "" {
		return storage.User{}, storage.Profile{}, ErrUniquenickInvalid
	}
	ps, err := s.FindProfiles(ctx, q)
	if err != nil {
		return storage.User{}, storage.Profile{}, err
	}
	if len(ps) == 0 {
		return storage.User{}, storage.Profile{}, ErrUniquenickInvalid
	}
	u, err := s.User(ctx, ps[0].UserID)
	return u, ps[0], err
}

// AuthUniquenick checks a password for a uniquenick; namespaceID -1 and
// partnerCode storage.AnyPartner match any. Errors: ErrUniquenickInvalid,
// ErrInvalidCredentials.
func (s *Service) AuthUniquenick(ctx context.Context, uniquenick string, namespaceID, partnerCode int, password string) (storage.User, storage.Profile, error) {
	u, p, err := s.uniquenick(ctx, uniquenick, namespaceID, partnerCode)
	if err != nil {
		return storage.User{}, storage.Profile{}, err
	}
	if !PasswordMatches(u, password) {
		return storage.User{}, storage.Profile{}, ErrInvalidCredentials
	}
	s.rememberPassword(ctx, u, password)
	return u, p, nil
}

// AuthProfile checks a password for a profile ID.
func (s *Service) AuthProfile(ctx context.Context, profileID int64, password string) (storage.User, storage.Profile, error) {
	u, p, err := s.ProfileWithUser(ctx, profileID)
	if err != nil {
		return storage.User{}, storage.Profile{}, err
	}
	if !PasswordMatches(u, password) {
		return storage.User{}, storage.Profile{}, ErrInvalidCredentials
	}
	s.rememberPassword(ctx, u, password)
	return u, p, nil
}

// Challenge is a GP login's challenges and the client's proof.
type Challenge struct {
	Server, Client, Response string
}

// GPLogin is a successful GP login: the server's proof and a new session.
type GPLogin struct {
	User    storage.User
	Profile storage.Profile
	Proof   string
	Session Session
}

// finish checks the client's proof and builds the reply proof and session
// (upstream Presence AuthController.GetPasswordProof).
func (s *Service) finish(u storage.User, p storage.Profile, pwMD5, user string, c Challenge, app string) (GPLogin, error) {
	if gp.Proof(pwMD5, user, c.Client, c.Server) != c.Response {
		return GPLogin{}, ErrInvalidCredentials
	}
	return GPLogin{User: u, Profile: p, Proof: gp.Proof(pwMD5, user, c.Server, c.Client),
		Session: s.NewSession(u.ID, p.ID, app, 0)}, nil
}

// ProofNickEmail is GP's nick@email login. Errors: ErrNoSuchUser,
// ErrNickInvalid, ErrInvalidCredentials.
func (s *Service) ProofNickEmail(ctx context.Context, l NickEmail, c Challenge, app string) (GPLogin, error) {
	u, p, err := s.nickEmail(ctx, l)
	if err != nil {
		return GPLogin{}, err
	}
	return s.finish(u, p, u.PasswordMD5, gp.NickEmailUser(u.PartnerCode, p.Nick, u.Email), c, app)
}

// ProofUniquenick is GP's uniquenick login (any partner). Errors:
// ErrUniquenickInvalid, ErrInvalidCredentials.
func (s *Service) ProofUniquenick(ctx context.Context, uniquenick string, namespaceID int, c Challenge, app string) (GPLogin, error) {
	u, p, err := s.uniquenick(ctx, uniquenick, namespaceID, storage.AnyPartner)
	if err != nil {
		return GPLogin{}, err
	}
	return s.finish(u, p, u.PasswordMD5, gp.UniquenickUser(u.PartnerCode, p.Uniquenick), c, app)
}

// ProofLoginTicket is GP's login with a session key (\lt\); the ticket is
// both the password and the user part. Error: ErrInvalidCredentials.
func (s *Service) ProofLoginTicket(ctx context.Context, ticket string, c Challenge, app string) (GPLogin, error) {
	u, p, _, err := s.LookupSession(ctx, ticket)
	if errors.Is(err, ErrNoSuchUser) {
		err = ErrInvalidCredentials
	}
	if err != nil {
		return GPLogin{}, err
	}
	return s.finish(u, p, gp.MD5Hex(ticket), ticket, c, app)
}

// ProofPreAuth is GP's login with a partner pre-auth token: the password is
// the token's signature (the partner challenge the game holds), the user part
// the token. Errors: ErrInvalidCredentials, ErrNoSuchUser.
func (s *Service) ProofPreAuth(ctx context.Context, token string, c Challenge, app string) (GPLogin, error) {
	u, p, sig, err := s.preAuth(ctx, token)
	if err != nil {
		return GPLogin{}, err
	}
	return s.finish(u, p, gp.MD5Hex(sig), token, c, app)
}

// claims are a pre-auth token's fields; values are strings as upstream's
// Dictionary<string, string>.
type claims map[string]string

// GenAuthTicket issues a pre-auth token for a profile and its challenge (the
// token's signature), valid for TicketTTL plus extra (upstream
// GenAuthTicket). The token is base64 JSON as upstream's.
func (s *Service) GenAuthTicket(ctx context.Context, profileID int64, extra time.Duration) (token, challenge string, err error) {
	p, err := s.Profile(ctx, profileID)
	if err != nil {
		return "", "", err
	}
	expires := s.opts.Now().Add(s.opts.TicketTTL + extra).Unix()
	raw := `{"profileId":"` + strconv.FormatInt(p.ID, 10) + `","userId":"` + strconv.FormatInt(p.UserID, 10) +
		`","expiresAt":"` + strconv.FormatInt(expires, 10) + `"}`
	return base64.StdEncoding.EncodeToString([]byte(raw)), base64.StdEncoding.EncodeToString(s.signer.Sign([]byte(raw))), nil
}

// decodeToken returns a token's claims and true signature.
func (s *Service) decodeToken(token string) (claims, string, error) {
	raw, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		return nil, "", ErrInvalidCredentials
	}
	var c claims
	if json.Unmarshal(raw, &c) != nil {
		return nil, "", ErrInvalidCredentials
	}
	return c, base64.StdEncoding.EncodeToString(s.signer.Sign(raw)), nil
}

// preAuth validates a token's expiry and resolves its profile and user.
func (s *Service) preAuth(ctx context.Context, token string) (storage.User, storage.Profile, string, error) {
	c, sig, err := s.decodeToken(token)
	if err != nil {
		return storage.User{}, storage.Profile{}, "", err
	}
	if v, ok := c["expiresAt"]; ok {
		at, err := strconv.ParseInt(v, 10, 64)
		if err != nil || !s.opts.Now().Before(time.Unix(at, 0)) {
			return storage.User{}, storage.Profile{}, "", ErrInvalidCredentials
		}
	}
	pid, _ := strconv.ParseInt(c["profileId"], 10, 64)
	p, err := s.Profile(ctx, pid)
	if err != nil {
		return storage.User{}, storage.Profile{}, "", err
	}
	uid := p.UserID
	if v, ok := c["userId"]; ok {
		uid, _ = strconv.ParseInt(v, 10, 64)
	}
	u, err := s.User(ctx, uid)
	return u, p, sig, err
}

// TestPreAuth checks a token against its challenge and opens a session that
// ends when the token does (upstream /v1/Auth/TestPreAuth).
func (s *Service) TestPreAuth(ctx context.Context, token, challenge, app string) (storage.User, storage.Profile, Session, error) {
	u, p, sig, err := s.preAuth(ctx, token)
	if err != nil {
		return storage.User{}, storage.Profile{}, Session{}, err
	}
	if sig != challenge {
		return storage.User{}, storage.Profile{}, Session{}, ErrInvalidCredentials
	}
	c, _, _ := s.decodeToken(token)
	ttl := s.opts.SessionTTL
	if at, err := strconv.ParseInt(c["expiresAt"], 10, 64); err == nil {
		ttl = time.Unix(at, 0).Sub(s.opts.Now())
	}
	return u, p, s.NewSession(u.ID, p.ID, app, ttl), nil
}

// PersistPreAuth is gstats' \authp\ with an authtoken: the response is
// MD5(signature + PersistChallenge(sesskey)) (upstream Persist PreAuth).
func (s *Service) PersistPreAuth(ctx context.Context, token string, sesskey int32, response string) (storage.User, storage.Profile, error) {
	return s.PersistPreAuthChallenge(ctx, token, gp.PersistChallenge(sesskey), response)
}

// PersistPreAuthChallenge is PersistPreAuth given the challenge string.
func (s *Service) PersistPreAuthChallenge(ctx context.Context, token, challenge, response string) (storage.User, storage.Profile, error) {
	u, p, sig, err := s.preAuth(ctx, token)
	if err != nil {
		return storage.User{}, storage.Profile{}, err
	}
	if gp.MD5Hex(sig+challenge) != strings.ToLower(response) {
		return storage.User{}, storage.Profile{}, ErrInvalidCredentials
	}
	return u, p, nil
}

// PersistProfileAuth is gstats' \authp\ with a profile ID: the response is
// MD5(password + PersistChallenge(sesskey)) (docs/services/accounts.md#passwords).
func (s *Service) PersistProfileAuth(ctx context.Context, profileID int64, sesskey int32, response string) (storage.User, storage.Profile, error) {
	return s.PersistProfileAuthChallenge(ctx, profileID, gp.PersistChallenge(sesskey), response)
}

// PersistProfileAuthChallenge is PersistProfileAuth given the challenge string.
func (s *Service) PersistProfileAuthChallenge(ctx context.Context, profileID int64, challenge, response string) (storage.User, storage.Profile, error) {
	u, p, err := s.ProfileWithUser(ctx, profileID)
	if err != nil {
		return storage.User{}, storage.Profile{}, err
	}
	response = strings.ToLower(response)
	if pw, ok := s.password(u); ok && gp.MD5Hex(pw+challenge) == response {
		return u, p, nil
	}
	// Without the stored password, accept a proof made from its MD5.
	if gp.MD5Hex(u.PasswordMD5+challenge) != response {
		return storage.User{}, storage.Profile{}, ErrInvalidCredentials
	}
	return u, p, nil
}

package fesl

import (
	"context"
	"errors"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// EA accounts: partner code 20, a hidden account profile in namespace 1 and
// personas in namespace 2 (upstream FESLPeer.h, OS_EA_PARTNER_CODE).
const (
	PartnerCode      = 20
	AccountNamespace = 1
	PersonaNamespace = 2
)

// User is an account's user record.
type User struct {
	ID    int64
	Email string
}

// Profile is an account profile or a persona.
type Profile struct {
	ID, UserID  int64
	Nick        string
	UniqueNick  string
	NamespaceID int
	CountryCode string
	ZipCode     int
	// Sex is 0 for male (GetAccount sends M), anything else F.
	Sex                             int
	BirthDay, BirthMonth, BirthYear int
}

// Login is a successful password check.
type Login struct {
	User    User
	Profile Profile
	// SessionKey is the lkey sent to the client (upstream: 24 hex digits;
	// BF2142 accepts at most 26 characters).
	SessionKey string
}

// LoginRequest selects the profile by UniqueNick (Login) or the user by
// Email (NuLogin), within PartnerCode and NamespaceID.
type LoginRequest struct {
	UniqueNick  string
	Email       string
	Password    string
	PartnerCode int
	NamespaceID int
	// App is "FESL", recorded with the session as upstream's X-OpenSpy-App.
	App string
}

// Registration is AddAccount: a user and its account profile.
type Registration struct {
	Email, Password string
	PartnerCode     int
	Profile         Profile
}

// Accounts is what the service needs from the accounts service; the
// required behavior of each method is in docs/services/fesl.md.
type Accounts interface {
	Login(ctx context.Context, req LoginRequest) (Login, error)
	Register(ctx context.Context, r Registration) (User, Profile, error)
	Profiles(ctx context.Context, userID int64, partnerCode, namespaceID int) ([]Profile, error)
	CreateProfile(ctx context.Context, userID int64, namespaceID int, nick, uniqueNick string) (Profile, error)
	DeleteProfile(ctx context.Context, profileID int64) error
	UpdateEmail(ctx context.Context, userID int64, email string) error
	UpdateCountry(ctx context.Context, profileID int64, countryCode string) error
	// AuthTicket makes a GameSpy pre-authentication ticket and its challenge.
	AuthTicket(ctx context.Context, profileID int64) (ticket, challenge string, err error)
}

// Errors an Accounts implementation returns (wrapped is fine); any other
// error is a backend failure (FESL error 99).
var (
	ErrNoSuchUser          = errors.New("fesl: no such user")
	ErrInvalidCredentials  = errors.New("fesl: invalid credentials")
	ErrAccountBanned       = errors.New("fesl: account banned")
	ErrAccountDisabled     = errors.New("fesl: account disabled")
	ErrUserExists          = errors.New("fesl: user exists")
	ErrUniqueNickInUse     = errors.New("fesl: unique nick in use")
	ErrUniqueNickInvalid   = errors.New("fesl: unique nick invalid")
	ErrNickInUse           = errors.New("fesl: nick in use")
	ErrNickInvalid         = errors.New("fesl: nick invalid")
	ErrEmailInUse          = errors.New("fesl: email in use")
	ErrEmailInvalid        = errors.New("fesl: email invalid")
	ErrCannotDeleteProfile = errors.New("fesl: cannot delete the last profile")
)

// Store is the fesl storage domain's part this service reads.
type Store interface {
	FESLGameFeatures(ctx context.Context, userID int64, gameID int) ([]storage.FESLGameFeature, error)
	FESLInventory(ctx context.Context, q storage.FESLInventoryQuery) ([]storage.FESLInventoryItem, error)
}

// Deps are the service's collaborators. Store may be nil (built-in
// entitlements only).
type Deps struct {
	Accounts Accounts
	Store    Store
}

// Feature is an entitled game feature sent at login.
type Feature struct {
	ID     int
	Status int
	// ExpiresAt nil sends an empty date; ExpirationDays nil sends -1.
	ExpiresAt      *time.Time
	ExpirationDays *int
	Message        string
}

// Item is an object inventory entitlement in one domain partition.
type Item struct {
	Domain, Subdomain, Partition string
	ObjectID                     string
	EditionNo                    int
	DateEntitled                 time.Time
	EntitleID                    int64
	UseCount                     int
}

// Country is one entry of upstream's country table (GetCountryList, GetAccount).
type Country struct {
	Code, Name string
	Region     int
}

package storage

import (
	"context"
	"strings"
	"time"
)

// Accounts is users, profiles, buddy and block lists, pending buddy requests
// and offline buddy messages (OpenSpy's GameTracker database). Its tables are
// created by migrations/0001_accounts.sql. Account rules (validity, register
// semantics) live in internal/service/accounts; the stores enforce only the
// uniqueness constraints and soft deletes. docs/services/accounts.md.
type Accounts interface {
	// CreateUser inserts u, keeping u.ID when it is set (imports), and
	// returns it with its ID. ErrConflict: email and partner code in use.
	CreateUser(ctx context.Context, u User) (User, error)
	// UserByID returns a user that is not deleted, or ErrNotFound.
	UserByID(ctx context.Context, id int64) (User, error)
	// UserByEmail finds a user by email (any case); partnerCode AnyPartner
	// matches every partner, lowest ID first.
	UserByEmail(ctx context.Context, email string, partnerCode int) (User, error)
	// UpdateUser stores u's mutable fields (email, publicmask, hardware
	// fields, email_verified, and password_md5 when not empty).
	UpdateUser(ctx context.Context, u User) error
	// SetUserPasswordEnc stores the encrypted password (nil clears it).
	SetUserPasswordEnc(ctx context.Context, id int64, enc []byte) error
	// DeleteUser soft-deletes a user and its profiles.
	DeleteUser(ctx context.Context, id int64) error

	// CreateProfile inserts p, keeping p.ID when set. The partner code is
	// copied from the user. ErrNotFound: no such user; ErrConflict: the
	// uniquenick is in use in the namespace.
	CreateProfile(ctx context.Context, p Profile) (Profile, error)
	// ProfileByID returns a profile that is not deleted and whose user is
	// not deleted, or ErrNotFound.
	ProfileByID(ctx context.Context, id int64) (Profile, error)
	// FindProfiles lists matching profiles by ID; ErrInvalid without a
	// user, nick or uniquenick to narrow it.
	FindProfiles(ctx context.Context, q ProfileQuery) ([]Profile, error)
	// UpdateProfile stores p's mutable fields; ErrConflict as CreateProfile.
	UpdateProfile(ctx context.Context, p Profile) error
	// DeleteProfile soft-deletes a profile.
	DeleteProfile(ctx context.Context, id int64) error

	// AddBuddy puts to on from's buddy list (from sees to's status).
	AddBuddy(ctx context.Context, from, to int64) error
	// RemoveBuddy reports whether the entry existed.
	RemoveBuddy(ctx context.Context, from, to int64) (bool, error)
	// Buddies lists the profiles on from's list; BuddiesOf the profiles
	// whose lists hold to. Deleted profiles are left out.
	Buddies(ctx context.Context, from int64) ([]int64, error)
	BuddiesOf(ctx context.Context, to int64) ([]int64, error)
	AddBlock(ctx context.Context, from, to int64) error
	RemoveBlock(ctx context.Context, from, to int64) (bool, error)
	// Blocks lists the profiles from blocks; BlockedBy those that block to.
	Blocks(ctx context.Context, from int64) ([]int64, error)
	BlockedBy(ctx context.Context, to int64) ([]int64, error)

	// AddBuddyRequest stores or refreshes a pending request.
	AddBuddyRequest(ctx context.Context, r BuddyRequest) error
	// TakeBuddyRequest deletes a pending request created at or after
	// since and reports whether it existed.
	TakeBuddyRequest(ctx context.Context, from, to int64, since time.Time) (bool, error)
	// BuddyRequests lists the requests to a profile created at or after
	// since, oldest first.
	BuddyRequests(ctx context.Context, to int64, since time.Time) ([]BuddyRequest, error)
	// PruneBuddyRequests deletes requests created before t.
	PruneBuddyRequests(ctx context.Context, before time.Time) (int64, error)

	// AddOfflineMessage stores m unless its recipient already has limit
	// pending messages; it reports whether m was stored.
	AddOfflineMessage(ctx context.Context, m OfflineMessage, limit int) (bool, error)
	// TakeOfflineMessages returns and deletes a profile's pending messages,
	// oldest first.
	TakeOfflineMessages(ctx context.Context, to int64) ([]OfflineMessage, error)

	// AnyUsers reports whether a user exists, deleted users included.
	AnyUsers(ctx context.Context) (bool, error)
	// ImportUser inserts u with its ID, Deleted and CreatedAt (zero: now); false
	// when the ID exists. ErrConflict: a live user has the email and partner.
	ImportUser(ctx context.Context, u User) (bool, error)
	// ImportProfile inserts p with its ID, Admin, Deleted and CreatedAt, for any
	// user (ErrNotFound: none); false when the ID exists. ErrConflict as Create.
	ImportProfile(ctx context.Context, p Profile) (bool, error)
}

// AnyPartner matches every partner code in lookups.
const AnyPartner = -1

// User is one account: an email address per partner code.
type User struct {
	ID int64
	// Email is stored lowercase.
	Email string
	// PasswordMD5 is the lowercase hex MD5 of the password. Never log it.
	PasswordMD5 string
	// PasswordEnc is the password encrypted with the server's key, or nil
	// when it has not been seen yet. Never log it.
	PasswordEnc     []byte
	PartnerCode     int
	PublicMask      int
	VideoCard1RAM   int
	VideoCard2RAM   int
	CPUSpeed        int
	CPUBrandID      int
	ConnectionID    int
	ConnectionSpeed int
	HasNetwork      bool
	EmailVerified   bool
	Deleted         bool
	CreatedAt       time.Time
}

// Date is a calendar date; the zero value is "not set".
type Date struct{ Year, Month, Day int }

// Valid reports a real calendar date.
func (d Date) Valid() bool {
	if d.Year < 1 || d.Year > 9999 || d.Month < 1 || d.Month > 12 || d.Day < 1 {
		return false
	}
	t := time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC)
	return t.Day() == d.Day
}

// Profile is one nick of a user, in a namespace.
type Profile struct {
	ID     int64
	UserID int64
	// PartnerCode is the user's, copied on insert (partner codes never
	// change); it scopes uniquenicks.
	PartnerCode int
	Nick        string
	// Uniquenick is empty in namespace 0, which has no unique nicks.
	Uniquenick  string
	NamespaceID int
	Firstname   string
	Lastname    string
	Homepage    string
	ICQUIN      int
	Zipcode     int
	Sex         int
	Pic         int
	Ooc         int
	Ind         int
	Inc         int
	I1          int
	O1          int
	Mar         int
	Chc         int
	Conn        int
	// Birthday is stored only when Valid.
	Birthday         Date
	Lon, Lat         float64
	AIMName          string
	CountryCode      string
	VideoCard1String string
	VideoCard2String string
	OSString         string
	Admin            bool
	Deleted          bool
	CreatedAt        time.Time
}

// ProfileQuery selects profiles. Text fields match exactly, ignoring case;
// zero values match everything.
type ProfileQuery struct {
	UserID     int64
	Nick       string
	Uniquenick string
	// UniquenickContains matches unique nicks containing it, ignoring case;
	// with Limit set, an empty one lists every profile with a unique nick.
	UniquenickContains string
	SearchUniquenicks  bool
	NamespaceIDs       []int
	// PartnerCode is AnyPartner or a partner code to match.
	PartnerCode int
	// Limit caps the result (0: no cap).
	Limit int
}

func (q ProfileQuery) narrow() bool {
	return q.UserID != 0 || q.Nick != "" || q.Uniquenick != "" || q.SearchUniquenicks && q.Limit > 0
}

// BuddyRequest is From asking to put To on From's list; To authorizes it.
type BuddyRequest struct {
	From, To  int64
	Reason    string
	CreatedAt time.Time
}

// OfflineMessage is a buddy message kept for a recipient who was offline.
type OfflineMessage struct {
	ID       int64
	From, To int64
	// Type is the GP buddy message type (1 message, 5 UTM).
	Type      int
	Message   string
	CreatedAt time.Time
}

// foldName is the case-insensitive key for emails, nicks and uniquenicks.
func foldName(s string) string { return strings.ToLower(s) }

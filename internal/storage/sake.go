package storage

import (
	"context"
	"encoding/json"
	"time"
)

// Sake is web services storage: SAKE, ATLAS competition, stats pages and
// leaderboards, Arcade content (migrations/0006_sake.sql, docs/services/web.md).
type Sake interface {
	// SakeCreateRecord stores a record and returns its ID, numbered from 1
	// per (game, table); the table exists from then on.
	SakeCreateRecord(ctx context.Context, gameID int, table string, ownerID int64, fields map[string]SakeField) (int64, error)
	// SakeUpdateRecord merges fields into the owner's record (ErrNotFound
	// when the record is missing or owned by someone else).
	SakeUpdateRecord(ctx context.Context, gameID int, table string, recordID, ownerID int64, fields map[string]SakeField) error
	// SakeDeleteRecord deletes the owner's record and its ratings
	// (ErrNotFound when missing or owned by someone else).
	SakeDeleteRecord(ctx context.Context, gameID int, table string, recordID, ownerID int64) error
	// SakeTableExists reports whether a record was ever created in the table.
	SakeTableExists(ctx context.Context, gameID int, table string) (bool, error)
	// SakeRecords returns the table's records matching q, by record ID.
	SakeRecords(ctx context.Context, q SakeRecordQuery) ([]SakeRecord, error)
	// SakeRateRecord sets rater's rating of a record and returns the record
	// with its new rating totals (ErrNotFound when the record is missing).
	SakeRateRecord(ctx context.Context, gameID int, table string, recordID, raterID int64, rating int) (SakeRecord, error)
	// SakePutFile stores a file by (game, owner, name), replacing the data of
	// an existing one and keeping its ID; IDs are numbered from 1 per game.
	SakePutFile(ctx context.Context, gameID int, ownerID int64, name string, data []byte) (int64, error)
	// SakeFile returns a file of owner (ErrNotFound).
	SakeFile(ctx context.Context, gameID int, ownerID, fileID int64) (SakeFile, error)

	// CompetitionCreateSession stores a new session (ErrConflict on a reused ID).
	CompetitionCreateSession(ctx context.Context, s CompetitionSession) error
	// CompetitionSetIntention upserts the (game, profile, session) intention
	// and returns its connection ID: the existing one, or newCCID.
	CompetitionSetIntention(ctx context.Context, csid string, gameID int, profileID int64, authoritative int, newCCID string) (string, error)
	// CompetitionSubmitReport appends a report to its session (ErrNotFound
	// when the session does not exist).
	CompetitionSubmitReport(ctx context.Context, r CompetitionReport) error
	// CompetitionSession returns a session (ErrNotFound).
	CompetitionSession(ctx context.Context, csid string) (CompetitionSession, error)
	// CompetitionReports returns a session's reports in submission order.
	CompetitionReports(ctx context.Context, csid string) ([]CompetitionReport, error)

	// PlayerProgress returns one page (ErrNotFound).
	PlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string) (PlayerProgressPage, error)
	// PlayerProgressPages returns a game's pages with pageKey (every page
	// when pageKey is empty), by profile ID.
	PlayerProgressPages(ctx context.Context, gameID int, pageKey string) ([]PlayerProgressPage, error)
	// PutPlayerProgress creates or replaces a page.
	PutPlayerProgress(ctx context.Context, p PlayerProgressPage) error
	// UpdatePlayerProgress replaces a page with update's result atomically;
	// old is nil for a missing page and a nil result leaves it unchanged.
	UpdatePlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string, update func(old json.RawMessage) (json.RawMessage, error)) error
	// Leaderboard returns one leaderboard document (ErrNotFound).
	Leaderboard(ctx context.Context, gameID int, baseKey string) (Leaderboard, error)
	// PutLeaderboard creates or replaces a leaderboard document.
	PutLeaderboard(ctx context.Context, l Leaderboard) error

	// GSACatalog returns the Arcade software catalog.
	GSACatalog(ctx context.Context) (GSACatalog, error)
	// GSAReplaceCatalog replaces the whole catalog (an import).
	GSAReplaceCatalog(ctx context.Context, c GSACatalog) error
	// GSAPutUserImage replaces a profile's portrait or chat icon picnum.
	GSAPutUserImage(ctx context.Context, img GSAUserImage) error
	// GSAUserImage returns the image data stored under a path (ErrNotFound).
	GSAUserImage(ctx context.Context, fakePath string, chatIcon bool) ([]byte, error)
	// GSAPutUserFile replaces a profile's file by name.
	GSAPutUserFile(ctx context.Context, f GSAUserFile) error
	// GSAUserFile returns the file data stored under a path (ErrNotFound).
	GSAUserFile(ctx context.Context, fakePath string) ([]byte, error)
}

// SakeField is one typed record value. Type is ascii, unicode, byte, short,
// int, float, boolean, datetime or binary; Value is canonical text.
type SakeField struct {
	Type  string `json:"type"`
	Value string `json:"value"`
	// Null marks a string or binary field sent without text.
	Null bool `json:"null,omitempty"`
}

// SakeRecord is one SAKE record with its rating totals.
type SakeRecord struct {
	GameID   int
	Table    string
	RecordID int64
	OwnerID  int64
	Fields   map[string]SakeField
	// NumRatings and AverageRating summarize every rating; MyRating is the
	// query's rater's rating (0 when none).
	NumRatings    int
	AverageRating float64
	MyRating      int
	Created       time.Time
	Updated       time.Time
}

// SakeRecordQuery selects records of one table; empty lists match all.
type SakeRecordQuery struct {
	GameID    int
	Table     string
	OwnerIDs  []int64
	RecordIDs []int64
	// RaterID fills SakeRecord.MyRating.
	RaterID int64
}

// SakeFile is an uploaded file.
type SakeFile struct {
	GameID  int
	FileID  int64
	OwnerID int64
	Name    string
	Data    []byte
	Created time.Time
	Updated time.Time
}

// CompetitionSession is an ATLAS session (csid).
type CompetitionSession struct {
	CSID       string
	GameID     int
	ProfileID  int64
	PlatformID *int
	Matchless  bool
	Created    time.Time
}

// CompetitionReport is a parsed ATLAS report as JSON.
type CompetitionReport struct {
	CSID          string
	CCID          string
	ProfileID     int64
	GameID        int
	Authoritative int
	Report        json.RawMessage
	Created       time.Time
}

// PlayerProgressPage is one stats page of a player: a JSON document whose
// key order is kept.
type PlayerProgressPage struct {
	GameID    int
	ProfileID int64
	PageKey   string
	Data      json.RawMessage
	Modified  time.Time
}

// Leaderboard is one leaderboard document of a game (BaseKey "" for games
// with a single document).
type Leaderboard struct {
	GameID   int
	BaseKey  string
	Data     json.RawMessage
	Modified time.Time
}

// GSACatalog is the GameSpy Arcade software catalog.
type GSACatalog struct {
	Services   []GSAService
	Files      []GSAFile
	Detections []GSADetection
	Visible    []GSAVisibility
}

// GSAService is a game the Arcade knows (its full.cfg keys).
type GSAService struct {
	ID       int
	Name     string
	Keys     string
	Modified time.Time
	Active   bool
}

// GSAFile is a file listed in a service's files.cfg.
type GSAFile struct {
	ID        int
	ServiceID int
	Name      string
	FSVID     int
	Num1      int
	Num2      int
	Modified  time.Time
	Active    bool
}

// GSADetection is a service's install detection keys.
type GSADetection struct {
	ID        int
	ServiceID int
	Keys      string
	Modified  time.Time
}

// GSAVisibility makes a service visible to an Arcade product.
type GSAVisibility struct {
	ServiceID int
	ProductID int
}

// GSAUserImage is a portrait (96x96) or chat icon (20x16).
type GSAUserImage struct {
	ProfileID int64
	PicNum    int
	ChatIcon  bool
	FakePath  string
	Data      []byte
}

// GSAUserFile is a file a profile stored through the Arcade.
type GSAUserFile struct {
	ProfileID int64
	Name      string
	FakePath  string
	Data      []byte
}

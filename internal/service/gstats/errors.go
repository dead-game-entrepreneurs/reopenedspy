package gstats

import (
	"errors"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// errorCode is a GP error code (upstream GPShared.h).
type errorCode int

const (
	errGeneral          errorCode = 0
	errParse            errorCode = 1
	errNotLoggedIn      errorCode = 2
	errBadSesskey       errorCode = 3
	errDatabase         errorCode = 4
	errConnectionClosed errorCode = 7
	errBadPassword      errorCode = 260
	errBadProfile       errorCode = 261
	errBadUniqueNick    errorCode = 265
	errBadCDKey         errorCode = 4353
)

// errorTable is upstream gp_error_data's text, trailing spaces included.
var errorTable = map[errorCode]string{
	errGeneral:          "There was an unknown error. ",
	errParse:            "Unexpected data was received from the server.",
	errNotLoggedIn:      "The request cannot be processed because user has not logged in. ",
	errBadSesskey:       "The request cannot be processed because of an invalid session key.",
	errDatabase:         "There was a database error.",
	errConnectionClosed: "The server has closed the connection.",
	errBadPassword:      "The password provided was incorrect.",
	errBadProfile:       "The profile provided was incorrect.",
	errBadUniqueNick:    "The uniquenick provided was incorrect.",
	errBadCDKey:         "The cdkey is invalid. ",
}

// errUnknownKey is a CD key hash the game does not know, or one that does
// not lead to the requested nick (web backend BadCdKeyException).
var errUnknownKey = errors.New("gstats: unknown cd key")

// errRateLimited is the access policy refusing another authentication.
var errRateLimited = errors.New("gstats: authentication rate limited")

// codeFor maps an authentication or lookup error to its \errmsg\ code, as
// upstream's m_nick_email_auth_cb and m_getpid_cb.
func codeFor(err error) errorCode {
	switch {
	case errors.Is(err, errUnknownKey):
		return errBadCDKey
	case errors.Is(err, ErrNoSuchProfile), errors.Is(err, storage.ErrNotFound):
		return errBadProfile
	case errors.Is(err, ErrBadCredentials):
		return errBadPassword
	case errors.Is(err, ErrBadUniqueNick):
		return errBadUniqueNick
	case errors.Is(err, errRateLimited):
		return errGeneral
	default:
		return errDatabase
	}
}

// reason is an error's short name for logs.
func reason(err error) string {
	switch codeFor(err) {
	case errBadCDKey:
		return "unknown cd key"
	case errBadProfile:
		return "no such profile"
	case errBadPassword:
		return "invalid credentials"
	case errBadUniqueNick:
		return "invalid uniquenick"
	case errGeneral:
		return "rate limited"
	default:
		return err.Error()
	}
}

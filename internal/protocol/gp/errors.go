package gp

import (
	"strconv"
	"strings"
)

// ErrorCode is a GPErrorCode (upstream SharedTasks GPShared.h).
type ErrorCode int

// Error codes; numbers and texts are upstream's.
const (
	ErrGeneral          ErrorCode = 0
	ErrParse            ErrorCode = 1
	ErrNotLoggedIn      ErrorCode = 2
	ErrBadSessKey       ErrorCode = 3
	ErrDatabase         ErrorCode = 4
	ErrNetwork          ErrorCode = 5
	ErrForcedDisconnect ErrorCode = 6
	ErrConnectionClosed ErrorCode = 7
	ErrUDPLayer         ErrorCode = 8

	ErrLogin                   ErrorCode = 0x100
	ErrLoginTimeout            ErrorCode = 0x101
	ErrLoginBadNick            ErrorCode = 0x102
	ErrLoginBadEmail           ErrorCode = 0x103
	ErrLoginBadPassword        ErrorCode = 0x104
	ErrLoginBadProfile         ErrorCode = 0x105
	ErrLoginProfileDeleted     ErrorCode = 0x106
	ErrLoginConnectionFailed   ErrorCode = 0x107
	ErrLoginServerAuthFailed   ErrorCode = 0x108
	ErrLoginBadUniquenick      ErrorCode = 0x109
	ErrLoginBadPreAuth         ErrorCode = 0x10A
	ErrLoginBadLoginTicket     ErrorCode = 0x10B
	ErrLoginExpiredLoginTicket ErrorCode = 0x10C

	ErrNewUser                  ErrorCode = 0x200
	ErrNewUserBadNick           ErrorCode = 0x201
	ErrNewUserBadPassword       ErrorCode = 0x202
	ErrNewUserUniquenickInvalid ErrorCode = 0x203
	ErrNewUserUniquenickInUse   ErrorCode = 0x204

	ErrUpdateUI         ErrorCode = 0x300
	ErrUpdateUIBadEmail ErrorCode = 0x301

	ErrNewProfile           ErrorCode = 0x400
	ErrNewProfileBadNick    ErrorCode = 0x401
	ErrNewProfileBadOldNick ErrorCode = 0x402

	ErrUpdatePro        ErrorCode = 0x500
	ErrUpdateProBadNick ErrorCode = 0x501

	ErrAddBuddy              ErrorCode = 0x600
	ErrAddBuddyBadFrom       ErrorCode = 0x601
	ErrAddBuddyBadNew        ErrorCode = 0x602
	ErrAddBuddyAlreadyBuddy  ErrorCode = 0x603
	ErrAddBuddyIsOnBlocklist ErrorCode = 0x604
	ErrAddBuddyIsBlocking    ErrorCode = 0x605

	ErrAuthAdd              ErrorCode = 0x700
	ErrAuthAddBadFrom       ErrorCode = 0x701
	ErrAuthAddBadSig        ErrorCode = 0x702
	ErrAuthAddIsOnBlocklist ErrorCode = 0x703
	ErrAuthAddIsBlocking    ErrorCode = 0x704

	ErrStatus ErrorCode = 0x800

	ErrBM                    ErrorCode = 0x900
	ErrBMNotBuddy            ErrorCode = 0x901
	ErrBMExtInfoNotSupported ErrorCode = 0x902
	ErrBMBuddyOffline        ErrorCode = 0x903

	ErrGetProfile           ErrorCode = 0xA00
	ErrGetProfileBadProfile ErrorCode = 0xA01

	ErrDelBuddy         ErrorCode = 0xB00
	ErrDelBuddyNotBuddy ErrorCode = 0xB01

	ErrDelProfile            ErrorCode = 0xC00
	ErrDelProfileLastProfile ErrorCode = 0xC01

	ErrSearch                 ErrorCode = 0xD00
	ErrSearchConnectionFailed ErrorCode = 0xD01
	ErrSearchTimedOut         ErrorCode = 0xD02

	ErrCheck            ErrorCode = 0xE00
	ErrCheckBadEmail    ErrorCode = 0xE01
	ErrCheckBadNick     ErrorCode = 0xE02
	ErrCheckBadPassword ErrorCode = 0xE03

	ErrRevoke         ErrorCode = 0xF00
	ErrRevokeNotBuddy ErrorCode = 0xF01

	ErrRegisterUniquenick             ErrorCode = 0x1000
	ErrRegisterUniquenickTaken        ErrorCode = 0x1001
	ErrRegisterUniquenickReserved     ErrorCode = 0x1002
	ErrRegisterUniquenickBadNamespace ErrorCode = 0x1003

	ErrRegisterCDKey             ErrorCode = 0x1100
	ErrRegisterCDKeyBadKey       ErrorCode = 0x1101
	ErrRegisterCDKeyAlreadySet   ErrorCode = 0x1102
	ErrRegisterCDKeyAlreadyTaken ErrorCode = 0x1103

	ErrAddBlock               ErrorCode = 0x1200
	ErrAddBlockAlreadyBlocked ErrorCode = 0x1201

	ErrRemoveBlock           ErrorCode = 0x1300
	ErrRemoveBlockNotBlocked ErrorCode = 0x1301
)

type errorInfo struct {
	msg   string
	fatal bool
}

// errorTable is upstream's gp_error_data, texts verbatim (trailing spaces
// and the swapped newprofile texts included).
var errorTable = map[ErrorCode]errorInfo{
	ErrGeneral:          {"There was an unknown error. ", true},
	ErrParse:            {"Unexpected data was received from the server.", true},
	ErrNotLoggedIn:      {"The request cannot be processed because user has not logged in. ", true},
	ErrBadSessKey:       {"The request cannot be processed because of an invalid session key.", true},
	ErrDatabase:         {"There was a database error.", true},
	ErrNetwork:          {"There was an error connecting a network socket.", true},
	ErrForcedDisconnect: {"This profile has been disconnected by another login.", true},
	ErrConnectionClosed: {"The server has closed the connection.", true},
	ErrUDPLayer:         {"There was a problem with the UDP layer.", true},

	ErrLogin:                   {"There was an error logging in to the GP backend.", true},
	ErrLoginTimeout:            {"The login attempt timed out.", true},
	ErrLoginBadNick:            {"The nickname provided was incorrect.", true},
	ErrLoginBadEmail:           {"The e-mail address provided was incorrect.", true},
	ErrLoginBadPassword:        {"The password provided was incorrect.", true},
	ErrLoginBadProfile:         {"The profile provided was incorrect.", true},
	ErrLoginProfileDeleted:     {"The profile has been deleted.", true},
	ErrLoginConnectionFailed:   {"The server has refused the connection.", true},
	ErrLoginServerAuthFailed:   {"The server could not be authenticated.", true},
	ErrLoginBadUniquenick:      {"The uniquenick provided was incorrect.", true},
	ErrLoginBadPreAuth:         {"There was an error validating the pre-authentication.", true},
	ErrLoginBadLoginTicket:     {"The login ticket was unable to be validated.", true},
	ErrLoginExpiredLoginTicket: {"The login ticket had expired and could not be used.", true},

	ErrNewUser:                  {"There was an error creating a new user.", true},
	ErrNewUserBadNick:           {"A profile with that nick already exists.", false},
	ErrNewUserBadPassword:       {"The password does not match the email address.", false},
	ErrNewUserUniquenickInvalid: {"The uniquenick is invalid.", false},
	ErrNewUserUniquenickInUse:   {"The uniquenick is already in use.", false},

	ErrUpdateUI:         {"There was an error updating the user information.", false},
	ErrUpdateUIBadEmail: {"A user with the email address provided already exists.", false},

	ErrNewProfile:           {"There was an error creating a new profile.", false},
	ErrNewProfileBadNick:    {"A profile with the nickname provided already exists.", false},
	ErrNewProfileBadOldNick: {"The nickname to be replaced does not exist.", false},

	ErrUpdatePro:        {"There was an error updating the profile information. ", false},
	ErrUpdateProBadNick: {"A user with the nickname provided already exists.", false},

	ErrAddBuddy:              {"There was an error adding a buddy. ", false},
	ErrAddBuddyBadFrom:       {"The profile requesting to add a buddy is invalid.", false},
	ErrAddBuddyBadNew:        {"The profile requested is invalid.", false},
	ErrAddBuddyAlreadyBuddy:  {"The profile requested is already a buddy.", false},
	ErrAddBuddyIsOnBlocklist: {"The profile requested is on the local profile's block list.", false},
	ErrAddBuddyIsBlocking:    {"Reserved for future use.", false},

	ErrAuthAdd:              {"There was an error authorizing an add buddy request.", false},
	ErrAuthAddBadFrom:       {"The profile being authorized is invalid. ", false},
	ErrAuthAddBadSig:        {"The signature for the authorization is invalid.", false},
	ErrAuthAddIsOnBlocklist: {"The profile requesting authorization is on a block list.", false},
	ErrAuthAddIsBlocking:    {"Reserved for future use.", false},

	ErrStatus: {"There was an error with the status string.", false},

	ErrBM:                    {"There was an error sending a buddy message.", false},
	ErrBMNotBuddy:            {"The profile the message was to be sent to is not a buddy.", false},
	ErrBMExtInfoNotSupported: {"The profile does not support extended info keys.", false},
	ErrBMBuddyOffline:        {"The buddy to send a message to is offline.", false},

	ErrGetProfile:           {"There was an error getting profile info. ", false},
	ErrGetProfileBadProfile: {"The profile info was requested on is invalid.", false},

	ErrDelBuddy:         {"There was an error deleting the buddy.", false},
	ErrDelBuddyNotBuddy: {"The buddy to be deleted is not a buddy. ", false},

	ErrDelProfile:            {"There was an error deleting the profile.", false},
	ErrDelProfileLastProfile: {"The last profile cannot be deleted.", false},

	ErrSearch:                 {"There was an error searching for a profile.", false},
	ErrSearchConnectionFailed: {"The search attempt failed to connect to the server.", false},
	ErrSearchTimedOut:         {"The search did not return in a timely fashion.", false},

	ErrCheck:            {"There was an error checking the user account.", false},
	ErrCheckBadEmail:    {"No account exists with the provided e-mail address.", false},
	ErrCheckBadNick:     {"No such profile exists for the provided e-mail address.", false},
	ErrCheckBadPassword: {"The password is incorrect.", false},

	ErrRevoke:         {"There was an error revoking the buddy.", false},
	ErrRevokeNotBuddy: {"You are not a buddy of the profile.", false},

	ErrRegisterUniquenick:             {"There was an error registering the uniquenick.", false},
	ErrRegisterUniquenickTaken:        {"The uniquenick is already taken.", false},
	ErrRegisterUniquenickReserved:     {"The uniquenick is reserved. ", false},
	ErrRegisterUniquenickBadNamespace: {"Tried to register a nick with no namespace set. ", false},

	ErrRegisterCDKey:             {"There was an error registering the cdkey.", false},
	ErrRegisterCDKeyBadKey:       {"The cdkey is invalid. ", false},
	ErrRegisterCDKeyAlreadySet:   {"The profile has already been registered with a different cdkey.", false},
	ErrRegisterCDKeyAlreadyTaken: {"The cdkey has already been registered to another profile. ", false},

	ErrAddBlock:               {"There was an error adding the player to the blocked list. ", false},
	ErrAddBlockAlreadyBlocked: {"The profile specified is already blocked.", false},

	ErrRemoveBlock:           {"There was an error removing the player from the blocked list. ", false},
	ErrRemoveBlockNotBlocked: {"The profile specified was not a member of the blocked list.", false},
}

// Fatal reports whether the server closes the connection after the error.
func (c ErrorCode) Fatal() bool { return errorTable[c].fatal }

// Known reports a code in the table.
func (c ErrorCode) Known() bool {
	_, ok := errorTable[c]
	return ok
}

// ErrorMessage is \error\\err\N[\fatal\]\errmsg\TEXT followed by extra
// (raw, for example \id\5), without \final\.
func ErrorMessage(c ErrorCode, extra string) string {
	info := errorTable[c]
	var b strings.Builder
	b.WriteString(`\error\\err\`)
	b.WriteString(strconv.Itoa(int(c)))
	if info.fatal {
		b.WriteString(`\fatal\`)
	}
	b.WriteString(`\errmsg\`)
	b.WriteString(info.msg)
	b.WriteString(extra)
	return b.String()
}

// ID is the \id\N suffix many replies carry.
func ID(id int) string { return `\id\` + strconv.Itoa(id) }

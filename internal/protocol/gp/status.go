package gp

import (
	"net/netip"
	"strconv"
	"strings"
)

// Buddy message types (\bm\ values, upstream GPShared.h).
const (
	BMMessage = 1
	BMRequest = 2
	BMAuth    = 4
	BMUTM     = 5
	BMRevoke  = 6
	BMStatus  = 100
	BMInvite  = 101
	BMPing    = 102
	BMPong    = 103
)

// Status values (GPEnum).
const (
	StatusOffline  = 0
	StatusOnline   = 1
	StatusPlaying  = 2
	StatusStaging  = 3
	StatusChatting = 4
	StatusAway     = 5
)

// Public mask bits (GP_MASK_*).
const (
	MaskHomepage    = 1
	MaskZipcode     = 2
	MaskCountryCode = 4
	MaskBirthday    = 8
	MaskSex         = 16
	MaskEmail       = 32
	MaskBuddyList   = 64
)

// UnsignedSignature is the placeholder MD5 (of nothing) upstream signs
// requests, authorizations, revokes and profiles with.
const UnsignedSignature = "d41d8cd98f00b204e9800998ecf8427e"

// Status is a profile's presence.
type Status struct {
	Status     int
	StatusText string
	Location   string
	// Addr is the address buddies see (upstream: the GP connection's).
	Addr       netip.AddrPort
	QuietFlags int
}

// OfflineStatus is upstream's gp_default_status.
var OfflineStatus = Status{Status: StatusOffline, StatusText: "Offline"}

// StatusText is the \msg\ of a \bm\100: |s|N[|ss|..][|ls|..][|ip|N|p|N][|qm|N].
// The IP is the address as a big-endian 32-bit number.
func StatusText(st Status) string {
	var b strings.Builder
	b.WriteString("|s|")
	b.WriteString(strconv.Itoa(st.Status))
	if st.StatusText != "" {
		b.WriteString("|ss|" + st.StatusText)
	}
	if st.Location != "" {
		b.WriteString("|ls|" + st.Location)
	}
	if a := st.Addr.Addr().Unmap(); a.Is4() && !a.IsUnspecified() {
		v := a.As4()
		ip := uint32(v[0])<<24 | uint32(v[1])<<16 | uint32(v[2])<<8 | uint32(v[3])
		b.WriteString("|ip|" + strconv.FormatUint(uint64(ip), 10))
		b.WriteString("|p|" + strconv.Itoa(int(st.Addr.Port())))
	}
	if st.QuietFlags != 0 {
		b.WriteString("|qm|" + strconv.Itoa(st.QuietFlags))
	}
	return b.String()
}

// BuddyMessage is \bm\TYPE\f\FROM[\date\UNIX]\msg\TEXT, without \final\.
func BuddyMessage(typ int, from int64, date int64, msg string) string {
	var b strings.Builder
	b.WriteString(`\bm\` + strconv.Itoa(typ) + `\f\` + strconv.FormatInt(from, 10))
	if date != 0 {
		b.WriteString(`\date\` + strconv.FormatInt(date, 10))
	}
	b.WriteString(`\msg\` + strings.ReplaceAll(msg, `\`, ""))
	return b.String()
}

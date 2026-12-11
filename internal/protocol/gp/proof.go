package gp

import (
	"crypto/md5"
	"encoding/hex"
	"strconv"
	"strings"
)

// proofSpaces is the 48-space filler in the proof (upstream PROOF_BIG_SPACE).
var proofSpaces = strings.Repeat(" ", 48)

// MD5Hex is the lowercase hex MD5 of s.
func MD5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Proof is the login proof over the password's hex MD5:
// MD5(pw + 48 spaces + user + first + second + pw). The client's proof puts
// its challenge first; the server's reply proof puts the server's first.
func Proof(passwordMD5, user, first, second string) string {
	return MD5Hex(passwordMD5 + proofSpaces + user + first + second + passwordMD5)
}

// NickEmailUser is the proof's user part for a nick@email login.
func NickEmailUser(partnerCode int, nick, email string) string {
	if partnerCode != 0 {
		return strconv.Itoa(partnerCode) + "@" + nick + "@" + email
	}
	return nick + "@" + email
}

// UniquenickUser is the proof's user part for a uniquenick login.
func UniquenickUser(partnerCode int, uniquenick string) string {
	if partnerCode != 0 {
		return strconv.Itoa(partnerCode) + "@" + uniquenick
	}
	return uniquenick
}

// PersistChallenge is gstats' gs_sesskey: the session key XOR 0x38f371e6 in
// hex, each character shifted by 17, 18, ... (upstream Persist AuthController).
func PersistChallenge(sesskey int32) string {
	s := strconv.FormatInt(int64(uint32(sesskey^0x38f371e6)), 16)
	for len(s) < 4 {
		s = "0" + s
	}
	b := []byte(s)
	for i := range b {
		b[i] += byte(17 + i)
	}
	return string(b)
}

// GPDate packs a birthday as GP sends it: day<<24 | month<<16 | year.
func GPDate(year, month, day int) int {
	return int(int32(uint32(day&0xff)<<24 | uint32(month&0xff)<<16 | uint32(year&0xffff)))
}

// ParseGPDate unpacks GPDate.
func ParseGPDate(v int) (year, month, day int) {
	u := uint32(v)
	return int(u & 0xffff), int(u >> 16 & 0xff), int(u >> 24 & 0xff)
}

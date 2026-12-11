// Package peerchat is GameSpy's IRC dialect: the CRYPT cipher, mask matching,
// line fields, name rules and key lists (docs/services/peerchat.md).
package peerchat

// ChallengeLen is the length of each CRYPT challenge.
const ChallengeLen = 16

// Cipher is one direction of the peerchat stream cipher, an RC4 variant
// (upstream server/gs_peerchat.cpp).
type Cipher struct {
	i, j  byte
	state [256]byte
}

// NewCipher keys a cipher with challenge (16 bytes are used; missing bytes
// are zero) and the game's secret key, which repeats and stops at a NUL.
func NewCipher(challenge, gameKey []byte) *Cipher {
	var key [ChallengeLen]byte
	k := 0
	for i := range key {
		if k >= len(gameKey) || gameKey[k] == 0 {
			k = 0
		}
		var kb, cb byte
		if k < len(gameKey) {
			kb = gameKey[k]
		}
		if i < len(challenge) {
			cb = challenge[i]
		}
		key[i] = cb ^ kb
		k++
	}
	c := &Cipher{}
	for i := range c.state {
		c.state[i] = byte(255 - i)
	}
	var t byte
	for i := range c.state {
		t += key[i%ChallengeLen] + c.state[i]
		c.state[t], c.state[i] = c.state[i], c.state[t]
	}
	return c
}

// Crypt encrypts or decrypts b in place, continuing the stream.
func (c *Cipher) Crypt(b []byte) {
	for n := range b {
		c.i++
		t := c.state[c.i]
		c.j += t
		c.state[c.i] = c.state[c.j]
		c.state[c.j] = t
		t += c.state[c.i]
		b[n] ^= c.state[t]
	}
}

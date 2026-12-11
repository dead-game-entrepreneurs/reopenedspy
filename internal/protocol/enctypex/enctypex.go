// Package enctypex is the SB version 2 stream encryption (GameSpy's
// GOACrypt, upstream serverbrowsing/server/sb_crypt.cpp) and the key setup
// a list response's header carries (V2Peer::setupCryptHeader).
package enctypex

// Header sizes (upstream CRYPTCHAL_LEN, SERVCHAL_LEN, LIST_CHALLENGE_LEN).
const (
	CryptChallengeLen  = 10
	ServerChallengeLen = 25
	ClientChallengeLen = 8
	// HeaderLen is the plaintext header before the first encrypted byte.
	HeaderLen = 2 + CryptChallengeLen + ServerChallengeLen
)

// QueryChallengeBit in the crypt challenge's second byte tells QR2 clients
// to use the query challenge (catalog.FlagQueryChallenge).
const QueryChallengeBit = 0x80

// Cipher is one direction's state. The zero value passes data unchanged,
// as upstream's zeroed state does before a game is known.
type Cipher struct {
	cards                                         [256]byte
	rotor, ratchet, avalanche, lastPlain, lastCip byte
}

func keyrand(c *Cipher, limit, mask uint, key []byte, rsum *byte, keypos *int) byte {
	if limit == 0 {
		return 0
	}
	retry := 0
	var u uint
	for {
		*rsum = c.cards[*rsum] + key[*keypos]
		*keypos++
		if *keypos >= len(key) {
			*keypos = 0
			*rsum += byte(len(key))
		}
		u = mask & uint(*rsum)
		retry++
		if retry > 11 {
			u %= limit
		}
		if u <= limit {
			return byte(u)
		}
	}
}

// Init keys the cipher (GOACryptInit); an empty key is the hash setup.
func (c *Cipher) Init(key []byte) {
	if len(key) < 1 {
		c.rotor, c.ratchet, c.avalanche, c.lastPlain, c.lastCip = 1, 3, 5, 7, 11
		for i := range c.cards {
			c.cards[i] = byte(255 - i)
		}
		return
	}
	for i := range c.cards {
		c.cards[i] = byte(i)
	}
	var rsum byte
	keypos := 0
	mask := uint(255)
	for i := uint(255); i > 0; i-- {
		toswap := keyrand(c, i, mask, key, &rsum, &keypos)
		c.cards[i], c.cards[toswap] = c.cards[toswap], c.cards[i]
		if i&(i-1) == 0 {
			mask >>= 1
		}
	}
	c.rotor = c.cards[1]
	c.ratchet = c.cards[3]
	c.avalanche = c.cards[5]
	c.lastPlain = c.cards[7]
	c.lastCip = c.cards[rsum]
}

func (c *Cipher) shuffle() byte {
	c.ratchet += c.cards[c.rotor]
	c.rotor++
	swap := c.cards[c.lastCip]
	c.cards[c.lastCip] = c.cards[c.ratchet]
	c.cards[c.ratchet] = c.cards[c.lastPlain]
	c.cards[c.lastPlain] = c.cards[c.rotor]
	c.cards[c.rotor] = swap
	c.avalanche += c.cards[swap]
	return c.cards[c.cards[c.avalanche]+c.cards[c.rotor]] ^
		c.cards[c.cards[c.cards[c.lastPlain]+c.cards[c.lastCip]+c.cards[c.ratchet]]]
}

// Encrypt encrypts b in place (GOAEncrypt).
func (c *Cipher) Encrypt(b []byte) {
	for i, p := range b {
		c.lastCip = p ^ c.shuffle()
		c.lastPlain = p
		b[i] = c.lastCip
	}
}

// Decrypt decrypts b in place (GOADecrypt), for clients and tests.
func (c *Cipher) Decrypt(b []byte) {
	for i, x := range b {
		c.lastPlain = x ^ c.shuffle()
		c.lastCip = x
		b[i] = c.lastPlain
	}
}

// ListKey derives the stream key from the client's 8-byte list challenge,
// the game's secret key and the server challenge sent in the header.
func ListKey(challenge [ClientChallengeLen]byte, secret string, servChal []byte) [ClientChallengeLen]byte {
	if secret == "" {
		return challenge
	}
	for i := range servChal {
		idx := (i * int(secret[i%len(secret)])) % ClientChallengeLen
		challenge[idx] ^= challenge[i%ClientChallengeLen] ^ servChal[i]
	}
	return challenge
}

// Header builds the plaintext header: each challenge after its length XOR
// 0xEC or 0xEA, the query challenge bit set or cleared.
func Header(cryptChal [CryptChallengeLen]byte, servChal [ServerChallengeLen]byte, queryChallenge bool) []byte {
	if queryChallenge {
		cryptChal[1] |= QueryChallengeBit
	} else {
		cryptChal[1] &^= QueryChallengeBit
	}
	out := make([]byte, 0, HeaderLen)
	out = append(out, CryptChallengeLen^0xEC)
	out = append(out, cryptChal[:]...)
	out = append(out, ServerChallengeLen^0xEA)
	return append(out, servChal[:]...)
}

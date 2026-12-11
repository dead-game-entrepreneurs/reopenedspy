package stats_test

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/bf2142/stats"
)

// decryptKeys are EACrypter.js getDecryptKeys().
var decryptKeys = []string{
	"E0D644FCDEB4CCA04D51F617D59084D8", "E80D268FB0860DB32B386F8736CE0F13", "5269DD42588B2B3C9BBE62341DF66094",
	"88256F390AE2F67EC3354908864802A0", "521EFD6782C79947C9D7BF76457D4BA8", "2D1CC6EFD0D964204B1026318CAAF4DE",
	"3F341051FDC5A2CF9BC94211C7BAD2EF", "903CF661C2F1B29E660CE0DE5C7390FE", "DAE3F5B652CD44FFA4FD52403A7F7020",
	"135C842E882EB149F63016BF9E822260", "AA56BB4CC300007844EFFF652C2C1223",
}

func gmul(a, b byte) byte {
	var p byte
	for b > 0 {
		if b&1 != 0 {
			p ^= a
		}
		hi := a & 0x80
		a <<= 1
		if hi != 0 {
			a ^= 0x1b
		}
		b >>= 1
	}
	return p
}

// tables computes the inverse S-box and the Td tables EACrypter.js embeds
// as getHashCode5..8 (read as little-endian words).
func tables() (inv [256]byte, td [4][256]uint32) {
	var sbox [256]byte
	p, q := byte(1), byte(1)
	for {
		hi := p & 0x80
		p ^= p << 1
		if hi != 0 {
			p ^= 0x1b
		}
		q ^= q << 1
		q ^= q << 2
		q ^= q << 4
		if q&0x80 != 0 {
			q ^= 0x09
		}
		x := q ^ (q<<1 | q>>7) ^ (q<<2 | q>>6) ^ (q<<3 | q>>5) ^ (q<<4 | q>>4)
		sbox[p] = x ^ 0x63
		if p == 1 {
			break
		}
	}
	sbox[0] = 0x63
	for i := range 256 {
		inv[sbox[i]] = byte(i)
	}
	for i := range 256 {
		s := inv[i]
		w := uint32(gmul(s, 14))<<24 | uint32(gmul(s, 9))<<16 | uint32(gmul(s, 13))<<8 | uint32(gmul(s, 11))
		for t := range 4 {
			td[t][i] = w>>(8*t) | w<<(32-8*t)
		}
	}
	return inv, td
}

// jsDecrypt is a direct port of EACrypter.prototype.DecryptBlock.
func jsDecrypt(block []byte) []byte {
	inv, td := tables()
	keys := make([][]byte, len(decryptKeys))
	for i, k := range decryptKeys {
		keys[i], _ = hex.DecodeString(k)
	}
	le := func(b []byte, off int) uint32 { return binary.LittleEndian.Uint32(b[off:]) }
	s := make([]byte, 16)
	for i := range 4 {
		binary.BigEndian.PutUint32(s[4*i:], binary.BigEndian.Uint32(block[4*i:])^le(keys[0], 4*i))
	}
	for r := 1; r < 10; r++ {
		k := keys[r]
		t := make([]byte, 16)
		binary.BigEndian.PutUint32(t[0:], td[0][s[0]]^td[1][s[13]]^td[2][s[10]]^td[3][s[7]]^le(k, 0))
		binary.BigEndian.PutUint32(t[4:], td[0][s[4]]^td[1][s[1]]^td[2][s[14]]^td[3][s[11]]^le(k, 4))
		binary.BigEndian.PutUint32(t[8:], td[0][s[8]]^td[1][s[5]]^td[2][s[2]]^td[3][s[15]]^le(k, 8))
		binary.BigEndian.PutUint32(t[12:], td[0][s[12]]^td[1][s[9]]^td[2][s[6]]^td[3][s[3]]^le(k, 12))
		s = t
	}
	k := keys[10]
	order := []int{0, 13, 10, 7, 4, 1, 14, 11, 8, 5, 2, 15, 12, 9, 6, 3}
	out := make([]byte, 16)
	for i := range 16 {
		out[i] = inv[s[order[i]]] ^ k[(i/4)*4+3-i%4]
	}
	return out
}

func TestDecryptMatchesEACrypter(t *testing.T) {
	inv, td := tables()
	require.Equal(t, byte(0x52), inv[0])
	require.Equal(t, uint32(0x51f4a750), td[0][0], "first word of getHashCode5 read little-endian")
	for range 64 {
		block := make([]byte, 16)
		rand.Read(block)
		got, err := stats.DecryptAuth(block)
		require.NoError(t, err)
		require.Equal(t, jsDecrypt(block), got)
	}
}

func TestAuthRoundTrip(t *testing.T) {
	block := make([]byte, 16)
	binary.LittleEndian.PutUint32(block[8:], 12345)
	auth := stats.EncryptAuth(block)
	require.NotContains(t, auth, "+")
	require.NotContains(t, auth, "/")
	dec, err := stats.DecryptAuth(stats.DecodeAuth(auth))
	require.NoError(t, err)
	require.EqualValues(t, 12345, stats.AuthProfileID(dec))
	_, err = stats.DecryptAuth(stats.DecodeAuth("abc"))
	require.ErrorIs(t, err, stats.ErrShortAuth)
}

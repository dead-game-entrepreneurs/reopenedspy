package gp_test

import (
	"bufio"
	"net/netip"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
)

// Known answers below were computed independently from upstream's formulas
// (Presence AuthController.GetProofString, gamespy.cpp gspassenc).
func TestProof(t *testing.T) {
	pw := gp.MD5Hex("secret1")
	require.Equal(t, "e52d98c459819a11775936d8dfbb7929", pw)
	require.Equal(t, "91080fa292f3110057d1618f7a64a1f1", gp.Proof(pw, "aria@aria@mail", "CLIENTCHAL", "SERVERCHAL"))
	require.Equal(t, "aria@aria@mail", gp.NickEmailUser(0, "aria", "aria@mail"))
	require.Equal(t, "10@aria@x", gp.NickEmailUser(10, "aria", "x"))
	require.Equal(t, "Aria", gp.UniquenickUser(0, "Aria"))
	require.Equal(t, "20@Aria", gp.UniquenickUser(20, "Aria"))
}

func TestPasswordEncoding(t *testing.T) {
	require.Equal(t, "ZZeXgE6v3Q__", gp.EncodePassword("secret1"))
	require.Equal(t, "secret1", gp.DecodePassword("ZZeXgE6v3Q__"))
	require.Equal(t, "qwerty12", gp.DecodePassword("Z4WRgF[i3Z4_"), "'[' is 62")
	require.Equal(t, "qwerty12", gp.DecodePassword("Z4WRgF+i3Z4="), "standard alphabet too")
	require.Equal(t, "trustno1", gp.DecodePassword(gp.EncodePassword("trustno1")))
	b := []byte("roundtrip")
	gp.PassEnc(b)
	gp.PassEnc(b)
	require.Equal(t, "roundtrip", string(b))
}

func TestPersistChallenge(t *testing.T) {
	require.Equal(t, "DJyGIG{~", gp.PersistChallenge(12345))
	require.Equal(t, "tICwM{H|", gp.PersistChallenge(-5))
}

func TestDates(t *testing.T) {
	v := gp.GPDate(1990, 7, 21)
	require.Equal(t, 21<<24|7<<16|1990, v)
	y, m, d := gp.ParseGPDate(v)
	require.Equal(t, []int{1990, 7, 21}, []int{y, m, d})
}

func TestInt(t *testing.T) {
	require.Equal(t, 0, gp.Int(""))
	require.Equal(t, 12, gp.Int("12abc"))
	require.Equal(t, -3, gp.Int(" -3"))
	require.Equal(t, 0, gp.Int("x1"))
}

func TestStatusText(t *testing.T) {
	st := gp.Status{Status: gp.StatusPlaying, StatusText: "In game", Location: "gamespy://198.51.100.7",
		Addr: netip.MustParseAddrPort("192.0.2.1:6500"), QuietFlags: 2}
	require.Equal(t, "|s|2|ss|In game|ls|gamespy://198.51.100.7|ip|3221225985|p|6500|qm|2", gp.StatusText(st))
	require.Equal(t, "|s|0|ss|Offline", gp.StatusText(gp.OfflineStatus))
	require.Equal(t, `\bm\100\f\7\msg\|s|0|ss|Offline`, gp.BuddyMessage(gp.BMStatus, 7, 0, gp.StatusText(gp.OfflineStatus)))
	require.Equal(t, `\bm\1\f\7\date\99\msg\hi`, gp.BuddyMessage(gp.BMMessage, 7, 99, `h\i`))
}

func TestErrorMessage(t *testing.T) {
	require.Equal(t, `\error\\err\260\fatal\\errmsg\The password provided was incorrect.\id\3`,
		gp.ErrorMessage(gp.ErrLoginBadPassword, gp.ID(3)))
	require.Equal(t, `\error\\err\1539\errmsg\The profile requested is already a buddy.`,
		gp.ErrorMessage(gp.ErrAddBuddyAlreadyBuddy, ""))
	require.True(t, gp.ErrParse.Fatal())
	require.False(t, gp.ErrBMNotBuddy.Fatal())
}

func TestReadMessage(t *testing.T) {
	r := bufio.NewReader(strings.NewReader(`\ka\\final\\login\\challenge\abc\id\1\final\partial`))
	m, err := gp.ReadMessage(r)
	require.NoError(t, err)
	require.Equal(t, "ka", m.Command())
	m, err = gp.ReadMessage(r)
	require.NoError(t, err)
	require.Equal(t, "login", m.Command())
	require.Equal(t, "abc", m.Value("challenge"))
	_, err = gp.ReadMessage(r)
	require.Error(t, err)
	_, err = gp.ReadMessage(bufio.NewReader(strings.NewReader(strings.Repeat("a", gp.MaxMessage+10))))
	require.ErrorIs(t, err, gp.ErrTooLong)
}

package cdkey_test

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gsxor"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/cdkey"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

const key = "SYNTH-KEY-0002"

// response is a client's 72-character CD key response: the key's MD5, eight
// random hex digits and a proof the server does not check.
func response(k string) string {
	return storage.CDKeyHash(k) + "0000beef" + strings.Repeat("a", 32)
}

func setup(t *testing.T, opts cdkey.Options) (net.Conn, *storage.Memory) {
	store := storage.NewMemory()
	rt := servicetest.Runtime(t, "cdkey", store)
	svc := cdkey.New(rt, cdkey.Deps{Store: store}, opts)
	server := servicetest.ServeUDP(t, rt, svc.Name(), svc.Handle)
	return servicetest.Dial(t, "udp", server.LocalAddr().String()), store
}

func exchange(t *testing.T, c net.Conn, msg string) string {
	_, err := c.Write(gsxor.Encode(msg, gsxor.GameSpy))
	require.NoError(t, err)
	buf := make([]byte, 2048)
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := c.Read(buf)
	require.NoError(t, err)
	gsxor.XOR(buf[:n], gsxor.GameSpy)
	return string(buf[:n])
}

func TestAuthAcceptsAnyKey(t *testing.T) {
	c, _ := setup(t, cdkey.Options{})
	got := exchange(t, c, `\auth\\pid\0\ch\abcdefgh\resp\`+response(key)+`\ip\3221225985\skey\77`)
	require.Equal(t, `\uok\\cd\`+storage.CDKeyHash(key)+`\skey\77`, got)
}

func TestIgnoredMessages(t *testing.T) {
	c, _ := setup(t, cdkey.Options{})
	for _, msg := range []string{`\ka\`, `\disc\\pid\0\cd\x\ip\1`, `\uon\\skey\1`, `\resp\\pid\0\skey\2`, `\nonsense\`} {
		_, err := c.Write(gsxor.Encode(msg, gsxor.GameSpy))
		require.NoError(t, err)
	}
	// The first reply is the auth's: nothing answered the others.
	got := exchange(t, c, `\auth\\pid\0\ch\x\resp\short\skey\-5`)
	require.Equal(t, `\uok\\cd\short\skey\-5`, got)
}

func TestEnforceRule(t *testing.T) {
	ctx := context.Background()
	c, store := setup(t, cdkey.Options{Enforce: true})
	other := "SYNTH-KEY-0003"
	got := exchange(t, c, `\auth\\pid\0\ch\x\resp\`+response(other)+`\skey\1`)
	require.True(t, strings.HasPrefix(got, `\uok\`), "games without a rule accept any key")

	require.NoError(t, store.SetCDKeyRule(ctx, 0, true))
	_, err := store.CreateCDKey(ctx, 0, key, false)
	require.NoError(t, err)
	got = exchange(t, c, `\auth\\pid\0\ch\x\resp\`+response(key)+`\skey\2`)
	require.Equal(t, `\uok\\cd\`+storage.CDKeyHash(key)+`\skey\2`, got)
	got = exchange(t, c, `\auth\\pid\0\ch\x\resp\`+response(other)+`\skey\3`)
	require.Equal(t, `\unok\\cd\`+storage.CDKeyHash(other)+`\skey\3\errmsg\`+cdkey.RejectMessage, got)
}

package sb_test

import (
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/enctype1"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/enctype2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gsmsalg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/sb"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

// dialV1 reads the \basic\\secure\ greeting and returns the challenge.
func dialV1(t *testing.T, addr string) (net.Conn, string) {
	t.Helper()
	conn := servicetest.Dial(t, "tcp", addr)
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	require.NoError(t, err)
	greeting := string(buf[:n])
	require.True(t, strings.HasPrefix(greeting, `\basic\\secure\`), greeting)
	chal := strings.TrimPrefix(greeting, `\basic\\secure\`)
	require.Len(t, chal, 6)
	return conn, chal
}

func readAll(t *testing.T, c net.Conn) []byte {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	b, err := io.ReadAll(c)
	require.NoError(t, err)
	return b
}

func login(enctype, validate string) string {
	return `\gamename\gmtest\gamever\1\location\0\enctype\` + enctype + `\validate\` + validate +
		`\final\\queryid\1.1\`
}

func v1Fixture(t *testing.T) *fixture {
	f := start(t, sb.Options{})
	f.add(t, 1, "192.0.2.50:6500", map[string]string{"hostname": "alpha", "numplayers": "2"}, false)
	f.add(t, 2, "192.0.2.51:7000", map[string]string{"hostname": "beta", "numplayers": "0", "mapname": "a\\b"}, false)
	return f
}

func TestV1CompressedList(t *testing.T) {
	f := v1Fixture(t)
	c, chal := dialV1(t, f.v1)
	_, err := c.Write([]byte(login("0", gsmsalg.Response(chal, secret, 0)) + `\list\cmp\gamename\gmtest\final\`))
	require.NoError(t, err)
	assert.Equal(t, "\xc0\x00\x02\x32\x19\x64\xc0\x00\x02\x33\x1b\x58"+`\final\`, string(readAll(t, c)))
}

func TestV1TextListWithFilterInSeparateWrites(t *testing.T) {
	f := v1Fixture(t)
	c, chal := dialV1(t, f.v1)
	_, err := c.Write([]byte(login("0", gsmsalg.Response(chal, secret, 0))))
	require.NoError(t, err)
	time.Sleep(50 * time.Millisecond)
	_, err = c.Write([]byte(`\list\\gamename\gmtest\where\numplayers>0\final\`))
	require.NoError(t, err)
	assert.Equal(t, `\ip\192.0.2.50:6500\final\`, string(readAll(t, c)))
}

func TestV1Info2(t *testing.T) {
	f := v1Fixture(t)
	c, chal := dialV1(t, f.v1)
	_, err := c.Write([]byte(login("0", gsmsalg.Response(chal, secret, 0)) + `\list\info2\gamename\gmtest\final\`))
	require.NoError(t, err)
	assert.Equal(t, `\fieldcount\5\ip\backend_id\hostname\numplayers\mapname`+
		`\192.0.2.50:6500\gmtest:1:\alpha\2\`+
		`\192.0.2.51:7000\gmtest:2:\beta\0\a.b\final\`, string(readAll(t, c)))
}

func TestV1Groups(t *testing.T) {
	f := v1Fixture(t)
	c, chal := dialV1(t, f.v1)
	_, err := c.Write([]byte(login("0", gsmsalg.Response(chal, secret, 0)) + `\list\groups\gamename\gmtest\final\`))
	require.NoError(t, err)
	got := string(readAll(t, c))
	assert.True(t, strings.HasPrefix(got,
		`\fieldcount\8\groupid\hostname\numplayers\maxwaiting\numwaiting\numservers\password\other`+
			`\1369\TestGroupRoom\\100\\0\\`+"\x01test\x014"+`\2\Newbies\\100\\0\\`+"\x01ranked\x012\x01test\x011"), got)
	assert.True(t, strings.HasSuffix(got, `\final\`))
}

func TestV1Enctype2(t *testing.T) {
	f := v1Fixture(t)
	c, chal := dialV1(t, f.v1)
	_, err := c.Write([]byte(login("2", gsmsalg.Response(chal, secret, 2)) + `\list\cmp\gamename\gmtest\final\`))
	require.NoError(t, err)
	got := readAll(t, c)
	require.Greater(t, len(got), 14)
	require.Equal(t, byte(13^0xEC), got[0])
	key := append([]byte(nil), got[1:14]...)
	for i := range len(secret) {
		key[i] ^= secret[i]
	}
	body := got[14:]
	enctype2.New(key).XOR(body)
	assert.Equal(t, "\xc0\x00\x02\x32\x19\x64\xc0\x00\x02\x33\x1b\x58"+`\final\`, string(body))
}

func TestV1Enctype1(t *testing.T) {
	f := v1Fixture(t)
	c, chal := dialV1(t, f.v1)
	_, err := c.Write([]byte(login("1", gsmsalg.Response(chal, secret, 1)) + `\list\\gamename\gmtest\final\`))
	require.NoError(t, err)
	got := readAll(t, c)
	plain, err := enctype1.Decode(chal, got)
	require.NoError(t, err)
	assert.Equal(t, `\ip\192.0.2.50:6500\ip\192.0.2.51:7000\final\`, string(plain))
}

func TestV1Errors(t *testing.T) {
	f := v1Fixture(t)
	c, _ := dialV1(t, f.v1)
	_, err := c.Write([]byte(login("0", "wrong")))
	require.NoError(t, err)
	assert.Equal(t, `\fatal\1\error\Validation error`, string(readAll(t, c)))

	c, _ = dialV1(t, f.v1)
	_, err = c.Write([]byte(`\list\cmp\gamename\gmtest\final\`))
	require.NoError(t, err)
	assert.Equal(t, `\fatal\1\error\No source gamename registered`, string(readAll(t, c)))

	c, _ = dialV1(t, f.v1)
	_, err = c.Write([]byte(`\gamename\nosuchgame\validate\x\final\`))
	require.NoError(t, err)
	assert.Equal(t, `\fatal\1\error\Invalid source gamename`, string(readAll(t, c)))
}

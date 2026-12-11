package search_test

import (
	"bufio"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gpwire "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/search"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

type env struct {
	t     *testing.T
	addr  string
	acc   *accounts.Service
	store *storage.Memory
}

func setup(t *testing.T) *env {
	store := storage.NewMemory()
	rt := servicetest.Runtime(t, "presence", store)
	acc, err := accounts.New(store, servicetest.Logger(), accounts.Options{})
	require.NoError(t, err)
	svc := search.New(rt, search.Deps{Accounts: acc, Lists: store}, search.Options{})
	return &env{t: t, addr: servicetest.ServeTCP(t, rt, svc), acc: acc, store: store}
}

func (e *env) register(email, nick, uniquenick string, ns int) storage.Profile {
	_, p, err := e.acc.Register(context.Background(), accounts.Registration{Email: email, Password: "secret1",
		Nick: nick, Uniquenick: uniquenick, NamespaceID: ns})
	require.NoError(e.t, err)
	return p
}

// ask sends one request and returns the reply without \final\; closed
// reports whether the server then closed the connection.
func (e *env) ask(req string) (reply string, closed bool) {
	e.t.Helper()
	c := servicetest.Dial(e.t, "tcp", e.addr)
	_, err := c.Write([]byte(req + `\final\`))
	require.NoError(e.t, err)
	r := bufio.NewReader(c)
	var b strings.Builder
	for !strings.HasSuffix(b.String(), `\final\`) {
		ch, err := r.ReadByte()
		require.NoError(e.t, err, b.String())
		b.WriteByte(ch)
	}
	c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	_, err = r.ReadByte()
	return strings.TrimSuffix(b.String(), `\final\`), err != nil && !isTimeout(err)
}

func isTimeout(err error) bool {
	type timeout interface{ Timeout() bool }
	t, ok := err.(timeout)
	return ok && t.Timeout()
}

func TestSearch(t *testing.T) {
	e := setup(t)
	a := e.register("aria@mail", "aria", "AriaU", 1)
	e.register("brom@mail", "aria", "", 2)
	reply, closed := e.ask(`\search\\sesskey\0\profileid\0\namespaceid\1\nick\ARIA\gamename\gmtest`)
	require.Equal(t, `\bsr\`+strconv.FormatInt(a.ID, 10)+`\nick\aria\firstname\\lastname\\email\[hidden]\uniquenick\AriaU\namespaceid\1\bsrdone\`, reply)
	require.True(t, closed)

	reply, _ = e.ask(`\search\\email\aria@mail\namespaceid\1`)
	require.Contains(t, reply, `\email\aria@mail\`, "searching by email shows it")
	reply, _ = e.ask(`\search\\nick\aria`)
	require.Equal(t, 2, strings.Count(reply, `\bsr\`))
	reply, _ = e.ask(`\search\\email\nobody@mail\nick\aria`)
	require.Equal(t, `\bsrdone\`, reply)
	reply, _ = e.ask(`\search\\firstname\x`)
	require.Equal(t, `\bsrdone\`, reply, "too wide")
	reply, _ = e.ask(`\searchunique\\uniquenick\ariau\namespaces\1,2`)
	require.Contains(t, reply, `\uniquenick\AriaU\`)
}

func TestValidCheckNicks(t *testing.T) {
	e := setup(t)
	a := e.register("aria@mail", "aria", "AriaU", 1)
	e.register("aria@mail", "second", "", 1)

	reply, closed := e.ask(`\valid\\email\ARIA@mail\partnerid\0\gamename\gmtest`)
	require.Equal(t, `\vr\1`, reply)
	require.True(t, closed)
	reply, _ = e.ask(`\valid\\email\nobody@mail`)
	require.Equal(t, `\vr\0`, reply)

	reply, closed = e.ask(`\check\\nick\aria\email\aria@mail\passenc\` + gpwire.EncodePassword("secret1") + `\namespaceid\1`)
	require.Equal(t, `\cur\0\pid\`+strconv.FormatInt(a.ID, 10), reply)
	require.True(t, closed)
	reply, _ = e.ask(`\check\\nick\aria\email\aria@mail\pass\wrong`)
	require.Equal(t, `\cur\3587`, reply)
	reply, _ = e.ask(`\check\\nick\ghost\email\aria@mail\pass\secret1`)
	require.Equal(t, `\cur\3586`, reply)
	reply, _ = e.ask(`\check\\nick\aria\email\nobody@mail\pass\secret1`)
	require.Equal(t, `\cur\3585`, reply)

	reply, closed = e.ask(`\nicks\\email\aria@mail\passenc\` + gpwire.EncodePassword("secret1") + `\namespaceid\1`)
	require.Equal(t, `\nr\0\nick\aria\uniquenick\AriaU\nick\second\uniquenick\\ndone\`, reply)
	require.False(t, closed, "nicks keeps the connection")
	reply, _ = e.ask(`\nicks\\email\aria@mail\pass\bad`)
	require.Equal(t, `\nr\260\ndone\`, reply)
	reply, _ = e.ask(`\nicks\\email\aria@mail`)
	require.Equal(t, `\error\\err\1\fatal\\errmsg\Unexpected data was received from the server.`, reply)
}

func TestNewUserAndSuggestions(t *testing.T) {
	e := setup(t)
	reply, closed := e.ask(`\newuser\\email\aria@mail\nick\aria\passwordenc\` + gpwire.EncodePassword("secret1") +
		`\uniquenick\AriaU\namespaceid\1`)
	require.True(t, strings.HasPrefix(reply, `\nur\0\pid\`), reply)
	require.True(t, closed)
	pid := strings.TrimPrefix(reply, `\nur\0\pid\`)
	reply, _ = e.ask(`\newuser\\email\aria@mail\nick\x\pass\secret1\uniquenick\ariau\namespaceid\1`)
	require.Equal(t, `\nur\516\pid\`+pid, reply)
	reply, _ = e.ask(`\newuser\\email\aria@mail\nick\x\pass\wrong\namespaceid\1`)
	require.Equal(t, `\nur\514\pid\0`, reply)
	reply, _ = e.ask(`\newuser\\email\b@mail\nick\b\pass\x\uniquenick\:bad\namespaceid\1`)
	require.Equal(t, `\nur\515\pid\0`, reply)

	reply, _ = e.ask(`\uniquesearch\\preferrednick\AriaU\namespaceid\1`)
	require.True(t, strings.HasPrefix(reply, `\us\5\nick\AriaU_`), reply)
	require.True(t, strings.HasSuffix(reply, `\usdone\`))
	reply, _ = e.ask(`\uniquesearch\\preferrednick\fresh\namespaceid\1`)
	require.True(t, strings.HasPrefix(reply, `\us\5\nick\fresh\nick\fresh_`), reply)
}

func TestOthers(t *testing.T) {
	e := setup(t)
	a := e.register("aria@mail", "aria", "", 1)
	b := e.register("brom@mail", "brom", "BromU", 1)
	c := e.register("cass@mail", "cass", "", 1)
	ctx := context.Background()
	require.NoError(t, e.store.AddBuddy(ctx, a.ID, b.ID))
	require.NoError(t, e.store.AddBuddy(ctx, c.ID, b.ID))
	bs := strconv.FormatInt(b.ID, 10)

	reply, closed := e.ask(`\others\\sesskey\0\profileid\` + strconv.FormatInt(a.ID, 10) + `\namespaceid\1`)
	require.Equal(t, `\others\\o\`+bs+`\nick\brom\first\\last\\email\[hidden]\uniquenick\BromU\namespaceid\1\odone\`, reply)
	require.True(t, closed)

	reply, _ = e.ask(`\otherslist\\sesskey\0\profileid\` + bs + `\numopids\2\opids\` + strconv.FormatInt(a.ID, 10) + `|999\namespaceid\1`)
	require.Equal(t, `\otherslist\\o\`+strconv.FormatInt(a.ID, 10)+`\nick\aria\first\\last\\email\[hidden]\uniquenick\\namespaceid\1\oldone\`, reply)
	reply, _ = e.ask(`\otherslist\\profileid\` + bs)
	require.Equal(t, 2, strings.Count(reply, `\o\`))
}

package newscli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/newscli"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

type fixture struct {
	store *storage.Memory
	out   bytes.Buffer
	in    string
}

func (f *fixture) run(args ...string) error {
	f.out.Reset()
	return newscli.Run(context.Background(), args, newscli.Env{Store: f.store, Catalog: catalog.MustLoad(),
		In: strings.NewReader(f.in), Out: &f.out, Now: func() time.Time { return time.Date(2026, 12, 15, 23, 0, 0, 0, time.UTC) }})
}

func TestNewsCommands(t *testing.T) {
	f := &fixture{store: storage.NewMemory()}
	require.NoError(t, f.run("list", "-game", "blkhwkdnps2"))
	require.Contains(t, f.out.String(), "no messages")

	require.NoError(t, f.run("add", "-game", "blkhwkdnps2", "-game", "blkhwkdntsps2", "-text", "SERVER NIGHT\nFriday."))
	require.Equal(t, "added blkhwkdnps2 message 1 (2026-12-15)\nadded blkhwkdntsps2 message 2 (2026-12-15)\n", f.out.String())

	path := filepath.Join(t.TempDir(), "event.txt")
	require.NoError(t, os.WriteFile(path, []byte("WEEKEND EVENT\r\nDetails.\r\n"), 0o644))
	require.NoError(t, f.run("add", "-game", "blkhwkdnps2", "-date", "2026-12-20", "-file", path))
	f.in = "FROM STDIN"
	require.NoError(t, f.run("add", "-game", "blkhwkdnps2", "-date", "2026-12-01", "-file", "-"))

	require.NoError(t, f.run("list", "-game", "blkhwkdnps2"))
	require.Equal(t, "3\t2026-12-20\tWEEKEND EVENT\n1\t2026-12-15\tSERVER NIGHT\n4\t2026-12-01\tFROM STDIN\n", f.out.String())

	require.NoError(t, f.run("remove", "-game", "blkhwkdnps2", "-id", "3"))
	require.ErrorIs(t, f.run("remove", "-game", "blkhwkdnps2", "-id", "3"), storage.ErrNotFound)
	require.ErrorIs(t, f.run("remove", "-game", "blkhwkdnps2", "-id", "2"), storage.ErrNotFound, "message 2 is Team Sabre's")
}

func TestNewsUsage(t *testing.T) {
	f := &fixture{store: storage.NewMemory()}
	var usage newscli.UsageError
	for _, args := range [][]string{
		nil,
		{"list"},
		{"list", "-game", "nosuchgame"},
		{"add", "-game", "blkhwkdnps2"},
		{"add", "-game", "blkhwkdnps2", "-text", "x", "-file", "y"},
		{"add", "-game", "blkhwkdnps2", "-text", "   "},
		{"add", "-game", "blkhwkdnps2", "-text", "x", "-date", "20/12/2026"},
		{"remove", "-game", "blkhwkdnps2"},
		{"rename", "-game", "blkhwkdnps2"},
	} {
		require.ErrorAs(t, f.run(args...), &usage, "%q", args)
	}
}

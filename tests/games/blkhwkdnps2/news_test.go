package blkhwkdnps2_test

import (
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/blkhwkdnps2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
)

type listEntry struct {
	id   int
	date int // the game's sort key: day + (month-1)*31 - 1 + year*400
	file string
}

// parseList reads a list as the client does (FUN_002de098): CRLF lines,
// blanks and # skipped, "<id>,<date>,<file>", date checked as YYYY?MM?DD.
func parseList(t *testing.T, body string) []listEntry {
	t.Helper()
	var out []listEntry
	for line := range strings.SplitSeq(body, "\r\n") {
		line = strings.TrimLeft(line, " \t")
		if line == "" || line[0] == '#' {
			continue
		}
		f := strings.SplitN(strings.TrimRight(strings.ReplaceAll(line, "\t", " "), " "), ",", 3)
		require.Len(t, f, 3, line)
		for i := range f {
			f[i] = strings.TrimLeft(f[i], " ")
		}
		id, _ := strconv.Atoi(f[0])
		require.NotZero(t, id, line)
		require.GreaterOrEqual(t, len(f[1]), 10, line)
		y, _ := strconv.Atoi(f[1][0:4])
		m, _ := strconv.Atoi(f[1][5:7])
		d, _ := strconv.Atoi(f[1][8:10])
		require.True(t, y >= 2000 && m >= 1 && m <= 12 && d >= 1 && d <= 31, line)
		require.Less(t, len(f[2]), 0x40, line)
		out = append(out, listEntry{id, d + (m-1)*31 - 1 + y*400, f[2]})
	}
	return out
}

// wide decodes a body as the client does: a BOM, then UTF-16LE.
func wide(t *testing.T, b []byte) string {
	t.Helper()
	require.GreaterOrEqual(t, len(b), 2)
	require.Equal(t, uint16(0xFEFF), binary.LittleEndian.Uint16(b), "byte order mark")
	u := make([]uint16, (len(b)-2)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2+2*i:])
	}
	return string(utf16.Decode(u))
}

func serveNews(t *testing.T, msgs []blkhwkdnps2.Message) http.Handler {
	t.Helper()
	routes := web.DefaultRoutes(web.Handlers{Extra: []web.Route{
		{Name: "news", Hosts: blkhwkdnps2.NewsHosts, Handler: blkhwkdnps2.NewNews(nil, msgs)}}})
	return web.NewMux(nil, routes...)
}

func get(t *testing.T, h http.Handler, url string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("User-Agent", "GameSpyHTTP/1.0")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func TestNewsWelcome(t *testing.T) {
	h := serveNews(t, nil)
	for _, list := range []string{
		"http://www.novalogic.com/rebellion/am/bhdannounce.txt",
		"http://www.novalogic.com/rebellion/en/bhdannounce.txt",
		"http://www.novalogic.com/rebellion/teamsabre/am/msglist.txt",
	} {
		code, body := get(t, h, list)
		require.Equal(t, http.StatusOK, code, list)
		entries := parseList(t, string(body))
		require.Equal(t, []listEntry{{1, 11 + 11*31 - 1 + 2026*400, "msg1.txt"}}, entries, list)

		base := list[:strings.LastIndexByte(list, '/')+1]
		code, body = get(t, h, base+entries[0].file)
		require.Equal(t, http.StatusOK, code)
		text := wide(t, body)
		require.True(t, strings.HasPrefix(text, "WELCOME BACK, SOLDIER\n"), text)
		require.LessOrEqual(t, len(body)/2-1, 0x5000, "the game keeps 0x5000 characters")
	}
	for _, missing := range []string{
		"http://www.novalogic.com/rebellion/am/msg2.txt",
		"http://www.novalogic.com/rebellion/am/msg01.txt",
		"http://www.novalogic.com/rebellion/eula_unicode_am.txt",
		"http://www.novalogic.com/other/am/bhdannounce.txt",
		"http://www.novalogic.com/rebellion/teamsabre/am/bhdannounce.txt",
	} {
		code, _ := get(t, h, missing)
		require.Equal(t, http.StatusNotFound, code, missing)
	}
}

func TestNewsDirectory(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
	}
	write("2026-12-01-servers.txt", "SERVER LIST\r\nTwo ranked servers are up.\r\n")
	write("2026-12-20-event.txt", "WEEKEND EVENT\nDouble the fun. Café rules apply.")
	write("notes.md", "ignored")
	msgs, err := blkhwkdnps2.LoadNews(dir)
	require.NoError(t, err)
	require.Len(t, msgs, 2)
	require.Equal(t, time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), msgs[0].Date, "newest first")

	h := serveNews(t, msgs)
	code, body := get(t, h, "http://www.novalogic.com/rebellion/am/bhdannounce.txt")
	require.Equal(t, http.StatusOK, code)
	entries := parseList(t, string(body))
	require.Len(t, entries, 2)
	require.Greater(t, entries[0].date, entries[1].date)
	_, body = get(t, h, "http://www.novalogic.com/rebellion/am/msg1.txt")
	require.Equal(t, "WEEKEND EVENT\nDouble the fun. Café rules apply.", wide(t, body))
	_, body = get(t, h, "http://www.novalogic.com/rebellion/am/msg2.txt")
	require.Equal(t, "SERVER LIST\nTwo ranked servers are up.", wide(t, body), "CRLF normalized, trimmed")

	_, err = blkhwkdnps2.LoadNews(t.TempDir())
	require.Error(t, err, "an empty directory is a configuration mistake")
}

package blkhwkdnps2_test

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/blkhwkdnps2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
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

func serveNews(t *testing.T, store blkhwkdnps2.NewsStore) http.Handler {
	t.Helper()
	routes := web.DefaultRoutes(web.Handlers{Extra: []web.Route{
		{Name: "news", Hosts: blkhwkdnps2.NewsHosts, Handler: blkhwkdnps2.NewNews(nil, store)}}})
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

const (
	bhdList = "http://www.novalogic.com/rebellion/am/bhdannounce.txt"
	tsList  = "http://www.novalogic.com/rebellion/teamsabre/am/msglist.txt"
)

func TestNewsWelcome(t *testing.T) {
	h := serveNews(t, storage.NewMemory())
	for _, list := range []string{bhdList, "http://www.novalogic.com/rebellion/en/bhdannounce.txt", tsList} {
		code, body := get(t, h, list)
		require.Equal(t, http.StatusOK, code, list)
		entries := parseList(t, string(body))
		require.Equal(t, []listEntry{{1, 11 + 11*31 - 1 + 2026*400, "msg0.txt"}}, entries, list)

		base := list[:strings.LastIndexByte(list, '/')+1]
		code, body = get(t, h, base+entries[0].file)
		require.Equal(t, http.StatusOK, code)
		text := wide(t, body)
		require.True(t, strings.HasPrefix(text, "WELCOME BACK, SOLDIER\n"), text)
		require.LessOrEqual(t, len(body)/2-1, 0x5000, "the game keeps 0x5000 characters")
	}
	for _, missing := range []string{
		"http://www.novalogic.com/rebellion/am/msg2.txt",
		"http://www.novalogic.com/rebellion/am/msg00.txt",
		"http://www.novalogic.com/rebellion/am/msg-1.txt",
		"http://www.novalogic.com/rebellion/eula_unicode_am.txt",
		"http://www.novalogic.com/other/am/bhdannounce.txt",
		"http://www.novalogic.com/rebellion/teamsabre/am/bhdannounce.txt",
	} {
		code, _ := get(t, h, missing)
		require.Equal(t, http.StatusNotFound, code, missing)
	}
}

func TestNewsFromTheStore(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemory()
	add := func(game int, day int, body string) int64 {
		m, err := store.AddNews(ctx, storage.NewsMessage{GameID: game, Published: time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC), Body: body})
		require.NoError(t, err)
		return m.ID
	}
	servers := add(blkhwkdnps2.GameID, 1, "SERVER LIST\r\nTwo ranked servers are up.")
	event := add(blkhwkdnps2.GameID, 20, "WEEKEND EVENT\nDouble the fun. Café rules apply.")
	ts := add(blkhwkdnps2.TeamSabreGameID, 5, "TEAM SABRE NIGHT")
	h := serveNews(t, store)

	_, body := get(t, h, bhdList)
	entries := parseList(t, string(body))
	require.Len(t, entries, 2)
	require.Equal(t, "msg"+strconv.FormatInt(event, 10)+".txt", entries[0].file, "newest first")
	require.Greater(t, entries[0].date, entries[1].date)
	_, body = get(t, h, "http://www.novalogic.com/rebellion/am/"+entries[0].file)
	require.Equal(t, "WEEKEND EVENT\nDouble the fun. Café rules apply.", wide(t, body))
	_, body = get(t, h, "http://www.novalogic.com/rebellion/am/msg"+strconv.FormatInt(servers, 10)+".txt")
	require.Equal(t, "SERVER LIST\nTwo ranked servers are up.", wide(t, body), "CRLF stored as LF")

	_, body = get(t, h, tsList)
	require.Equal(t, []listEntry{{int(ts), 5 + 11*31 - 1 + 2026*400, "msg" + strconv.FormatInt(ts, 10) + ".txt"}}, parseList(t, string(body)))
	code, _ := get(t, h, "http://www.novalogic.com/rebellion/am/msg"+strconv.FormatInt(ts, 10)+".txt")
	require.Equal(t, http.StatusNotFound, code, "Team Sabre's message is not Black Hawk Down's")

	// Changes show at once: no restart.
	require.NoError(t, store.DeleteNews(ctx, blkhwkdnps2.TeamSabreGameID, ts))
	_, body = get(t, h, tsList)
	require.Equal(t, "msg0.txt", parseList(t, string(body))[0].file, "back to the welcome")
}

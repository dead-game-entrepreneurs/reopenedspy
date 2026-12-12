package blkhwkdnps2

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// NewsHosts are the names both games fetch ANNOUNCEMENTS from
// (docs/games/blkhwkdnps2/announcements.md).
var NewsHosts = []string{"www.novalogic.com", "novalogic.com"}

// Welcome is served to a game with no stored messages, as msg0.txt.
var Welcome = storage.NewsMessage{
	Published: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC),
	Body: "WELCOME BACK, SOLDIER\n" +
		"Black Hawk Down is online again, revived by Dead Game Entrepreneurs.\n\n" +
		"Ranked rounds count toward your rank, merit and medals, and RANKINGS update after every ranked round.\n\n" +
		"See you in Mogadishu.",
}

// MaxMessages is how many entries the game keeps (32 slots, 0x492c78).
const MaxMessages = 32

// NewsStore is where messages are kept (storage.News satisfies it).
type NewsStore interface {
	NewsMessages(ctx context.Context, gameID int) ([]storage.NewsMessage, error)
	NewsMessage(ctx context.Context, gameID int, id int64) (storage.NewsMessage, error)
}

// News serves both games' announcement lists and bodies from the store:
//
//	/rebellion/<lang>/bhdannounce.txt            Black Hawk Down list
//	/rebellion/teamsabre/<lang>/msglist.txt      Team Sabre list
//	/rebellion/[teamsabre/]<lang>/msg<id>.txt    bodies (msg0.txt: Welcome)
type News struct {
	log   *slog.Logger
	store NewsStore
}

// NewNews returns the handler.
func NewNews(log *slog.Logger, store NewsStore) *News {
	if log == nil {
		log = slog.Default()
	}
	return &News{log: log, store: store}
}

// List is a game's list file: "<id>,<YYYY-MM-DD>,msg<id>.txt" lines, newest
// first, ended by CRLF, the only line break the game's parser splits on.
func (n *News) List(ctx context.Context, gameID int) ([]byte, error) {
	msgs, err := n.store.NewsMessages(ctx, gameID)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("# id,date,file\r\n")
	if len(msgs) == 0 {
		// The game skips id 0, so the welcome is listed as 1 but named msg0.
		fmt.Fprintf(&b, "1,%s,msg0.txt\r\n", Welcome.Published.Format(time.DateOnly))
	}
	for _, m := range msgs[:min(len(msgs), MaxMessages)] {
		fmt.Fprintf(&b, "%d,%s,msg%d.txt\r\n", m.ID, m.Published.Format(time.DateOnly), m.ID)
	}
	return b.Bytes(), nil
}

// Body is a message as UTF-16LE with a byte order mark, which the game
// reads as wide text; msg0 is Welcome.
func (n *News) Body(ctx context.Context, gameID int, id int64) ([]byte, error) {
	m := Welcome
	if id != 0 {
		var err error
		if m, err = n.store.NewsMessage(ctx, gameID, id); err != nil {
			return nil, err
		}
	}
	u := utf16.Encode([]rune(strings.ReplaceAll(m.Body, "\r\n", "\n")))
	b := make([]byte, 2+2*len(u))
	binary.LittleEndian.PutUint16(b, 0xFEFF)
	for j, c := range u {
		binary.LittleEndian.PutUint16(b[2+2*j:], c)
	}
	return b, nil
}

// route maps a path to its game and file ("list" or "msg<id>.txt").
func route(path string) (gameID int, lang, file string, ok bool) {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	switch {
	case len(parts) == 4 && parts[0] == "rebellion" && parts[1] == "teamsabre":
		gameID, lang, file = TeamSabreGameID, parts[2], parts[3]
		if file == "msglist.txt" {
			file = "list"
		}
	case len(parts) == 3 && parts[0] == "rebellion" && parts[1] != "teamsabre":
		gameID, lang, file = GameID, parts[1], parts[2]
		if file == "bhdannounce.txt" {
			file = "list"
		}
	default:
		return 0, "", "", false
	}
	return gameID, lang, file, lang != "" && file != ""
}

func (n *News) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	gameID, lang, file, ok := route(r.URL.Path)
	var body []byte
	var err error
	switch {
	case !ok:
		err = storage.ErrNotFound
	case file == "list":
		body, err = n.List(r.Context(), gameID)
	default:
		id, perr := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(file, "msg"), ".txt"), 10, 64)
		if perr != nil || id < 0 || file != "msg"+strconv.FormatInt(id, 10)+".txt" {
			err = storage.ErrNotFound
		} else {
			body, err = n.Body(r.Context(), gameID, id)
		}
	}
	switch {
	case errors.Is(err, storage.ErrNotFound):
		n.log.Debug("news file not found", "path", r.URL.Path)
		http.NotFound(w, r)
		return
	case err != nil:
		n.log.Warn("news not served", "path", r.URL.Path, "reason", err.Error())
		http.Error(w, "storage unavailable", http.StatusInternalServerError)
		return
	}
	n.log.Debug("news served", "path", r.URL.Path, "gameid", gameID, "lang", lang)
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
}

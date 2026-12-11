package blkhwkdnps2

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
)

// NewsHosts are the names both games fetch ANNOUNCEMENTS from
// (docs/games/blkhwkdnps2/announcements.md).
var NewsHosts = []string{"www.novalogic.com", "novalogic.com"}

// Message is one announcement: the list shows its date and the start of its
// body, so the body's first line reads as its headline.
type Message struct {
	Date time.Time
	Body string
}

// Welcome is served when no news directory is configured.
var Welcome = []Message{{
	Date: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC),
	Body: "WELCOME BACK, SOLDIER\n" +
		"Black Hawk Down is online again, revived by Dead Game Entrepreneurs.\n\n" +
		"Ranked rounds count toward your rank, merit and medals, and RANKINGS update after every ranked round.\n\n" +
		"See you in Mogadishu.",
}}

// newsFile names a message file in the news directory: YYYY-MM-DD-name.txt.
var newsFile = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})-[A-Za-z0-9_-]+\.txt$`)

// MaxMessages is how many entries the game keeps (32 slots, 0x492c78).
const MaxMessages = 32

// LoadNews reads dir's message files, newest first; an empty dir is an error
// so a typo does not silently blank the screen.
func LoadNews(dir string) ([]Message, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Message
	for _, e := range entries {
		m := newsFile.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil {
			continue
		}
		date, err := time.Parse(time.DateOnly, m[1])
		if err != nil || date.Year() < 2000 {
			return nil, fmt.Errorf("news file %s: bad date", e.Name())
		}
		body, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, Message{Date: date, Body: strings.TrimSpace(string(body))})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("news directory %s: no YYYY-MM-DD-name.txt files", dir)
	}
	slices.SortStableFunc(out, func(a, b Message) int { return b.Date.Compare(a.Date) })
	return out[:min(len(out), MaxMessages)], nil
}

// News serves both games' announcement lists and bodies:
//
//	/rebellion/<lang>/bhdannounce.txt            Black Hawk Down list
//	/rebellion/teamsabre/<lang>/msglist.txt      Team Sabre list
//	/rebellion/[teamsabre/]<lang>/msg<n>.txt     bodies
type News struct {
	log  *slog.Logger
	msgs []Message
}

// NewNews returns the handler for msgs (Welcome when empty).
func NewNews(log *slog.Logger, msgs []Message) *News {
	if len(msgs) == 0 {
		msgs = Welcome
	}
	if log == nil {
		log = slog.Default()
	}
	return &News{log: log, msgs: msgs}
}

// List is the list file: "<id>,<YYYY-MM-DD>,<file>" lines ended by CRLF,
// the only line break the game's parser splits on.
func (n *News) List() []byte {
	var b bytes.Buffer
	b.WriteString("# id,date,file\r\n")
	for i, m := range n.msgs {
		fmt.Fprintf(&b, "%d,%s,msg%d.txt\r\n", i+1, m.Date.Format(time.DateOnly), i+1)
	}
	return b.Bytes()
}

// Body is message i (from 1) as UTF-16LE with a byte order mark, which the
// game reads as wide text; ok is false for an unknown message.
func (n *News) Body(i int) (body []byte, ok bool) {
	if i < 1 || i > len(n.msgs) {
		return nil, false
	}
	text := strings.ReplaceAll(n.msgs[i-1].Body, "\r\n", "\n")
	u := utf16.Encode([]rune(text))
	b := make([]byte, 2+2*len(u))
	binary.LittleEndian.PutUint16(b, 0xFEFF)
	for j, c := range u {
		binary.LittleEndian.PutUint16(b[2+2*j:], c)
	}
	return b, true
}

func (n *News) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) > 0 && parts[0] == "rebellion" {
		parts = parts[1:]
	} else {
		parts = nil
	}
	if len(parts) == 3 && parts[0] == "teamsabre" {
		parts = parts[1:]
		if parts[1] == "msglist.txt" {
			parts[1] = "list"
		}
	} else if len(parts) == 2 && parts[1] == "bhdannounce.txt" {
		parts[1] = "list"
	}
	var body []byte
	ok := false
	if len(parts) == 2 && parts[0] != "" {
		var i int
		switch _, err := fmt.Sscanf(parts[1], "msg%d.txt", &i); {
		case parts[1] == "list":
			body, ok = n.List(), true
		case err == nil && parts[1] == fmt.Sprintf("msg%d.txt", i):
			body, ok = n.Body(i)
		}
	}
	if !ok {
		n.log.Debug("news file not found", "path", r.URL.Path)
		http.NotFound(w, r)
		return
	}
	n.log.Debug("news served", "path", r.URL.Path, "lang", parts[0])
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	w.Write(body)
}

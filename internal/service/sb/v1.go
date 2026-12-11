package sb

import (
	"bufio"
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/enctype1"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/enctype2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gsmsalg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kvreader"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/sb/filter"
)

// maxUnprocessed bounds buffered text without \final\ (MAX_UNPROCESSED_DATA).
const maxUnprocessed = 5000

var v1Key = service.NewKey[v1State]("sb1")

// v1State is one version 1 connection (upstream V1Peer).
type v1State struct {
	challenge  string
	enctype    int
	validation string
	validated  bool
	game       *catalog.Game
	sentKey    bool
	enc2       *enctype2.Cipher
	enc1       []byte
	acc        string
	done       bool
}

type v1 struct{ svc *Service }

func (p *v1) Name() string               { return "sb1" }
func (p *v1) IdleTimeout() time.Duration { return p.svc.opts.IdleTimeout }
func (p *v1) Close(s *service.Session)   {}

// Open sends the challenge: \basic\\secure\ and six random alphanumerics.
func (p *v1) Open(ctx context.Context, s *service.Session) {
	st := service.State(s, v1Key)
	const alnum = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	b := make([]byte, 6)
	for i := range b {
		b[i] = alnum[rand.IntN(len(alnum))]
	}
	st.challenge = string(b)
	p.sendPacket(s, st, `\basic\\secure\`+st.challenge, false)
}

// Read returns whatever arrived; Handle splits it on \final\ as upstream's
// on_stream_read did.
func (p *v1) Read(s *service.Session, r *bufio.Reader) (any, error) {
	buf := make([]byte, 4096)
	n, err := r.Read(buf)
	if n > 0 {
		return buf[:n], nil
	}
	return nil, err
}

func (p *v1) Handle(ctx context.Context, s *service.Session, msg any) (service.Outcome, error) {
	st := service.State(s, v1Key)
	chunk := string(msg.([]byte))
	recv := st.acc + chunk
	st.acc = ""
	last := 0
	for {
		pos := strings.Index(recv[last:], `\final\`)
		var part string
		if pos < 0 {
			part = recv[last:]
		} else {
			part = recv[last : last+pos]
			last += pos + 7
		}
		part = skipQueryID(part)
		if part == "" {
			break
		}
		p.handlePacket(s, st, part)
		if st.done {
			return service.Close, nil
		}
		if pos < 0 {
			break
		}
	}
	// Upstream compares with the chunk's length, not the joined buffer's.
	if last < len(chunk) {
		st.acc += recv[last:]
	}
	if len(st.acc) > maxUnprocessed {
		return service.Close, nil
	}
	return service.Keep, nil
}

// skipQueryID drops a leading \queryid\x\ and an Unreal-style CRLF.
func skipQueryID(s string) string {
	if strings.HasPrefix(s, `\queryid\`) {
		s = s[9:]
		if i := strings.IndexByte(s, '\\'); i >= 0 {
			s = s[i+1:]
		}
	}
	return strings.TrimPrefix(s, "\r\n")
}

func (p *v1) handlePacket(s *service.Session, st *v1State, data string) {
	data = skipQueryID(data)
	if !st.validated && strings.HasPrefix(data, `\basic\`) {
		// James Bond Nightfire's browser sends a stray \basic\.
		data = data[6:]
	}
	msg := kvreader.Parse(data)
	if msg.Len() < 1 {
		st.done = true
		return
	}
	switch cmd := msg.Key(0); {
	case cmd == "gamename" && !st.validated:
		p.gamename(s, st, msg)
	case cmd == "list":
		p.list(s, st, msg)
	case cmd == "queryid":
	default:
		s.Log.Debug("sb1 unknown request", "command", cmd)
	}
}

func (p *v1) sendError(s *service.Session, st *v1State, msg string) {
	s.Log.Info("server list refused", "reason", msg)
	s.Send([]byte(`\fatal\1\error\` + msg))
	st.done = true
}

// gamename checks \validate\ against the challenge (OnRecievedGameInfo).
func (p *v1) gamename(s *service.Session, st *v1State, msg kvreader.Reader) {
	st.enctype = kvreader.Atoi(msg.Value("enctype"))
	st.validation = msg.Value("validate")
	g, ok := p.svc.rt.Catalog.ByName(msg.Value("gamename"))
	if !ok || g.SecretKey == "" {
		p.sendError(s, st, "Invalid source gamename")
		return
	}
	st.game = g
	if gsmsalg.Response(st.challenge, g.SecretKey, st.enctype) != st.validation {
		p.sendError(s, st, "Validation error")
		return
	}
	st.validated = true
	s.Log.Debug("sb1 validated", "game", g.Name, "enctype", st.enctype)
}

// list answers \list\ (handle_list); the connection closes afterwards.
func (p *v1) list(s *service.Session, st *v1State, msg kvreader.Reader) {
	if st.game == nil {
		p.sendError(s, st, "No source gamename registered")
		return
	}
	mode := msg.Value("list")
	gamename := st.game.Name
	if v, ok := msg.Get("gamename"); ok {
		gamename = v
	}
	f := filter.Parse(msg.Value("where"))
	s.Log.Info("server list requested", "for", gamename, "from", st.game.Name, "mode", mode,
		"filter", msg.Value("where"))
	target, ok := p.svc.rt.Catalog.ByName(gamename)
	switch {
	case mode == "groups":
		var groups []entry
		if ok {
			groups = p.svc.groups(target, nil, f, true, 0)
		}
		p.sendGroups(s, st, groups)
	case mode == "info2":
		p.sendInfo(s, st, target, ok, f)
	default:
		var out []byte
		if ok {
			for _, e := range p.svc.servers(target, nil, f, false, 0) {
				if mode == "cmp" {
					out = append(out, e.ip[:]...)
					out = binary.BigEndian.AppendUint16(out, e.port)
				} else {
					out = append(out, `\ip\`+addrString(e)...)
				}
			}
		}
		p.sendPacket(s, st, string(out), true)
	}
	p.finish(s, st)
}

func addrString(e entry) string {
	return strconv.Itoa(int(e.ip[0])) + "." + strconv.Itoa(int(e.ip[1])) + "." + strconv.Itoa(int(e.ip[2])) + "." +
		strconv.Itoa(int(e.ip[3])) + ":" + strconv.Itoa(int(e.port))
}

// sendInfo is SendServerInfo: \fieldcount\, the field names (ip first, then
// every key any listed server has), then each server's values.
func (p *v1) sendInfo(s *service.Session, st *v1State, target *catalog.Game, ok bool, f filter.Filter) {
	fields := []string{"ip"}
	var rows []entry
	if ok {
		for _, srv := range p.svc.listed(target.ID) {
			e := fullEntry(srv, false)
			for _, k := range sortedKeys(e.kv) {
				if !slices.Contains(fields, k) {
					fields = append(fields, k)
				}
			}
			if f.Match(e.kv) {
				rows = append(rows, e)
			}
		}
	}
	var b strings.Builder
	b.WriteString(`\fieldcount\` + strconv.Itoa(len(fields)))
	for _, k := range fields {
		b.WriteString(`\` + k)
	}
	p.sendPacket(s, st, b.String(), false)
	b.Reset()
	for _, e := range rows {
		for _, k := range fields {
			v := e.kv[k]
			if k == "ip" {
				v = addrString(e)
			}
			b.WriteString(`\` + cleanup(v))
		}
	}
	p.sendPacket(s, st, b.String(), true)
}

var groupFields = []string{"groupid", "hostname", "numplayers", "maxwaiting", "numwaiting", "numservers",
	"password", "other"}

// sendGroups is SendGroups: fixed fields, "other" carrying every remaining
// key as \x01key\x01value.
func (p *v1) sendGroups(s *service.Session, st *v1State, groups []entry) {
	var b strings.Builder
	b.WriteString(`\fieldcount\` + strconv.Itoa(len(groupFields)))
	for _, k := range groupFields {
		b.WriteString(`\` + k)
	}
	p.sendPacket(s, st, b.String(), false)
	b.Reset()
	for _, e := range groups {
		for _, k := range groupFields {
			b.WriteByte('\\')
			if k != "other" {
				b.WriteString(cleanup(e.kv[k]))
				continue
			}
			for _, ok := range sortedKeys(e.kv) {
				if !slices.Contains(groupFields, ok) {
					b.WriteString("\x01" + cleanup(ok) + "\x01" + cleanup(e.kv[ok]))
				}
			}
		}
	}
	p.sendPacket(s, st, b.String(), true)
}

func cleanup(s string) string { return strings.ReplaceAll(s, `\`, ".") }

// sendPacket is V1Peer::SendPacket: enctype 2 sends its key header first
// after validation; enctype 1 holds everything until finish.
func (p *v1) sendPacket(s *service.Session, st *v1State, payload string, final bool) {
	var out []byte
	if st.validated && st.enctype == 2 && !st.sentKey {
		st.sentKey = true
		key := make([]byte, 13)
		crand.Read(key)
		st.enc2 = enctype2.New(key)
		out = enctype2.Header(key, st.game.SecretKey)
	}
	skip := len(out)
	out = append(out, payload...)
	if final {
		out = append(out, `\final\`...)
	}
	if st.game != nil && st.game.SecretKey != "" {
		switch st.enctype {
		case 1:
			st.enc1 = append(st.enc1, out...)
			return
		case 2:
			st.enc2.XOR(out[skip:])
		}
	}
	s.Send(out)
}

// finish flushes enctype 1 data and ends the connection.
func (p *v1) finish(s *service.Session, st *v1State) {
	st.done = true
	if st.enctype != 1 || st.enc1 == nil {
		return
	}
	out, err := enctype1.Encode(st.challenge, st.enc1, crand.Reader)
	if err != nil {
		s.Log.Warn("enctype1 failed", "error", err.Error())
		return
	}
	s.Send(out)
}

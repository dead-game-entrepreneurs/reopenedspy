package gsa

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/jsvalue"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

func itoa(n int) string { return strconv.Itoa(n) }

var parseIntPattern = regexp.MustCompile(`^[\t\n\v\f\r \x{a0}\x{feff}]*([+-]?[0-9]+)`)

// jsParseInt is JavaScript's parseInt(s) for decimal input (NaN when ok is false).
func jsParseInt(s string) (float64, bool) {
	m := parseIntPattern.FindStringSubmatch(s)
	if m == nil {
		return math.NaN(), false
	}
	f, err := strconv.ParseFloat(m[1], 64)
	return f, err == nil
}

var decimalPattern = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// jsNumber is JavaScript's Number(s) for query strings.
func jsNumber(s string) float64 {
	s = strings.TrimSpace(s)
	switch s {
	case "":
		return 0
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if h, ok := strings.CutPrefix(strings.ToLower(s), "0x"); ok {
		if n, err := strconv.ParseUint(h, 16, 64); err == nil {
			return float64(n)
		}
		return math.NaN()
	}
	if !decimalPattern.MatchString(s) {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

// validateCookie is ValidateSubscriptionHandler's cookie transform.
func validateCookie(values []string) string {
	c := math.NaN()
	if len(values) == 1 {
		c = jsNumber(values[0])
	}
	r := c*10 - 239
	r -= 16 * math.Floor(c/4)
	if shouldInc(c) {
		r += 256
	}
	return jsvalue.Number(r)
}

func shouldInc(c float64) bool {
	const m = 43.0
	x := math.Floor(c/m) - 1
	for range 1000 {
		last := math.Floor(61 + m*x - x/3)
		if c-last >= 0 && c-last <= 21 {
			return true
		} else if c-last < 0 {
			break
		}
		x++
	}
	return false
}

// fakePath is GSA's portrait path: the profile ID split in thousands
// (CalculatePathFolders); colliding IDs share a path, as in GSA.
func fakePath(pid float64, picnum *float64) string {
	p := jsvalue.Number(math.Floor(pid/1000000)) + "/" + jsvalue.Number(math.Floor(math.Mod(pid, 1000000)/1000)) + "/" +
		jsvalue.Number(math.Floor(math.Mod(pid, 1000))) + "/"
	if picnum != nil {
		p += "0" + jsvalue.Number(math.Floor(math.Mod(*picnum, 10)+1000))
	}
	return p
}

// services is /software/services/index.aspx (SoftwareServicesHandler.js).
func (s *Service) services(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cat, err := s.loadCatalog(r.Context())
	if err != nil {
		s.rt.Log.Warn("gsa catalog failed", "error", err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	var b strings.Builder
	switch q.Get("mode") {
	case "files":
		names, ok := q["services"]
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		since, _ := jsParseInt(q.Get("since"))
		for _, name := range strings.Split(names[0], `\`) {
			svc, files, ok := serviceByName(cat, name)
			if !ok {
				continue
			}
			mod := float64(svc.Modified.Unix())
			if mod < since {
				continue
			}
			fsvid := "null"
			if len(files) > 0 {
				fsvid = itoa(files[len(files)-1].FSVID)
			}
			b.WriteString("[" + svc.Name + "]\nfmt=" + jsvalue.Number(mod) + "\nfsvid=" + fsvid + "\n")
			for _, f := range files {
				b.WriteString(f.Name + "=" + itoa(f.Num1) + `\` + itoa(f.Num2) + `\` + s.fileHash(svc.Name, f.FSVID, f.Name) + "\n")
			}
		}
	case "full":
		since, _ := jsParseInt(q.Get("since"))
		var list []storage.GSAService
		if names, ok := q["services"]; ok && names[0] != "" {
			for _, name := range strings.Split(names[0], `\`) {
				if svc, _, ok := serviceByName(cat, name); ok {
					list = append(list, svc)
				}
			}
		} else {
			seen := map[string]bool{}
			for _, svc := range cat.Services {
				if !seen[svc.Name] {
					seen[svc.Name] = true
					list = append(list, svc)
				}
			}
		}
		for _, svc := range list {
			mod := float64(svc.Modified.Unix())
			if mod < since {
				continue
			}
			b.WriteString("[" + svc.Name + "]\nfpmt=" + jsvalue.Number(mod) + "\n" + svc.Keys)
		}
	case "modified":
		s.modified(&b, cat, q)
	case "detect":
		s.detect(&b, cat, q)
	}
	w.Write([]byte(b.String()))
}

// serviceByName finds a service as MySQL's case-insensitive name match did.
func serviceByName(cat storage.GSACatalog, name string) (storage.GSAService, []storage.GSAFile, bool) {
	name = strings.TrimRight(name, " ")
	for _, svc := range cat.Services {
		if strings.EqualFold(strings.TrimRight(svc.Name, " "), name) {
			var files []storage.GSAFile
			for _, f := range cat.Files {
				if f.ServiceID == svc.ID {
					files = append(files, f)
				}
			}
			return svc, files, true
		}
	}
	return storage.GSAService{}, nil, false
}

func (s *Service) productID(q url.Values) int {
	if v, ok := jsParseInt(q.Get("productid")); ok && v != 0 {
		return int(v)
	}
	return s.opts.ProductID
}

func visibleActive(cat storage.GSACatalog, product int) []storage.GSAService {
	var out []storage.GSAService
	for _, svc := range cat.Services {
		if svc.Active && slices.Contains(cat.Visible, storage.GSAVisibility{ServiceID: svc.ID, ProductID: product}) {
			out = append(out, svc)
		}
	}
	return out
}

// modified ports Service.LoadModified's SQL: rows of service x file x
// detection pass when one of them changed after since (NULLs never pass).
func (s *Service) modified(b *strings.Builder, cat storage.GSACatalog, q url.Values) {
	since, ok := jsParseInt(q.Get("since"))
	sqlSince := since
	if !ok {
		sqlSince = 0
	}
	for _, svc := range visibleActive(cat, s.productID(q)) {
		sm := float64(svc.Modified.Unix())
		var dm, fm float64
		found := false
		for _, d := range cat.Detections {
			if d.ServiceID != svc.ID {
				continue
			}
			for _, f := range cat.Files {
				if f.ServiceID != svc.ID {
					continue
				}
				dmod, fmod := float64(d.Modified.Unix()), float64(f.Modified.Unix())
				if max(sm, dmod, fmod, sqlSince) == sqlSince {
					continue
				}
				dm, fm, found = max(dm, dmod), max(fm, fmod), true
			}
		}
		if found && (dm > since || sm > since || fm > since) {
			b.WriteString(svc.Name + " - " + jsvalue.Number(dm) + " " + jsvalue.Number(sm) + " " + jsvalue.Number(fm) + "\n")
		}
	}
}

// detect ports Service.LoadDetection: newest detection keys first.
func (s *Service) detect(b *strings.Builder, cat storage.GSACatalog, q url.Values) {
	since, _ := jsParseInt(q.Get("since"))
	type row struct {
		name, keys string
		mod        float64
	}
	var rows []row
	for _, svc := range visibleActive(cat, s.productID(q)) {
		for _, d := range cat.Detections {
			if d.ServiceID == svc.ID {
				rows = append(rows, row{svc.Name, d.Keys, float64(d.Modified.Unix())})
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int { return -cmpFloat(a.mod, b.mod) })
	for _, r := range rows {
		if r.mod > since {
			b.WriteString("[" + r.name + "]\ndmt=" + jsvalue.Number(r.mod) + "\n" + r.keys)
		}
	}
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// rawQuery parses the query as ChatClubHandler.GetClub does: no "+" decoding.
func rawQuery(raw string) (map[string]string, error) {
	out := map[string]string{}
	for _, item := range strings.Split(raw, "&") {
		k, v, ok := strings.Cut(item, "=")
		if !ok {
			out[k] = "undefined"
			continue
		}
		if i := strings.IndexByte(v, '='); i >= 0 {
			v = v[:i]
		}
		dec, err := url.PathUnescape(v)
		if err != nil {
			return nil, err
		}
		out[k] = dec
	}
	return out, nil
}

const chatClubPrefix = "#gsp!cc_"

// chatClub is /software/chatclubs/club.aspx (ChatClubHandler.js).
func (s *Service) chatClub(w http.ResponseWriter, r *http.Request) {
	q, err := rawQuery(r.URL.RawQuery)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	send := func(text string) { sendText(w, text) }
	ip := web.ClientIP(r)
	switch q["cmd"] {
	case "create", "modify":
		pid, _ := jsParseInt(q["pid"])
		title, ok := q["title"]
		if !ok {
			title = "undefined"
		}
		channel := chatClubPrefix + jsvalue.Number(pid) + "_" + randomID(7)
		verb := "OK_CREATE"
		if q["cmd"] == "modify" {
			channel, verb = q["chan"], "OK_MODIFY"
			// Only the club's own channels: upstream let anyone rewrite any channel.
			if !strings.HasPrefix(channel, chatClubPrefix+jsvalue.Number(pid)+"_") {
				send(`ERR_FAILURE\Internal error`)
				return
			}
		}
		if s.deps.ChatClubs == nil || math.IsNaN(pid) {
			send(`ERR_FAILURE\Internal error`)
			return
		}
		club := ChatClub{Channel: channel, Topic: title, Password: q["privpw"], OwnerProfileID: int64(pid)}
		if err := s.deps.ChatClubs.SaveChatClub(r.Context(), club); err != nil {
			s.rt.Log.Warn("gsa chat club failed", "ip", ip, "channel", channel, "error", err.Error())
			send(`ERR_FAILURE\Internal error`)
			return
		}
		s.rt.Log.Info("gsa chat club saved", "ip", ip, "channel", channel, "profileid", int64(pid))
		out := verb + `\` + channel + `\` + title
		if q["privpw"] != "" {
			out += `\` + q["privpw"]
		}
		send(out)
	case "getpw":
		send(`OK_GETPW\`)
	case "destroy":
		send(`ERR_FAILURE\Failed to delete chat club`)
	default:
		send(`ERR_CLUBLIMIT\You have reached the maximum limit of 5 userrooms`)
	}
}

// imageSize reads an uploaded image's dimensions (BMP, GIF, JPEG, PNG).
func imageSize(data []byte) (int, int, error) {
	if len(data) >= 26 && data[0] == 'B' && data[1] == 'M' {
		w := int32(binary.LittleEndian.Uint32(data[18:22]))
		h := int32(binary.LittleEndian.Uint32(data[22:26]))
		if h < 0 {
			h = -h
		}
		return int(w), int(h), nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	return cfg.Width, cfg.Height, err
}

func firstFile(r *http.Request, limit int64) ([]byte, error) {
	ctype, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(ctype, "multipart/") {
		return nil, errors.New("gsa: not multipart")
	}
	mr := multipart.NewReader(io.LimitReader(r.Body, limit), params["boundary"])
	for {
		part, err := mr.NextPart()
		if err != nil {
			return nil, err
		}
		if part.FileName() == "" {
			continue
		}
		return io.ReadAll(io.LimitReader(part, limit))
	}
}

// picturePost stores a portrait or chat icon (ImglibHandler.PicturePost).
func (s *Service) picturePost(w http.ResponseWriter, r *http.Request, icon bool) {
	q := r.URL.Query()
	ip := web.ClientIP(r)
	pid, pidOK := jsParseInt(q.Get("pid"))
	picnum, picOK := jsParseInt(q.Get("picnum"))
	ok := false
	if pidOK && s.deps.Passwords != nil {
		var err error
		ok, err = s.deps.Passwords.CheckProfilePassword(r.Context(), int64(pid), q.Get("ppass"))
		if err != nil {
			s.rt.Log.Warn("gsa password check failed", "ip", ip, "error", err.Error())
			ok = false
		}
	}
	if !ok {
		s.rt.Log.Info("gsa portrait refused", "ip", ip, "profileid", int64(pid))
		sendText(w, "GSIERR: Credentials invalid")
		return
	}
	data, err := firstFile(r, s.opts.MaxUpload)
	if err != nil || !picOK {
		sendText(w, "GSIERR: error processing image")
		return
	}
	width, height := 96, 96
	if icon {
		width, height = 20, 16
	}
	gw, gh, err := imageSize(data)
	if err != nil {
		sendText(w, "GSIERR: error processing image")
		return
	}
	if gw != width || gh != height {
		sendText(w, "GSIERR: image size must be exactly "+itoa(width)+"x"+itoa(height))
		return
	}
	img := storage.GSAUserImage{ProfileID: int64(pid), PicNum: int(picnum), ChatIcon: icon, FakePath: fakePath(pid, &picnum), Data: data}
	if err := s.deps.Store.GSAPutUserImage(r.Context(), img); err != nil {
		sendText(w, "GSIERR: Failed to save existing image")
		return
	}
	s.rt.Log.Info("gsa portrait stored", "ip", ip, "profileid", img.ProfileID, "picnum", img.PicNum, "icon", icon)
	sendText(w, "GSIOK")
}

func (s *Service) portraitGet(w http.ResponseWriter, r *http.Request, rest string, icon bool) {
	dot := strings.LastIndexByte(rest, '.')
	if dot < 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, err := s.deps.Store.GSAUserImage(r.Context(), rest[:dot], icon)
	s.sendData(w, data, err)
}

func (s *Service) sendData(w http.ResponseWriter, data []byte, err error) {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		w.WriteHeader(http.StatusNotFound)
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(data)
	}
}

// latin1 is Buffer.from(s, "ascii"): the low byte of each UTF-16 unit.
func latin1(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, len(units))
	for i, u := range units {
		out[i] = byte(u)
	}
	return out
}

// userFileStore is ImglibHandler.UserFileStore; like upstream it takes no password.
func (s *Service) userFileStore(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.opts.MaxUpload)
	if err := r.ParseForm(); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	q := r.URL.Query()
	pid, pidOK := jsParseInt(q.Get("pid"))
	name, nameOK := q["fname"]
	data, dataOK := r.PostForm["data"]
	if !dataOK {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !pidOK || !nameOK {
		sendText(w, "GSIERR: Error occured")
		return
	}
	f := storage.GSAUserFile{ProfileID: int64(pid), Name: name[0], FakePath: fakePath(pid, nil) + name[0], Data: latin1(data[0])}
	if err := s.deps.Store.GSAPutUserFile(r.Context(), f); err != nil {
		sendText(w, "GSIERR: Error occured")
		return
	}
	s.rt.Log.Info("gsa user file stored", "ip", web.ClientIP(r), "profileid", f.ProfileID, "file", f.Name, "bytes", len(f.Data))
	sendText(w, "GSIOK")
}

func (s *Service) userFileGet(w http.ResponseWriter, r *http.Request, rest string) {
	data, err := s.deps.Store.GSAUserFile(r.Context(), rest)
	s.sendData(w, data, err)
}

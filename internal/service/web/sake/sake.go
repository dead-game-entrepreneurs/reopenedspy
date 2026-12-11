// Package sake is the GameSpy StorageService (SAKE records and files),
// ported from OpenSpy webservices/StorageService; docs/services/web.md.
package sake

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/soapxml"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Namespaces: requests use NSRequest; CreateRecord answers in NSRequest and
// every other response in NSResponse (with a trailing slash), as upstream.
const (
	NSRequest  = "http://gamespy.net/sake"
	NSResponse = "http://gamespy.net/sake/"
)

// SAKE result strings (modules/Exceptions.py); TableNotFound answers
// RecordNotFound upstream ("trick games into using it anyways").
const (
	ResultSuccess            = "Success"
	ResultRecordNotFound     = "RecordNotFound"
	ResultLoginTicketInvalid = "LoginTicketInvalid"
)

// Sessions resolves GP login tickets (session keys) to profiles.
type Sessions interface {
	// SessionProfile returns the profile and user of a live session key.
	SessionProfile(ctx context.Context, key string) (profileID, userID int64, ok bool, err error)
}

// Store is the storage the service needs (storage.Sake satisfies it).
type Store interface {
	SakeCreateRecord(ctx context.Context, gameID int, table string, ownerID int64, fields map[string]storage.SakeField) (int64, error)
	SakeUpdateRecord(ctx context.Context, gameID int, table string, recordID, ownerID int64, fields map[string]storage.SakeField) error
	SakeDeleteRecord(ctx context.Context, gameID int, table string, recordID, ownerID int64) error
	SakeTableExists(ctx context.Context, gameID int, table string) (bool, error)
	SakeRecords(ctx context.Context, q storage.SakeRecordQuery) ([]storage.SakeRecord, error)
	SakeRateRecord(ctx context.Context, gameID int, table string, recordID, raterID int64, rating int) (storage.SakeRecord, error)
	SakePutFile(ctx context.Context, gameID int, ownerID int64, name string, data []byte) (int64, error)
	SakeFile(ctx context.Context, gameID int, ownerID, fileID int64) (storage.SakeFile, error)
}

// Deps are the service's dependencies.
type Deps struct {
	Sessions Sessions
	Store    Store
}

// FileRecord makes an upload also write a record in the uploader's first
// record of Table: NameField (ascii NameValue) and IDField (int file ID).
type FileRecord struct {
	Table, NameField, NameValue, IDField string
}

// Options configure the service.
type Options struct {
	// FileRecords are per-game upload hooks by game ID (Saints Row 2 upstream).
	FileRecords map[int]FileRecord
	// RecordLimit and NumOwned are GetRecordLimit's fixed answers (5000, 1).
	RecordLimit, NumOwned int
	// MaxBody limits SOAP bodies (default 1 MiB); MaxFile uploads (16 MiB).
	MaxBody, MaxFile int64
}

// Service is the StorageService http.Handler.
type Service struct {
	rt      *service.Runtime
	deps    Deps
	opts    Options
	actions map[string]func(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error)
}

// New returns the service.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	if opts.RecordLimit == 0 {
		opts.RecordLimit = 5000
	}
	if opts.NumOwned == 0 {
		opts.NumOwned = 1
	}
	if opts.MaxBody == 0 {
		opts.MaxBody = 1 << 20
	}
	if opts.MaxFile == 0 {
		opts.MaxFile = 16 << 20
	}
	s := &Service{rt: rt, deps: deps, opts: opts}
	s.actions = map[string]func(context.Context, *http.Request, *soapxml.Element) ([]byte, error){
		"CreateRecord": s.createRecord, "UpdateRecord": s.updateRecord, "DeleteRecord": s.deleteRecord,
		"GetRecordLimit": s.getRecordLimit, "RateRecord": s.rateRecord, "GetSpecificRecords": s.getSpecificRecords,
		"GetMyRecords": s.getMyRecords, "SearchForRecords": s.searchForRecords, "GetRecordCount": s.getRecordCount,
		"GetRandomRecords": s.getRandomRecords("GetRandomRecords"), "GetRandomRecord": s.getRandomRecords("GetRandomRecord"),
	}
	return s
}

// File server paths.
const (
	UploadPath   = "/SakeFileServer/upload.aspx"
	DownloadPath = "/SakeFileServer/download.aspx"
)

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == DownloadPath && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		s.download(w, r)
		return
	case r.URL.Path == UploadPath && r.Method == http.MethodPost:
		s.upload(w, r)
		return
	case r.Method != http.MethodPost:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	action, ok := r.Header["Soapaction"]
	if !ok || len(action) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	body, err := web.ReadBody(r, s.opts.MaxBody)
	if err != nil || !utf8.Valid(body) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	root, err := soapxml.Parse(soapxml.PS3Fix(body))
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	var h func(context.Context, *http.Request, *soapxml.Element) ([]byte, error)
	if name, ok := cutAction(action[0]); ok {
		h = s.actions[name]
	}
	if h == nil {
		s.rt.Log.Debug("sake unhandled action", "ip", web.ClientIP(r), "action", action[0])
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	out, err := h(r.Context(), r, root)
	if err != nil {
		s.rt.Log.Info("sake request failed", "ip", web.ClientIP(r), "action", action[0], "err", err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.Write(out)
}

func cutAction(a string) (string, bool) {
	const prefix = `"http://gamespy.net/sake/`
	if len(a) < len(prefix)+1 || a[:len(prefix)] != prefix || a[len(a)-1] != '"' {
		return "", false
	}
	return a[len(prefix) : len(a)-1], true
}

// sakeError is a SAKEException: answered with its result string.
type sakeError string

func (e sakeError) Error() string { return "sake: " + string(e) }

var errRequest = errors.New("sake: malformed request")

type auth struct {
	profileID int64
	gameID    int
}

// loadAuth checks the login ticket and reads the game ID (InputHelper.LoadAuthInfo).
func (s *Service) loadAuth(ctx context.Context, req *soapxml.Element) (auth, error) {
	lt := req.Child(NSRequest, "loginTicket")
	if lt == nil {
		return auth{}, sakeError(ResultLoginTicketInvalid)
	}
	pid, _, ok, err := s.deps.Sessions.SessionProfile(ctx, lt.Text)
	if err != nil {
		return auth{}, err
	}
	if !ok {
		return auth{}, sakeError(ResultLoginTicketInvalid)
	}
	game, err := gameID(req)
	return auth{profileID: pid, gameID: game}, err
}

func gameID(req *soapxml.Element) (int, error) {
	v, err := req.ChildInt(NSRequest, "gameid")
	if err != nil || v < -1<<31 || v >= 1<<31 {
		return 0, errRequest
	}
	return int(v), nil
}

type response struct {
	env, resp, result *soapxml.Node
	ns                string
}

func newResponse(ns, action string) *response {
	env, body := soapxml.NewEnvelope()
	resp := body.Add(ns, action+"Response")
	return &response{env: env, resp: resp, result: resp.Add(ns, action+"Result"), ns: ns}
}

// finish answers a sakeError with its result; other errors fail the request.
func (r *response) finish(err error) ([]byte, error) {
	var se sakeError
	if errors.As(err, &se) {
		r.result.SetText(string(se))
	} else if err != nil {
		return nil, err
	}
	return soapxml.Marshal(r.env), nil
}

func (s *Service) requireTable(ctx context.Context, a auth, table string) error {
	ok, err := s.deps.Store.SakeTableExists(ctx, a.gameID, table)
	if err != nil {
		return err
	}
	if !ok {
		return sakeError(ResultRecordNotFound)
	}
	return nil
}

func tableID(req *soapxml.Element) (string, error) {
	t := req.Child(NSRequest, "tableid")
	if t == nil {
		return "", errRequest
	}
	return t.Text, nil
}

func recordFields(req *soapxml.Element) (map[string]storage.SakeField, error) {
	values := req.Child(NSRequest, "values")
	if values == nil {
		return nil, errRequest
	}
	out := map[string]storage.SakeField{}
	for _, rf := range values.All(NSRequest, "RecordField") {
		name, f, err := parseRecordField(rf)
		if err != nil {
			return nil, err
		}
		out[name] = f
	}
	return out, nil
}

func fieldNames(req *soapxml.Element) ([]*string, error) {
	fields := req.Child(NSRequest, "fields")
	if fields == nil {
		return nil, errRequest
	}
	var out []*string
	for _, f := range fields.All(NSRequest, "string") {
		if f.HasText {
			out = append(out, &f.Text)
		} else {
			out = append(out, nil)
		}
	}
	return out, nil
}

func (s *Service) createRecord(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
	req := root.Find(NSRequest, "CreateRecord")
	if req == nil {
		return nil, errRequest
	}
	table, err := tableID(req)
	if err != nil {
		return nil, err
	}
	fields, err := recordFields(req)
	if err != nil {
		return nil, err
	}
	res := newResponse(NSRequest, "CreateRecord")
	return res.finish(func() error {
		a, err := s.loadAuth(ctx, req)
		if err != nil {
			return err
		}
		id, err := s.deps.Store.SakeCreateRecord(ctx, a.gameID, table, a.profileID, fields)
		if err != nil {
			return err
		}
		res.result.SetText(ResultSuccess)
		res.resp.AddText(NSRequest, "recordid", strconv.FormatInt(id, 10))
		s.rt.Log.Info("sake record created", "ip", web.ClientIP(r), "profile_id", a.profileID, "game_id", a.gameID, "table", table, "recordid", id)
		return nil
	}())
}

func recordID(req *soapxml.Element) (int64, error) {
	v, err := req.ChildInt(NSRequest, "recordid")
	if err != nil {
		return 0, errRequest
	}
	return v, nil
}

func (s *Service) updateRecord(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
	req := root.Find(NSRequest, "UpdateRecord")
	if req == nil {
		return nil, errRequest
	}
	table, err := tableID(req)
	if err != nil {
		return nil, err
	}
	id, err := recordID(req)
	if err != nil {
		return nil, err
	}
	fields, err := recordFields(req)
	if err != nil {
		return nil, err
	}
	res := newResponse(NSResponse, "UpdateRecord")
	return res.finish(func() error {
		a, err := s.loadAuth(ctx, req)
		if err != nil {
			return err
		}
		if err := s.requireTable(ctx, a, table); err != nil {
			return err
		}
		err = s.deps.Store.SakeUpdateRecord(ctx, a.gameID, table, id, a.profileID, fields)
		if errors.Is(err, storage.ErrNotFound) {
			return sakeError(ResultRecordNotFound)
		}
		if err != nil {
			return err
		}
		res.result.SetText(ResultSuccess)
		s.rt.Log.Info("sake record updated", "ip", web.ClientIP(r), "profile_id", a.profileID, "game_id", a.gameID, "table", table, "recordid", id)
		return nil
	}())
}

func (s *Service) deleteRecord(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
	req := root.Find(NSRequest, "DeleteRecord")
	if req == nil {
		return nil, errRequest
	}
	table, err := tableID(req)
	if err != nil {
		return nil, err
	}
	id, err := recordID(req)
	if err != nil {
		return nil, err
	}
	res := newResponse(NSResponse, "DeleteRecord")
	return res.finish(func() error {
		a, err := s.loadAuth(ctx, req)
		if err != nil {
			return err
		}
		if err := s.requireTable(ctx, a, table); err != nil {
			return err
		}
		err = s.deps.Store.SakeDeleteRecord(ctx, a.gameID, table, id, a.profileID)
		if errors.Is(err, storage.ErrNotFound) {
			return sakeError(ResultRecordNotFound)
		}
		if err != nil {
			return err
		}
		res.result.SetText(ResultSuccess)
		s.rt.Log.Info("sake record deleted", "ip", web.ClientIP(r), "profile_id", a.profileID, "game_id", a.gameID, "table", table, "recordid", id)
		return nil
	}())
}

func (s *Service) getRecordLimit(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
	res := newResponse(NSResponse, "GetRecordLimit")
	res.result.SetText(ResultSuccess)
	res.resp.AddText(NSResponse, "limitPerOwner", strconv.Itoa(s.opts.RecordLimit))
	res.resp.AddText(NSResponse, "numOwned", strconv.Itoa(s.opts.NumOwned))
	return res.finish(nil)
}

func (s *Service) rateRecord(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
	req := root.Find(NSRequest, "RateRecord")
	if req == nil {
		return nil, errRequest
	}
	table, err := tableID(req)
	if err != nil {
		return nil, err
	}
	id, err := recordID(req)
	if err != nil {
		return nil, err
	}
	rating, err := req.ChildInt(NSRequest, "rating")
	if err != nil || rating < 0 || rating > 255 {
		return nil, errRequest
	}
	res := newResponse(NSResponse, "RateRecord")
	return res.finish(func() error {
		a, err := s.loadAuth(ctx, req)
		if err != nil {
			return err
		}
		if err := s.requireTable(ctx, a, table); err != nil {
			return err
		}
		rec, err := s.deps.Store.SakeRateRecord(ctx, a.gameID, table, id, a.profileID, int(rating))
		if errors.Is(err, storage.ErrNotFound) {
			return sakeError(ResultRecordNotFound)
		}
		if err != nil {
			return err
		}
		res.result.SetText(ResultSuccess)
		res.resp.AddText(NSResponse, "numRatings", strconv.Itoa(rec.NumRatings))
		res.resp.AddText(NSResponse, "averageRating", PyFloat(rec.AverageRating))
		s.rt.Log.Debug("sake record rated", "ip", web.ClientIP(r), "profile_id", a.profileID, "game_id", a.gameID, "table", table, "recordid", id)
		return nil
	}())
}

// writeRecords appends <values> rows (InputHelper.serializeResults).
func writeRecords(resp *soapxml.Node, fields []*string, records []storage.SakeRecord) {
	values := resp.Add(NSResponse, "values")
	for i, rec := range records {
		row := values.Add(NSResponse, "ArrayOfRecordValue")
		for _, name := range fields {
			if name == nil {
				continue
			}
			lit := func(typ, text string) {
				rv := row.Add(NSResponse, "RecordValue")
				rv.AddText(NSResponse, "name", *name)
				rv.Add(NSResponse, typ).AddText(NSResponse, "value", text)
			}
			switch *name {
			case "ownerid":
				lit("intValue", strconv.FormatInt(rec.OwnerID, 10))
			case "tableid":
				lit("intValue", rec.Table)
			case "recordid":
				lit("intValue", strconv.FormatInt(rec.RecordID, 10))
			case "row":
				lit("intValue", strconv.Itoa(i+1))
			default:
				f, ok := rec.Fields[*name]
				if ok {
					lit(elementFor(f.Type), formatValue(f))
					continue
				}
				switch *name {
				case "num_ratings":
					lit("intValue", strconv.Itoa(rec.NumRatings))
				case "average_rating":
					lit("floatValue", PyFloat(rec.AverageRating))
				case "my_rating":
					lit("intValue", strconv.Itoa(rec.MyRating))
				}
			}
		}
	}
}

func (s *Service) getMyRecords(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
	req := root.Find(NSRequest, "GetMyRecords")
	if req == nil {
		return nil, errRequest
	}
	table, err := tableID(req)
	if err != nil {
		return nil, err
	}
	fields, err := fieldNames(req)
	if err != nil {
		return nil, err
	}
	res := newResponse(NSResponse, "GetMyRecords")
	return res.finish(func() error {
		a, err := s.loadAuth(ctx, req)
		if err != nil {
			return err
		}
		if err := s.requireTable(ctx, a, table); err != nil {
			return err
		}
		recs, err := s.deps.Store.SakeRecords(ctx, storage.SakeRecordQuery{GameID: a.gameID, Table: table, OwnerIDs: []int64{a.profileID}, RaterID: a.profileID})
		if err != nil {
			return err
		}
		res.result.SetText(ResultSuccess)
		writeRecords(res.resp, fields, recs)
		return nil
	}())
}

func intList(req *soapxml.Element, name string) ([]int64, bool, error) {
	list := req.Child(NSRequest, name)
	if list == nil {
		return nil, false, nil
	}
	var out []int64
	for _, e := range list.All(NSRequest, "int") {
		v, err := soapxml.Int(e.Text)
		if err != nil {
			return nil, true, errRequest
		}
		out = append(out, v)
	}
	return out, true, nil
}

func (s *Service) getSpecificRecords(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
	req := root.Find(NSRequest, "GetSpecificRecords")
	if req == nil {
		return nil, errRequest
	}
	table, err := tableID(req)
	if err != nil {
		return nil, err
	}
	ids, present, err := intList(req, "recordids")
	if err != nil || !present {
		return nil, errRequest
	}
	fields, err := fieldNames(req)
	if err != nil {
		return nil, err
	}
	res := newResponse(NSResponse, "GetSpecificRecords")
	return res.finish(func() error {
		a, err := s.loadAuth(ctx, req)
		if err != nil {
			return err
		}
		if err := s.requireTable(ctx, a, table); err != nil {
			return err
		}
		var recs []storage.SakeRecord
		if len(ids) > 0 {
			recs, err = s.deps.Store.SakeRecords(ctx, storage.SakeRecordQuery{GameID: a.gameID, Table: table, RecordIDs: ids, RaterID: a.profileID})
			if err != nil {
				return err
			}
		}
		res.result.SetText(ResultSuccess)
		writeRecords(res.resp, fields, recs)
		return nil
	}())
}

// query reads filter, sort, offset, max and ownerids.
type query struct {
	filter *Filter
	sort   []SortKey
	offset *int64
	max    *int64
	owners []int64
}

func readQuery(req *soapxml.Element) (query, error) {
	var q query
	var err error
	if f := req.Child(NSRequest, "filter"); f != nil && f.HasText {
		if q.filter, err = ParseFilter(f.Text); err != nil {
			return q, err
		}
	}
	if f := req.Child(NSRequest, "sort"); f != nil && f.HasText {
		q.sort = ParseSort(f.Text)
	}
	for name, dst := range map[string]**int64{"offset": &q.offset, "max": &q.max} {
		if e := req.Child(NSRequest, name); e != nil {
			v, err := soapxml.Int(e.Text)
			if err != nil {
				return q, errRequest
			}
			*dst = &v
		}
	}
	q.owners, _, err = intList(req, "ownerids")
	return q, err
}

// run applies the query to the table as upstream's aggregation pipeline.
func (s *Service) run(ctx context.Context, a auth, table string, q query) ([]storage.SakeRecord, error) {
	recs, err := s.deps.Store.SakeRecords(ctx, storage.SakeRecordQuery{GameID: a.gameID, Table: table, OwnerIDs: q.owners, RaterID: a.profileID})
	if err != nil {
		return nil, err
	}
	if q.filter != nil {
		recs = slices.DeleteFunc(recs, func(r storage.SakeRecord) bool { return !q.filter.Match(r) })
	}
	if len(q.sort) > 0 {
		slices.SortStableFunc(recs, func(x, y storage.SakeRecord) int { return lessBySort(q.sort, x, y) })
	}
	if q.offset != nil {
		if *q.offset < 0 {
			return nil, errRequest
		}
		recs = recs[min(int(*q.offset), len(recs)):]
	}
	if q.max != nil {
		if *q.max <= 0 {
			return nil, errRequest
		}
		recs = recs[:min(int(*q.max), len(recs))]
	}
	return recs, nil
}

func (s *Service) searchForRecords(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
	req := root.Find(NSRequest, "SearchForRecords")
	if req == nil {
		return nil, errRequest
	}
	table, err := tableID(req)
	if err != nil {
		return nil, err
	}
	fields, err := fieldNames(req)
	if err != nil {
		return nil, err
	}
	q, err := readQuery(req)
	if err != nil {
		return nil, err
	}
	res := newResponse(NSResponse, "SearchForRecords")
	res.result.SetText(ResultSuccess)
	return res.finish(func() error {
		a, err := s.loadAuth(ctx, req)
		if err != nil {
			return err
		}
		if err := s.requireTable(ctx, a, table); err != nil {
			return err
		}
		recs, err := s.run(ctx, a, table, q)
		if err != nil {
			return err
		}
		writeRecords(res.resp, fields, recs)
		return nil
	}())
}

func (s *Service) getRecordCount(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
	req := root.Find(NSRequest, "GetRecordCount")
	if req == nil {
		return nil, errRequest
	}
	table, err := tableID(req)
	if err != nil {
		return nil, err
	}
	q, err := readQuery(req)
	if err != nil {
		return nil, err
	}
	q.offset, q.max, q.sort = nil, nil, nil
	res := newResponse(NSResponse, "GetRecordCount")
	return res.finish(func() error {
		a, err := s.loadAuth(ctx, req)
		if err != nil {
			return err
		}
		if err := s.requireTable(ctx, a, table); err != nil {
			return err
		}
		recs, err := s.run(ctx, a, table, q)
		if err != nil {
			return err
		}
		res.result.SetText(ResultSuccess)
		res.resp.AddText(NSResponse, "count", strconv.Itoa(len(recs)))
		return nil
	}())
}

// getRandomRecords answers GetRandomRecords (upstream's stub: an empty
// Success) and the SDK's GetRandomRecord with random matching records.
func (s *Service) getRandomRecords(action string) func(context.Context, *http.Request, *soapxml.Element) ([]byte, error) {
	return func(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
		res := newResponse(NSResponse, action)
		res.result.SetText(ResultSuccess)
		req := root.Find(NSRequest, action)
		table, terr := tableID(req)
		fields, ferr := fieldNames(req)
		game, gerr := gameID(req)
		if req == nil || errors.Join(terr, ferr, gerr) != nil {
			res.resp.Add(NSResponse, "values")
			return res.finish(nil)
		}
		q, err := readQuery(req)
		if err != nil {
			return nil, err
		}
		limit := int64(1)
		if action == "GetRandomRecords" && q.max != nil && *q.max > 0 {
			limit = *q.max
		}
		q.offset, q.max, q.sort = nil, nil, nil
		recs, err := s.run(ctx, auth{gameID: game}, table, q)
		if err != nil {
			return nil, err
		}
		rand.Shuffle(len(recs), func(i, j int) { recs[i], recs[j] = recs[j], recs[i] })
		writeRecords(res.resp, fields, recs[:min(int(limit), len(recs))])
		return res.finish(nil)
	}
}

func queryInt(q url.Values, name string) (int64, bool, error) {
	v, ok := q[name]
	if !ok || len(v) == 0 {
		return 0, false, nil
	}
	n, err := soapxml.Int(v[0])
	return n, true, err
}

func (s *Service) upload(w http.ResponseWriter, r *http.Request) {
	fail := func(status int) {
		w.Header().Set("Sake-File-Result", "0")
		w.WriteHeader(status)
	}
	q := r.URL.Query()
	ctype, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ctype != "multipart/form-data" || params["boundary"] == "" {
		fail(http.StatusBadRequest)
		return
	}
	mr := multipart.NewReader(http.MaxBytesReader(w, r.Body, s.opts.MaxFile), params["boundary"])
	var name string
	var data []byte
	seen := map[string]bool{}
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		b, err := readAll(part, s.opts.MaxFile)
		if err != nil {
			fail(http.StatusInternalServerError)
			return
		}
		if n := part.FormName(); n != "boundary" {
			if !seen[n] {
				seen[n] = true
				if name != n {
					name, data = n, b
				}
			}
		}
	}
	if len(seen) == 0 {
		fail(http.StatusInternalServerError)
		return
	}
	game, gok, gerr := queryInt(q, "gameid")
	pid, pok, perr := queryInt(q, "pid")
	if gerr != nil || perr != nil {
		fail(http.StatusInternalServerError)
		return
	}
	if !gok || !pok {
		fail(http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	id, err := s.deps.Store.SakePutFile(ctx, int(game), pid, name, data)
	if err != nil {
		s.rt.Log.Warn("sake upload failed", "ip", web.ClientIP(r), "err", err.Error())
		fail(http.StatusInternalServerError)
		return
	}
	s.rt.Log.Info("sake file uploaded", "ip", web.ClientIP(r), "profile_id", pid, "game_id", game, "fileid", id, "bytes", len(data))
	if hook, ok := s.opts.FileRecords[int(game)]; ok {
		if err := s.fileRecord(ctx, hook, int(game), pid, id); err != nil {
			s.rt.Log.Warn("sake upload hook failed", "game_id", game, "profile_id", pid, "err", err.Error())
		}
	}
	w.Header().Set("Sake-File-Id", strconv.FormatInt(id, 10))
	w.Header().Set("Sake-File-Result", "1")
	w.WriteHeader(http.StatusOK)
}

// fileRecord ports SaintsRow2Hooks.OnUploadFile.
func (s *Service) fileRecord(ctx context.Context, h FileRecord, game int, pid, fileID int64) error {
	fields := map[string]storage.SakeField{
		h.NameField: {Type: "ascii", Value: h.NameValue},
		h.IDField:   {Type: "int", Value: strconv.FormatInt(fileID, 10)},
	}
	recs, err := s.deps.Store.SakeRecords(ctx, storage.SakeRecordQuery{GameID: game, Table: h.Table, OwnerIDs: []int64{pid}})
	if err != nil {
		return err
	}
	if len(recs) > 0 {
		return s.deps.Store.SakeUpdateRecord(ctx, game, h.Table, recs[0].RecordID, pid, fields)
	}
	_, err = s.deps.Store.SakeCreateRecord(ctx, game, h.Table, pid, fields)
	return err
}

func (s *Service) download(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	game, gok, gerr := queryInt(q, "gameid")
	pid, pok, perr := queryInt(q, "pid")
	fid, fok, ferr := queryInt(q, "fileid")
	if errors.Join(gerr, perr, ferr) != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !gok || !pok || !fok {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f, err := s.deps.Store.SakeFile(r.Context(), int(game), pid, fid)
	if errors.Is(err, storage.ErrNotFound) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	s.rt.Log.Debug("sake file downloaded", "ip", web.ClientIP(r), "profile_id", pid, "game_id", game, "fileid", fid)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+f.Name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(f.Data)))
	w.Write(f.Data)
}

func readAll(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = web.ErrTooLarge
	}
	return b, err
}

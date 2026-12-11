// Package competition is the GameSpy CompetitionService (ATLAS sessions
// and reports), ported from OpenSpy webservices/CompetitionService.
package competition

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gscert"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/soapxml"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// NS is the competition namespace of requests and responses.
const NS = "http://gamespy.net/competition/"

// Result codes (SCServiceResult, modules/Exceptions.py).
const (
	ResultOK            = 0
	ResultReportInvalid = 7
	ResultAuthInvalid   = 8
	ResultServerError   = 9
)

// Store is the storage the service needs (storage.Sake satisfies it).
type Store interface {
	CompetitionCreateSession(ctx context.Context, s storage.CompetitionSession) error
	CompetitionSetIntention(ctx context.Context, csid string, gameID int, profileID int64, authoritative int, newCCID string) (string, error)
	CompetitionSubmitReport(ctx context.Context, r storage.CompetitionReport) error
}

// Deps are the service's dependencies.
type Deps struct {
	Store Store
}

// Options configure the service.
type Options struct {
	// CertificateKey verifies login certificates (the AuthService's key).
	CertificateKey *rsa.PublicKey
	// MaxBody limits request bodies (default 1 MiB).
	MaxBody int64
}

// Service is the CompetitionService http.Handler.
type Service struct {
	rt   *service.Runtime
	deps Deps
	opts Options
}

// New returns the service.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	if opts.MaxBody == 0 {
		opts.MaxBody = 1 << 20
	}
	return &Service{rt: rt, deps: deps, opts: opts}
}

// resultError is a CompetitionException: answered with its result code.
type resultError int

func (e resultError) Error() string { return "competition: result " + strconv.Itoa(int(e)) }

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	action, ok := r.Header["Soapaction"]
	if !ok || len(action) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	body, err := web.ReadBody(r, s.opts.MaxBody)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	ctx := r.Context()
	var out []byte
	if action[0] == `"`+NS+`SubmitReport"` {
		out, err = s.submitReport(ctx, r, body)
	} else {
		var root *soapxml.Element
		if !utf8.Valid(body) {
			err = errors.New("competition: invalid UTF-8")
		} else {
			root, err = soapxml.Parse(body)
		}
		if err == nil {
			switch action[0] {
			case `"` + NS + `CreateSession"`:
				out, err = s.createSession(ctx, r, root, false)
			case `"` + NS + `CreateMatchlessSession"`:
				out, err = s.createSession(ctx, r, root, true)
			case `"` + NS + `SetReportIntention"`:
				out, err = s.setReportIntention(ctx, r, root)
			case `"` + NS + `CheckProfileOnBanList"`:
				out, err = checkBanList(root)
			default:
				s.rt.Log.Debug("competition unhandled action", "ip", web.ClientIP(r), "action", action[0])
			}
		}
	}
	if err != nil {
		s.rt.Log.Info("competition request failed", "ip", web.ClientIP(r), "action", action[0], "err", err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	if out == nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.Write(out)
}

type response struct {
	env, result, code *soapxml.Node
}

func newResponse(resp, result string) *response {
	env, body := soapxml.NewEnvelope()
	res := body.Add(NS, resp).Add(NS, result)
	return &response{env: env, result: res, code: res.Add(NS, "result")}
}

// finish answers a resultError with its code; other errors fail the request.
func (r *response) finish(err error) ([]byte, error) {
	var re resultError
	switch {
	case err == nil:
		r.code.SetText("0")
	case errors.As(err, &re):
		r.code.SetText(strconv.Itoa(int(re)))
	default:
		return nil, err
	}
	return soapxml.Marshal(r.env), nil
}

var errMissing = resultError(ResultServerError)

func childInt(e *soapxml.Element, name string) (int, error) {
	c := e.Child(NS, name)
	if c == nil {
		return 0, errMissing
	}
	v, err := soapxml.Int(c.Text)
	if err != nil || v < math.MinInt32 || v > math.MaxInt32 {
		return 0, errors.New("competition: bad integer " + name)
	}
	return int(v), nil
}

// NewObjectID returns a MongoDB-style ID (24 hex digits) as upstream's csid/ccid.
func NewObjectID(now time.Time) string {
	var b [12]byte
	binary.BigEndian.PutUint32(b[:4], uint32(now.Unix()))
	rand.Read(b[4:])
	return hex.EncodeToString(b[:])
}

func validObjectID(id string) bool {
	if len(id) != 24 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// Certificate is the identity read from a verified login certificate.
type Certificate struct {
	ProfileID, UserID        int64
	PartnerCode, NamespaceID int
	ProfileNick, UniqueNick  string
}

// ParseCertificate reads and verifies a <certificate> (modules/InputHelper.py).
func ParseCertificate(node *soapxml.Element, key *rsa.PublicKey) (Certificate, error) {
	invalid := resultError(ResultAuthInvalid)
	var c gscert.Certificate
	var out Certificate
	nums := map[string]*uint32{
		"profileid": &c.ProfileID, "userid": &c.UserID, "partnercode": &c.PartnerCode,
		"namespaceid": &c.NamespaceID, "expiretime": &c.Expire,
	}
	for _, name := range []string{"profileid", "userid", "partnercode", "namespaceid", "expiretime"} {
		n := node.Child(NS, name)
		if n == nil {
			return out, invalid
		}
		v, err := soapxml.Int(n.Text)
		if err != nil || v < 0 || v > math.MaxUint32 {
			return out, errors.New("competition: bad certificate " + name)
		}
		*nums[name] = uint32(v)
	}
	texts := map[string]*string{"profilenick": &c.ProfileNick, "uniquenick": &c.UniqueNick, "cdkeyhash": &c.CDKeyHash}
	for _, name := range []string{"profilenick", "uniquenick", "cdkeyhash"} {
		n := node.Child(NS, name)
		if n == nil {
			return out, invalid
		}
		*texts[name] = n.Text
	}
	hexes := map[string]*[]byte{"peerkeymodulus": &c.PeerModulus, "peerkeyexponent": &c.PeerExponent, "serverdata": &c.ServerData, "signature": &c.Signature}
	for _, name := range []string{"peerkeymodulus", "peerkeyexponent", "serverdata", "signature"} {
		n := node.Child(NS, name)
		if n == nil {
			return out, invalid
		}
		b, err := hex.DecodeString(n.Text)
		if err != nil {
			return out, errors.New("competition: bad certificate " + name)
		}
		*hexes[name] = b
	}
	for _, name := range []string{"length", "version"} {
		n := node.Child(NS, name)
		if n == nil {
			return out, invalid
		}
		v, err := soapxml.Int(n.Text)
		if err != nil || v < 0 || v > math.MaxUint32 {
			return out, errors.New("competition: bad certificate " + name)
		}
		if name == "length" {
			c.Length = uint32(v)
		} else {
			c.Version = uint32(v)
		}
	}
	if !c.Verify(key) {
		return out, invalid
	}
	return Certificate{
		ProfileID: int64(c.ProfileID), UserID: int64(c.UserID), PartnerCode: int(c.PartnerCode),
		NamespaceID: int(c.NamespaceID), ProfileNick: c.ProfileNick, UniqueNick: c.UniqueNick,
	}, nil
}

func (s *Service) createSession(ctx context.Context, r *http.Request, root *soapxml.Element, matchless bool) ([]byte, error) {
	name, resp, result := "CreateSession", "CreateSessionResponse", "CreateSessionResult"
	if matchless {
		name, resp, result = "CreateMatchlessSession", "CreateMatchlessResponse", "CreateMatchlessResult"
	}
	res := newResponse(resp, result)
	err := func() error {
		req := root.Find(NS, name)
		if req == nil {
			return errMissing
		}
		certNode := req.Child(NS, "certificate")
		if certNode == nil {
			return errMissing
		}
		gameID, err := childInt(req, "gameid")
		if err != nil {
			return err
		}
		var platform *int
		if req.Child(NS, "platformid") != nil {
			p, err := childInt(req, "platformid")
			if err != nil {
				return err
			}
			platform = &p
		}
		cert, err := ParseCertificate(certNode, s.opts.CertificateKey)
		if err != nil {
			return err
		}
		now := s.rt.Now()
		csid := NewObjectID(now)
		if err := s.deps.Store.CompetitionCreateSession(ctx, storage.CompetitionSession{
			CSID: csid, GameID: gameID, ProfileID: cert.ProfileID, PlatformID: platform, Matchless: matchless,
		}); err != nil {
			return err
		}
		res.result.AddText(NS, "csid", csid)
		ccid, err := s.deps.Store.CompetitionSetIntention(ctx, csid, gameID, cert.ProfileID, 0, NewObjectID(now))
		if err != nil {
			return err
		}
		res.result.AddText(NS, "ccid", ccid)
		s.rt.Log.Info("competition session created", "ip", web.ClientIP(r), "user", cert.UniqueNick,
			"profile_id", cert.ProfileID, "game_id", gameID, "csid", csid, "matchless", matchless)
		return nil
	}()
	return res.finish(err)
}

func (s *Service) setReportIntention(ctx context.Context, r *http.Request, root *soapxml.Element) ([]byte, error) {
	res := newResponse("SetReportIntentionResponse", "SetReportIntentionResult")
	err := func() error {
		req := root.Find(NS, "SetReportIntention")
		if req == nil {
			return errMissing
		}
		certNode := req.Child(NS, "certificate")
		csidNode := req.Child(NS, "csid")
		if certNode == nil || csidNode == nil || req.Child(NS, "ccid") == nil {
			return errMissing
		}
		authoritative, err := childInt(req, "authoritative")
		if err != nil {
			return err
		}
		gameID, err := childInt(req, "gameid")
		if err != nil {
			return err
		}
		cert, err := ParseCertificate(certNode, s.opts.CertificateKey)
		if err != nil {
			return err
		}
		if !validObjectID(csidNode.Text) {
			return errors.New("competition: invalid csid")
		}
		ccid, err := s.deps.Store.CompetitionSetIntention(ctx, csidNode.Text, gameID, cert.ProfileID, authoritative, NewObjectID(s.rt.Now()))
		if err != nil {
			return err
		}
		res.result.AddText(NS, "ccid", ccid)
		s.rt.Log.Debug("competition report intention", "ip", web.ClientIP(r), "profile_id", cert.ProfileID, "csid", csidNode.Text)
		return nil
	}()
	return res.finish(err)
}

// soapRecord returns the DIME record holding the SOAP request.
func soapRecord(body []byte) ([]DIMERecord, *soapxml.Element, error) {
	var firstErr error
	for _, upstream := range []bool{false, true} {
		recs, err := ParseDIME(body, upstream)
		if err == nil && len(recs) > 0 {
			var root *soapxml.Element
			root, err = soapxml.Parse(recs[0].Data)
			if err == nil {
				return recs, root, nil
			}
		}
		if err == nil {
			err = errors.New("competition: no DIME records")
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return nil, nil, firstErr
}

func (s *Service) submitReport(ctx context.Context, r *http.Request, body []byte) ([]byte, error) {
	res := newResponse("SubmitReportResponse", "SubmitReportResult")
	err := func() error {
		recs, root, err := soapRecord(body)
		if err != nil {
			return err
		}
		req := root.Find(NS, "SubmitReport")
		if req == nil {
			return errMissing
		}
		certNode := req.Child(NS, "certificate")
		csidNode := req.Child(NS, "csid")
		ccidNode := req.Child(NS, "ccid")
		if certNode == nil || csidNode == nil || ccidNode == nil {
			return errMissing
		}
		authoritative, err := childInt(req, "authoritative")
		if err != nil {
			return err
		}
		gameID, err := childInt(req, "gameid")
		if err != nil {
			return err
		}
		if len(recs) < 2 {
			return errors.New("competition: report attachment missing")
		}
		report, err := ParseReport(recs[1].Data)
		if err != nil {
			return err
		}
		cert, err := ParseCertificate(certNode, s.opts.CertificateKey)
		if err != nil {
			return err
		}
		if !validObjectID(csidNode.Text) {
			return errors.New("competition: invalid csid")
		}
		data, err := json.Marshal(report)
		if err != nil {
			return err
		}
		err = s.deps.Store.CompetitionSubmitReport(ctx, storage.CompetitionReport{
			CSID: csidNode.Text, CCID: ccidNode.Text, ProfileID: cert.ProfileID, GameID: gameID,
			Authoritative: authoritative, Report: data,
		})
		if errors.Is(err, storage.ErrNotFound) {
			return resultError(ResultReportInvalid)
		}
		if err != nil {
			return err
		}
		s.rt.Log.Info("competition report submitted", "ip", web.ClientIP(r), "user", cert.UniqueNick,
			"profile_id", cert.ProfileID, "game_id", gameID, "csid", csidNode.Text, "authoritative", authoritative)
		return nil
	}()
	return res.finish(err)
}

func checkBanList(root *soapxml.Element) ([]byte, error) {
	req := root.Find(NS, "CheckProfileOnBanList")
	if req == nil {
		return nil, errors.New("competition: missing CheckProfileOnBanList")
	}
	profile := req.Child(NS, "HostProfileId")
	platform := req.Child(NS, "HostPlatformId")
	if profile == nil || platform == nil {
		return nil, errors.New("competition: missing ban list parameters")
	}
	env, body := soapxml.NewEnvelope()
	res := body.Add(NS, "CheckProfileOnBanListResponse").Add(NS, "CheckProfileOnBanListResult")
	res.AddText(NS, "result", "0")
	cfg := res.Add(NS, "UserConfig")
	cfg.AddText(NS, "ProfileID", profile.Text)
	cfg.AddText(NS, "PlatformID", platform.Text)
	cfg.AddText(NS, "IsBanned", "false")
	return soapxml.Marshal(env), nil
}

// Package auth is the GameSpy AuthService (SOAP login returning a signed
// certificate), ported from OpenSpy webservices/AuthService.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gscert"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/soapxml"
)

// NS is the AuthService namespace of requests and responses.
const NS = "http://gamespy.net/AuthService/"

// Response codes (modules/ResponseCode.py).
const (
	CodeSuccess         = 0
	CodeUserNotFound    = 2
	CodeInvalidPassword = 3
	CodeInvalidProfile  = 4
	CodeServerError     = 7
)

// Errors an Accounts implementation returns for the matching response codes.
var (
	ErrNoSuchUser  = errors.New("auth: no such user")
	ErrBadPassword = errors.New("auth: invalid credentials")
	ErrBadProfile  = errors.New("auth: invalid profile")
)

// Login is a successful login: the profile and the new session's expiry.
type Login struct {
	ProfileID, UserID        int64
	PartnerCode, NamespaceID int
	Nick, UniqueNick         string
	ExpiresAt                time.Time
}

// Accounts authenticates profiles; the accounts service implements it.
type Accounts interface {
	// LoginNick checks nick+email in namespace/partner and the plaintext password.
	LoginNick(ctx context.Context, nick, email string, namespaceID, partnerCode int, password string) (Login, error)
	// LoginUniqueNick checks a unique nick in namespace/partner and the password.
	LoginUniqueNick(ctx context.Context, uniqueNick string, namespaceID, partnerCode int, password string) (Login, error)
	// LoginAuthToken redeems a token from IssueAuthToken with its challenge.
	LoginAuthToken(ctx context.Context, token, challenge string) (Login, error)
	// IssueAuthToken creates a pre-auth token for a profile.
	IssueAuthToken(ctx context.Context, profileID int64, expiresIn time.Duration) (token, challenge string, err error)
}

// Deps are the service's dependencies.
type Deps struct {
	Accounts Accounts
}

// Options configure the service.
type Options struct {
	// SigningKey signs certificates and decrypts passwords (required).
	SigningKey *rsa.PrivateKey
	// PeerKey is the key pair given to clients in certificates (required).
	PeerKey *rsa.PrivateKey
	// AuthTokenExpiry is LoginPs3Cert's token lifetime (default 3600s).
	AuthTokenExpiry time.Duration
	// PS3ProfileID is the profile LoginPs3Cert logs in (0 answers code 2).
	PS3ProfileID int64
	// MaxBody limits request bodies (default 64 KiB).
	MaxBody int64
}

// Service is the AuthService http.Handler.
type Service struct {
	rt    *service.Runtime
	deps  Deps
	opts  Options
	peer  gscert.PeerKey
	actor map[string]handler
}

type handler func(ctx context.Context, r *http.Request, req *soapxml.Element) []byte

// New returns the service.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	if opts.AuthTokenExpiry == 0 {
		opts.AuthTokenExpiry = time.Hour
	}
	if opts.MaxBody == 0 {
		opts.MaxBody = 64 << 10
	}
	s := &Service{rt: rt, deps: deps, opts: opts}
	if opts.PeerKey != nil {
		s.peer = gscert.NewPeerKey(opts.PeerKey)
	}
	s.actor = map[string]handler{
		`"` + NS + `LoginUniqueNick"`: s.loginUniqueNick,
		`"` + NS + `LoginProfile"`:    s.loginProfile,
		`"` + NS + `LoginRemoteAuth"`: s.loginRemoteAuth,
		`"` + NS + `LoginPs3Cert"`:    s.loginPs3Cert,
	}
	return s
}

// PublicKey is the certificate verification key (for the competition service).
func (s *Service) PublicKey() *rsa.PublicKey {
	if s.opts.SigningKey == nil {
		return nil
	}
	return &s.opts.SigningKey.PublicKey
}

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
	var root *soapxml.Element
	if utf8.Valid(body) {
		root, _ = soapxml.Parse(soapxml.PS3Fix(body))
	}
	h := s.actor[action[0]]
	if h == nil {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	out := h(r.Context(), r, root)
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.Write(out)
}

// result builds <LoginXResult> with responseCode first, as upstream does.
type result struct {
	env, node *soapxml.Node
	code      *soapxml.Node
}

func newResult(name string) *result {
	env, body := soapxml.NewEnvelope()
	node := body.Add(NS, name)
	return &result{env: env, node: node, code: node.Add(NS, "responseCode")}
}

func (res *result) finish(code int) []byte {
	res.code.SetText(strconv.Itoa(code))
	return soapxml.Marshal(res.env)
}

func errorCode(err error) int {
	switch {
	case errors.Is(err, ErrNoSuchUser):
		return CodeUserNotFound
	case errors.Is(err, ErrBadPassword):
		return CodeInvalidPassword
	case errors.Is(err, ErrBadProfile):
		return CodeInvalidProfile
	}
	return CodeServerError
}

var errRequest = errors.New("auth: malformed request")

// request returns the action element and reads common fields.
func requestRoot(root *soapxml.Element, name string) (*soapxml.Element, error) {
	req := root.Find(NS, name)
	if req == nil {
		return nil, errRequest
	}
	return req, nil
}

func text(req *soapxml.Element, name string) (string, error) {
	c := req.Child(NS, name)
	if c == nil {
		return "", errRequest
	}
	return c.Text, nil
}

func number(req *soapxml.Element, name string) (int, error) {
	v, err := req.ChildInt(NS, name)
	if err != nil || v < math.MinInt32 || v > math.MaxInt32 {
		return 0, errRequest
	}
	return int(v), nil
}

// partner applies upstream's fix for games sending a product ID (>1000).
func partner(code int) int {
	if code > 1000 {
		return 0
	}
	return code
}

func (s *Service) password(req *soapxml.Element) (string, error) {
	pw := req.Child(NS, "password")
	v := pw.Child(NS, "Value")
	if v == nil || s.opts.SigningKey == nil {
		return "", errRequest
	}
	plain, err := gscert.DecryptPassword(s.opts.SigningKey, v.Text)
	if err == nil && !utf8.ValidString(plain) {
		err = errRequest
	}
	return plain, err
}

func (s *Service) allow(r *http.Request) bool {
	return s.rt.Access == nil || s.rt.Access.AllowAuthentication(web.ClientIP(r))
}

// withSlot runs a password check inside the access policy's hash slots.
func (s *Service) withSlot(ctx context.Context, op func() (Login, error)) (Login, error) {
	if s.rt.Access != nil {
		release, err := s.rt.Access.HashSlot(ctx)
		if err != nil {
			return Login{}, err
		}
		defer release()
	}
	return op()
}

func (s *Service) loginProfile(ctx context.Context, r *http.Request, root *soapxml.Element) []byte {
	res := newResult("LoginProfileResult")
	login, err := func() (Login, error) {
		req, err := requestRoot(root, "LoginProfile")
		if err != nil {
			return Login{}, err
		}
		nick, err1 := text(req, "profilenick")
		email, err2 := text(req, "email")
		pc, err3 := number(req, "partnercode")
		ns, err4 := number(req, "namespaceid")
		if err := errors.Join(err1, err2, err3, err4); err != nil {
			return Login{}, err
		}
		pw, err := s.password(req)
		if err != nil {
			return Login{}, err
		}
		if !s.allow(r) {
			return Login{}, errors.New("auth: rate limited")
		}
		return s.withSlot(ctx, func() (Login, error) {
			return s.deps.Accounts.LoginNick(ctx, nick, email, ns, partner(pc), pw)
		})
	}()
	return s.finishLogin(r, res, "LoginProfile", login, err)
}

func (s *Service) loginUniqueNick(ctx context.Context, r *http.Request, root *soapxml.Element) []byte {
	res := newResult("LoginUniqueNickResult")
	login, err := func() (Login, error) {
		req, err := requestRoot(root, "LoginUniqueNick")
		if err != nil {
			return Login{}, err
		}
		nick, err1 := text(req, "uniquenick")
		pc, err2 := number(req, "partnercode")
		ns, err3 := number(req, "namespaceid")
		if err := errors.Join(err1, err2, err3); err != nil {
			return Login{}, err
		}
		pw, err := s.password(req)
		if err != nil {
			return Login{}, err
		}
		if !s.allow(r) {
			return Login{}, errors.New("auth: rate limited")
		}
		return s.withSlot(ctx, func() (Login, error) {
			return s.deps.Accounts.LoginUniqueNick(ctx, nick, ns, partner(pc), pw)
		})
	}()
	return s.finishLogin(r, res, "LoginUniqueNick", login, err)
}

func (s *Service) loginRemoteAuth(ctx context.Context, r *http.Request, root *soapxml.Element) []byte {
	res := newResult("LoginRemoteAuthResult")
	login, err := func() (Login, error) {
		req, err := requestRoot(root, "LoginRemoteAuth")
		if err != nil {
			return Login{}, err
		}
		token, err1 := text(req, "authtoken")
		challenge, err2 := text(req, "challenge")
		if err := errors.Join(err1, err2); err != nil {
			return Login{}, err
		}
		return s.deps.Accounts.LoginAuthToken(ctx, token, challenge)
	}()
	return s.finishLogin(r, res, "LoginRemoteAuth", login, err)
}

func (s *Service) finishLogin(r *http.Request, res *result, action string, login Login, err error) []byte {
	ip := web.ClientIP(r)
	if err == nil {
		err = s.writeCertificate(res.node, login)
	}
	if err != nil {
		code := errorCode(err)
		s.rt.Log.Info("auth login failed", "action", action, "ip", ip, "code", code)
		return res.finish(code)
	}
	s.rt.Log.Info("auth login", "action", action, "ip", ip, "user", login.UniqueNick, "nick", login.Nick, "profile_id", login.ProfileID)
	return res.finish(CodeSuccess)
}

func u32(v int64) (uint32, error) {
	if v < 0 || v > math.MaxUint32 {
		return 0, errors.New("auth: value out of range")
	}
	return uint32(v), nil
}

// cdKeyHash is upstream's fixed MD5("") in upper case (CryptoWriter.py).
const cdKeyHash = "D41D8CD98F00B204E9800998ECF8427E"

// writeCertificate appends <peerkeyprivate> and <certificate> (CryptoWriter.WriteSignature).
func (s *Service) writeCertificate(node *soapxml.Node, l Login) error {
	if s.opts.SigningKey == nil || s.opts.PeerKey == nil {
		return errors.New("auth: no keys")
	}
	var c gscert.Certificate
	var errs [5]error
	c.Length, c.Version = 0, 1
	c.PartnerCode, errs[0] = u32(int64(l.PartnerCode))
	c.NamespaceID, errs[1] = u32(int64(l.NamespaceID))
	c.UserID, errs[2] = u32(l.UserID)
	c.ProfileID, errs[3] = u32(l.ProfileID)
	c.Expire, errs[4] = u32(l.ExpiresAt.Unix())
	if err := errors.Join(errs[:]...); err != nil {
		return err
	}
	c.ProfileNick, c.UniqueNick, c.CDKeyHash = l.Nick, l.UniqueNick, cdKeyHash
	c.PeerModulus, _ = hex.DecodeString(s.peer.Modulus)
	c.PeerExponent, _ = hex.DecodeString(s.peer.Exponent)
	c.ServerData = make([]byte, 128)
	rand.Read(c.ServerData)
	if err := c.Sign(s.opts.SigningKey); err != nil {
		return err
	}
	node.AddText(NS, "peerkeyprivate", s.peer.Private)
	cert := node.Add(NS, "certificate")
	for _, kv := range [][2]string{
		{"length", "0"}, {"version", "1"},
		{"partnercode", strconv.Itoa(l.PartnerCode)}, {"namespaceid", strconv.Itoa(l.NamespaceID)},
		{"userid", strconv.FormatInt(l.UserID, 10)}, {"profileid", strconv.FormatInt(l.ProfileID, 10)},
		{"expiretime", strconv.FormatInt(l.ExpiresAt.Unix(), 10)},
		{"profilenick", l.Nick}, {"uniquenick", l.UniqueNick}, {"cdkeyhash", cdKeyHash},
		{"peerkeymodulus", s.peer.Modulus}, {"peerkeyexponent", s.peer.Exponent},
		{"serverdata", hex.EncodeToString(c.ServerData)},
		{"signature", strings.ToUpper(hex.EncodeToString(c.Signature))},
	} {
		cert.AddText(NS, kv[0], kv[1])
	}
	return nil
}

func (s *Service) loginPs3Cert(ctx context.Context, r *http.Request, root *soapxml.Element) []byte {
	res := newResult("LoginPs3CertResult")
	ip := web.ClientIP(r)
	if root.Find(NS, "LoginPs3Cert") == nil {
		return res.finish(CodeServerError)
	}
	if s.opts.PS3ProfileID == 0 {
		s.rt.Log.Info("auth ps3 login refused", "ip", ip, "reason", "no stub profile")
		return res.finish(CodeUserNotFound)
	}
	token, challenge, err := s.deps.Accounts.IssueAuthToken(ctx, s.opts.PS3ProfileID, s.opts.AuthTokenExpiry)
	if err != nil {
		code := errorCode(err)
		s.rt.Log.Info("auth ps3 login failed", "ip", ip, "code", code)
		return res.finish(code)
	}
	res.node.AddText(NS, "authToken", token)
	res.node.AddText(NS, "partnerChallenge", challenge)
	s.rt.Log.Info("auth ps3 login", "ip", ip, "profile_id", s.opts.PS3ProfileID)
	return res.finish(CodeSuccess)
}

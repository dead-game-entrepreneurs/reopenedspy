// Package gsa is GameSpy Arcade's web site (MOTD, software catalog,
// portraits, chat clubs), ported from OpenSpy gsa-motd-web.
package gsa

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Store is the storage the site needs (storage.Sake satisfies it).
type Store interface {
	GSACatalog(ctx context.Context) (storage.GSACatalog, error)
	GSAPutUserImage(ctx context.Context, img storage.GSAUserImage) error
	GSAUserImage(ctx context.Context, fakePath string, chatIcon bool) ([]byte, error)
	GSAPutUserFile(ctx context.Context, f storage.GSAUserFile) error
	GSAUserFile(ctx context.Context, fakePath string) ([]byte, error)
}

// Passwords checks a profile's password (the accounts service).
type Passwords interface {
	// CheckProfilePassword accepts the plaintext password or its hex MD5.
	CheckProfilePassword(ctx context.Context, profileID int64, password string) (bool, error)
}

// ChatClub is a user chat room: a channel with properties and an owner.
type ChatClub struct {
	Channel, Topic, Password string
	OwnerProfileID           int64
}

// ChatClubs stores chat clubs in peerchat (channel properties and usermodes).
type ChatClubs interface {
	// SaveChatClub creates or replaces the club's channel properties and
	// gives the owner a global owner usermode on it.
	SaveChatClub(ctx context.Context, c ChatClub) error
}

// Deps are the site's dependencies; nil Passwords or ChatClubs refuse
// uploads and club requests.
type Deps struct {
	Store     Store
	Passwords Passwords
	ChatClubs ChatClubs
}

// Options configure the site.
type Options struct {
	// ProductID is the Arcade product for catalog queries without one (60).
	ProductID int
	// StaticDir holds /software/ files and the files.cfg hash sources
	// (services/<service>/<fsvid>/<file>); empty serves none.
	StaticDir string
	// CatalogTTL caches the software catalog (default 1 minute).
	CatalogTTL time.Duration
	// Texts of the placeholder pages.
	WelcomeText, EULAText, BottomAdText, BannerText string
	// MaxUpload limits portrait and file uploads (default 1 MiB).
	MaxUpload int64
}

// Service is the Arcade site handler.
type Service struct {
	rt   *service.Runtime
	deps Deps
	opts Options

	mu        sync.Mutex
	catalog   storage.GSACatalog
	catalogAt time.Time
}

// New returns the site.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	if opts.ProductID == 0 {
		opts.ProductID = 60
	}
	if opts.CatalogTTL == 0 {
		opts.CatalogTTL = time.Minute
	}
	if opts.WelcomeText == "" {
		opts.WelcomeText = "Welcome!"
	}
	if opts.EULAText == "" {
		opts.EULAText = "GSA EULA"
	}
	if opts.BottomAdText == "" {
		opts.BottomAdText = "BOTTOM AD"
	}
	if opts.BannerText == "" {
		opts.BannerText = "BANNER"
	}
	if opts.MaxUpload == 0 {
		opts.MaxUpload = 1 << 20
	}
	return &Service{rt: rt, deps: deps, opts: opts}
}

// routePath is Express's non-strict, case-insensitive form of a path.
func routePath(p string) string {
	p = strings.ToLower(p)
	if len(p) > 1 {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := routePath(r.URL.Path)
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	ip := web.ClientIP(r)
	s.rt.Log.Debug("gsa request", "ip", ip, "method", r.Method, "path", r.URL.Path)
	if get && strings.HasPrefix(path, "/software/") && s.serveStatic(w, r) {
		return
	}
	if get {
		switch path {
		case "/":
			return
		case "/software/services/index.aspx":
			s.services(w, r)
			return
		case "/software/welcome.asp":
			sendText(w, s.opts.WelcomeText)
			return
		case "/software/eula":
			sendText(w, s.opts.EULAText)
			return
		case "/aunit1.asp":
			sendText(w, s.opts.BottomAdText)
			return
		case "/software/banner.html":
			sendText(w, s.opts.BannerText)
			return
		case "/motd/motd.asp", "/motd/motd.aspx":
			return
		case "/motd/vercheck.asp", "/motd/vercheck.aspx":
			w.Write([]byte(`\newver\0`))
			return
		case "/motd/validate.asp":
			w.Write([]byte(`\isreg\1\cookie\` + validateCookie(r.URL.Query()["cookie"]) + `\`))
			return
		case "/software/chatclubs/club.aspx":
			s.chatClub(w, r)
			return
		case "/users/features.asmx/getfeatures":
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.Write([]byte(features))
			return
		}
		if rest, ok := cutRoute(r.URL.Path, "/software/imglib/portraits/user/"); ok {
			s.portraitGet(w, r, rest, false)
			return
		}
		if rest, ok := cutRoute(r.URL.Path, "/software/imglib/icons/user/"); ok {
			s.portraitGet(w, r, rest, true)
			return
		}
		if rest, ok := cutRoute(r.URL.Path, "/software/imglib/userfiles/"); ok {
			s.userFileGet(w, r, rest)
			return
		}
	}
	if r.Method == http.MethodPost {
		switch path {
		case "/bundle.asp":
			return
		case "/software/imglib/ppost.asp":
			s.picturePost(w, r, false)
			return
		case "/software/imglib/ippost.asp":
			s.picturePost(w, r, true)
			return
		case "/software/imglib/userfilepost.asp":
			s.userFileStore(w, r)
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
}

// cutRoute matches a wildcard route prefix case-insensitively.
func cutRoute(path, prefix string) (string, bool) {
	if len(path) <= len(prefix) || !strings.EqualFold(path[:len(prefix)], prefix) {
		return "", false
	}
	return path[len(prefix):], true
}

func sendText(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(text))
}

const features = "<ArrayOfUserSubscriptionFeature><UserSubscriptionFeature><FeatureID>10013</FeatureID></UserSubscriptionFeature>" +
	"<UserSubscriptionFeature><FeatureID>10007</FeatureID></UserSubscriptionFeature></ArrayOfUserSubscriptionFeature>"

// serveStatic serves an existing regular file under StaticDir (express.static).
func (s *Service) serveStatic(w http.ResponseWriter, r *http.Request) bool {
	if s.opts.StaticDir == "" {
		return false
	}
	rel := strings.TrimPrefix(r.URL.Path[len("/software"):], "/")
	full, ok := s.staticPath(rel)
	if !ok {
		return false
	}
	st, err := os.Stat(full)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	http.ServeFile(w, r, full)
	return true
}

func (s *Service) staticPath(rel string) (string, bool) {
	clean := filepath.Clean("/" + filepath.FromSlash(rel))
	if strings.Contains(rel, "\x00") {
		return "", false
	}
	return filepath.Join(s.opts.StaticDir, clean), true
}

// fileHash is the MD5 of a static catalog file, or of nothing when absent.
func (s *Service) fileHash(serviceName string, fsvid int, name string) string {
	h := md5.New()
	if s.opts.StaticDir != "" {
		if full, ok := s.staticPath("services/" + serviceName + "/" + itoa(fsvid) + "/" + name); ok {
			if data, err := os.ReadFile(full); err == nil {
				h.Write(data)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) loadCatalog(ctx context.Context) (storage.GSACatalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.catalogAt.IsZero() && s.rt.Now().Sub(s.catalogAt) < s.opts.CatalogTTL {
		return s.catalog, nil
	}
	c, err := s.deps.Store.GSACatalog(ctx)
	if err != nil {
		return c, err
	}
	s.catalog, s.catalogAt = c, s.rt.Now()
	return c, nil
}

func randomID(n int) string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = chars[int(b[i])%len(chars)]
	}
	return string(b)
}

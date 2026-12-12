// Package web routes the GameSpy HTTP services (SOAP web services, stats
// sites, Arcade content) by Host header and path; docs/services/web.md.
package web

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Route sends requests for Hosts (exact names or "*.suffix" for any
// subdomain) to Handler; with Prefixes, only paths starting with one.
type Route struct {
	Name     string
	Hosts    []string
	Prefixes []string
	Handler  http.Handler
}

// Mux is the web listener's handler.
type Mux struct {
	routes []Route
	log    *slog.Logger
}

// NewMux returns a mux over routes; for a host, the longest matching prefix
// wins and a route without prefixes is the fallback.
func NewMux(log *slog.Logger, routes ...Route) *Mux {
	if log == nil {
		log = slog.Default()
	}
	return &Mux{routes: routes, log: log}
}

// HostMatches reports whether host matches pattern ("name" or "*.suffix").
func HostMatches(pattern, host string) bool {
	pattern = strings.ToLower(pattern)
	if rest, ok := strings.CutPrefix(pattern, "*."); ok {
		return strings.HasSuffix(host, "."+rest)
	}
	return host == pattern
}

// RequestHost returns the request's host name, lowercased and without port.
func RequestHost(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

func (m *Mux) match(host, path string) (Route, bool) {
	var best Route
	bestLen, found := -1, false
	for _, rt := range m.routes {
		hostOK := false
		for _, h := range rt.Hosts {
			if HostMatches(h, host) {
				hostOK = true
				break
			}
		}
		if !hostOK || rt.Handler == nil {
			continue
		}
		if len(rt.Prefixes) == 0 {
			if bestLen < 0 {
				best, bestLen, found = rt, 0, true
			}
			continue
		}
		for _, p := range rt.Prefixes {
			if strings.HasPrefix(path, p) && len(p) > bestLen {
				best, bestLen, found = rt, len(p), true
			}
		}
	}
	return best, found
}

func (m *Mux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := RequestHost(r)
	rt, ok := m.match(host, r.URL.Path)
	m.log.Debug("web request", "ip", ClientIP(r), "method", r.Method, "host", host, "path", r.URL.Path, "route", rt.Name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	rt.Handler.ServeHTTP(w, r)
}

// Prefixed is a handler serving only some paths of a shared host.
type Prefixed interface {
	http.Handler
	Prefixes() []string
}

// Handlers are the services for DefaultRoutes; nil ones are left out.
type Handlers struct {
	Auth, Commerce, Competition, Sake, Stella http.Handler
	// GSA is the Arcade site and the fallback of its hosts; GameStats
	// serves its game prefixes on the same hosts.
	GSA       http.Handler
	GameStats Prefixed
	// Extra are game-owned sites on other hosts (Black Hawk Down's news).
	Extra []Route
}

// Host names the games and the Arcade contact (docs/services/web.md).
var (
	AuthHosts        = []string{"*.auth.pubsvs.gamespy.com"}
	CommerceHosts    = []string{"*.d2g.pubsvs.gamespy.com"}
	CompetitionHosts = []string{"*.comp.pubsvs.gamespy.com"}
	SakeHosts        = []string{"*.sake.gamespy.com"}
	MOTDHosts        = []string{"motd.gamespy.com", "*.motd.gamespy.com", "gamespyarcade.com", "www.gamespyarcade.com", "www.gamespyid.com", "webservices.gamespyid.com"}
	StellaHosts      = []string{"stella.prod.gamespy.com"}
	// GameStatsHosts serve the per-game stats sites (Mortal Kombat asks
	// gamestats.gamespy.com/<gamename>/...); the MOTD hosts serve them too.
	GameStatsHosts = []string{"gamestats.gamespy.com", "*.gamestats.gamespy.com"}
)

// DefaultRoutes routes the upstream nginx host names to h.
func DefaultRoutes(h Handlers) []Route {
	var out []Route
	add := func(name string, hosts []string, prefixes []string, handler http.Handler) {
		if handler != nil {
			out = append(out, Route{Name: name, Hosts: hosts, Prefixes: prefixes, Handler: handler})
		}
	}
	add("auth", AuthHosts, nil, h.Auth)
	add("commerce", CommerceHosts, nil, h.Commerce)
	add("competition", CompetitionHosts, nil, h.Competition)
	add("sake", SakeHosts, nil, h.Sake)
	add("gsa", MOTDHosts, nil, h.GSA)
	if h.GameStats != nil {
		add("gamestats", append(append([]string{}, MOTDHosts...), GameStatsHosts...), h.GameStats.Prefixes(), h.GameStats)
	}
	add("stella", StellaHosts, nil, h.Stella)
	for _, r := range h.Extra {
		add(r.Name, r.Hosts, r.Prefixes, r.Handler)
	}
	return out
}

// ClientIP is the client's address: X-Real-IP or the last X-Forwarded-For
// entry when the request came from a loopback proxy, else the peer.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.Unmap().IsLoopback() {
		return host
	}
	if v := strings.TrimSpace(r.Header.Get("X-Real-IP")); v != "" {
		return v
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		parts := strings.Split(v, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	return addr.Unmap().String()
}

// ErrTooLarge reports a request body over its limit.
var ErrTooLarge = errors.New("web: request body too large")

// ReadBody reads at most limit bytes of the request body.
func ReadBody(r *http.Request, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}

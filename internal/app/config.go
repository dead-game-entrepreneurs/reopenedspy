// Package app holds the process-wide pieces: configuration from REOPENEDSPY_*
// environment variables, connection access limits and JSON logging.
package app

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Service names, as REOPENEDSPY_SERVICES lists them.
const (
	ServiceQR       = "qr"
	ServiceSB       = "sb"
	ServiceNatNeg   = "natneg"
	ServiceGP       = "gp"
	ServiceSearch   = "search"
	ServiceGStats   = "gstats"
	ServiceCDKey    = "cdkey"
	ServicePeerchat = "peerchat"
	ServiceFESL     = "fesl"
	ServiceUTMaster = "utmaster"
	ServiceWeb      = "web"
)

// Services lists every service in start-up order.
var Services = []string{ServiceQR, ServiceSB, ServiceNatNeg, ServiceGP, ServiceSearch, ServiceGStats,
	ServiceCDKey, ServicePeerchat, ServiceFESL, ServiceUTMaster, ServiceWeb}

// Port is one listener's configured port.
type Port struct {
	// Env is the variable that sets it, Service the service that owns it.
	Env, Service, Proto string
	Default             int
}

// Ports lists every fixed listener: the clients dial these well-known ports,
// so changing one needs a client patch or a proxy (docs/ports.md).
var Ports = []Port{
	{"REOPENEDSPY_QR_PORT", ServiceQR, "udp", 27900},
	{"REOPENEDSPY_SB_V1_PORT", ServiceSB, "tcp", 28900},
	{"REOPENEDSPY_SB_V2_PORT", ServiceSB, "tcp", 28910},
	{"REOPENEDSPY_NATNEG_PORT", ServiceNatNeg, "udp", 27901},
	{"REOPENEDSPY_GP_PORT", ServiceGP, "tcp", 29900},
	{"REOPENEDSPY_SEARCH_PORT", ServiceSearch, "tcp", 29901},
	{"REOPENEDSPY_GSTATS_PORT", ServiceGStats, "tcp", 29920},
	{"REOPENEDSPY_CDKEY_PORT", ServiceCDKey, "udp", 29910},
	{"REOPENEDSPY_PEERCHAT_PORT", ServicePeerchat, "tcp", 6667},
	{"REOPENEDSPY_UTMASTER_PORT", ServiceUTMaster, "tcp", 28902},
	{"REOPENEDSPY_FESL_BF2142_PORT", ServiceFESL, "tcp", 18300},
	// Optional helper sockets: 0 turns them off.
	{"REOPENEDSPY_QR_PROBER_PORT", ServiceQR, "udp", 16500},
	{"REOPENEDSPY_NATNEG_PORT_PROBE_PORT", ServiceNatNeg, "udp", 27902},
}

// Config is the validated service configuration.
type Config struct {
	AdvertiseIP netip.Addr
	// BindIP is the game listeners' address (REOPENEDSPY_BIND_IP).
	BindIP netip.Addr
	// AllowedCIDRs limit connections and datagrams.
	AllowedCIDRs []netip.Prefix
	Limits       Limits
	// Enabled is the set of enabled services (REOPENEDSPY_SERVICES).
	Enabled map[string]bool
	// PortOf maps a Ports entry's Env to its configured port.
	PortOf map[string]int
	// HTTPBind and HTTPPort are the health and stats listener.
	HTTPBind netip.Addr
	HTTPPort int
	// WebBind and WebPort serve the GameSpy web services behind a reverse
	// proxy on port 80.
	WebBind     netip.Addr
	WebPort     int
	DatabaseURL string
	LogLevel    slog.Level
	// Getenv reads service-specific settings during wiring.
	Getenv func(string) (string, bool)
}

// LoadConfig reads and validates the configuration. A nil getenv reads the
// process environment.
func LoadConfig(getenv func(string) (string, bool)) (Config, error) {
	if getenv == nil {
		getenv = os.LookupEnv
	}
	lookup := lookupIn(getenv)
	c := Config{Getenv: getenv, PortOf: map[string]int{}, Enabled: map[string]bool{}}
	advertise, ok := getenv("REOPENEDSPY_ADVERTISE_IP")
	if !ok {
		return c, errors.New("REOPENEDSPY_ADVERTISE_IP is required")
	}
	var err error
	if c.AdvertiseIP, err = ParseIPv4("REOPENEDSPY_ADVERTISE_IP", advertise); err != nil {
		return c, err
	}
	if c.AdvertiseIP.IsUnspecified() {
		return c, errors.New("REOPENEDSPY_ADVERTISE_IP cannot be a wildcard address")
	}
	if c.AllowedCIDRs, err = ParseNetworks(lookup("REOPENEDSPY_ALLOWED_CIDRS", "0.0.0.0/0")); err != nil {
		return c, fmt.Errorf("REOPENEDSPY_ALLOWED_CIDRS: %w", err)
	}
	if c.BindIP, err = ParseIPv4("REOPENEDSPY_BIND_IP", lookup("REOPENEDSPY_BIND_IP", "0.0.0.0")); err != nil {
		return c, err
	}
	if c.Limits.Total, err = parseInt(lookup, "REOPENEDSPY_MAX_CONNECTIONS", 8192, 1, 1<<20); err != nil {
		return c, err
	}
	if c.Limits.PerIP, err = parseInt(lookup, "REOPENEDSPY_CONNECTIONS_PER_IP", 64, 1, 1<<16); err != nil {
		return c, err
	}
	if c.HTTPBind, c.HTTPPort, err = HTTPEndpoint(getenv); err != nil {
		return c, err
	}
	if c.WebBind, err = ParseIPv4("REOPENEDSPY_WEB_BIND", lookup("REOPENEDSPY_WEB_BIND", "127.0.0.1")); err != nil {
		return c, err
	}
	if c.WebPort, err = ParsePort(lookup, "REOPENEDSPY_WEB_PORT", 18111); err != nil {
		return c, err
	}
	if err := c.services(lookup); err != nil {
		return c, err
	}
	for _, p := range Ports {
		lo := 1
		if p.Env == "REOPENEDSPY_QR_PROBER_PORT" || p.Env == "REOPENEDSPY_NATNEG_PORT_PROBE_PORT" {
			lo = 0
		}
		if c.PortOf[p.Env], err = parseInt(lookup, p.Env, p.Default, lo, 65535); err != nil {
			return c, err
		}
	}
	if err := c.checkPorts(); err != nil {
		return c, err
	}
	if c.DatabaseURL, _ = getenv("REOPENEDSPY_DATABASE_URL"); c.DatabaseURL == "" {
		return c, errors.New("REOPENEDSPY_DATABASE_URL is required")
	}
	switch level := lookup("REOPENEDSPY_LOG_LEVEL", "info"); strings.ToLower(level) {
	case "debug":
		c.LogLevel = slog.LevelDebug
	case "info":
		c.LogLevel = slog.LevelInfo
	case "warn":
		c.LogLevel = slog.LevelWarn
	case "error":
		c.LogLevel = slog.LevelError
	default:
		return c, fmt.Errorf("REOPENEDSPY_LOG_LEVEL must be debug, info, warn or error, not %q", level)
	}
	return c, nil
}

func (c *Config) services(lookup func(name, def string) string) error {
	selected := strings.TrimSpace(lookup("REOPENEDSPY_SERVICES", ""))
	if selected == "" {
		for _, s := range Services {
			c.Enabled[s] = true
		}
		// FESL needs a certificate; by default it runs only once one is set.
		if lookup("REOPENEDSPY_FESL_SSL_CERT", "") == "" {
			c.Enabled[ServiceFESL] = false
		}
		return nil
	}
	for _, s := range strings.Split(selected, ",") {
		s = strings.TrimSpace(s)
		if !slices.Contains(Services, s) {
			return fmt.Errorf("REOPENEDSPY_SERVICES: unknown service %q (known: %s)", s, strings.Join(Services, ", "))
		}
		if c.Enabled[s] {
			return fmt.Errorf("REOPENEDSPY_SERVICES: %q is listed twice", s)
		}
		c.Enabled[s] = true
	}
	return nil
}

// HTTPEndpoint reads the health listener's REOPENEDSPY_HTTP_BIND and REOPENEDSPY_HTTP_PORT
// as LoadConfig does, without the rest of the configuration.
func HTTPEndpoint(getenv func(string) (string, bool)) (netip.Addr, int, error) {
	lookup := lookupIn(getenv)
	bind, err := ParseIPv4("REOPENEDSPY_HTTP_BIND", lookup("REOPENEDSPY_HTTP_BIND", "127.0.0.1"))
	if err != nil {
		return netip.Addr{}, 0, err
	}
	port, err := ParsePort(lookup, "REOPENEDSPY_HTTP_PORT", 18110)
	if err != nil {
		return netip.Addr{}, 0, err
	}
	return bind, port, nil
}

// lookupIn returns the value, or def when unset (a set but empty value is
// used as is).
func lookupIn(getenv func(string) (string, bool)) func(name, def string) string {
	return func(name, def string) string {
		if v, ok := getenv(name); ok {
			return v
		}
		return def
	}
}

// checkPorts rejects two enabled listeners of one protocol sharing a port.
func (c *Config) checkPorts() error {
	owner := map[string]string{"tcp/" + strconv.Itoa(c.HTTPPort): "REOPENEDSPY_HTTP_PORT"}
	claim := func(proto string, port int, name string) error {
		key := proto + "/" + strconv.Itoa(port)
		if other, ok := owner[key]; ok {
			return fmt.Errorf("%s %d is also %s", name, port, other)
		}
		owner[key] = name
		return nil
	}
	if c.Enabled[ServiceWeb] {
		if err := claim("tcp", c.WebPort, "REOPENEDSPY_WEB_PORT"); err != nil {
			return err
		}
	}
	for _, p := range Ports {
		if !c.Enabled[p.Service] || c.PortOf[p.Env] == 0 {
			continue
		}
		if err := claim(p.Proto, c.PortOf[p.Env], p.Env); err != nil {
			return err
		}
	}
	return nil
}

// ParseIPv4 parses an IPv4 address setting.
func ParseIPv4(name, value string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(value)
	if err != nil || !addr.Is4() {
		return netip.Addr{}, fmt.Errorf("%s must be an IPv4 address, not %q", name, value)
	}
	return addr, nil
}

// ParsePort parses a port setting.
func ParsePort(lookup func(name, def string) string, name string, def int) (int, error) {
	return parseInt(lookup, name, def, 1, 65535)
}

func parseInt(lookup func(name, def string) string, name string, def, lo, hi int) (int, error) {
	value := lookup(name, strconv.Itoa(def))
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("%s must be a number from %d to %d, not %q", name, lo, hi, value)
	}
	return n, nil
}

// ParseNetworks parses comma-separated IPv4 CIDRs; an address alone is a /32.
// At least one network is required.
func ParseNetworks(value string) ([]netip.Prefix, error) {
	var result []netip.Prefix
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !strings.Contains(item, "/") {
			item += "/32"
		}
		prefix, err := netip.ParsePrefix(item)
		if err != nil || !prefix.Addr().Is4() {
			return nil, fmt.Errorf("%q is not an IPv4 network", item)
		}
		if prefix.Masked() != prefix {
			return nil, fmt.Errorf("%q has host bits set", item)
		}
		result = append(result, prefix)
	}
	if len(result) == 0 {
		return nil, errors.New("at least one allowed IPv4 CIDR is required")
	}
	return result, nil
}

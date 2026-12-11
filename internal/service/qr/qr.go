// Package qr is the query-and-reporting service (UDP 27900): game servers
// register and heartbeat here, in QR version 1 (\heartbeat\ text) or
// version 2 (binary), and it runs upstream qr.service's helpers: expiry,
// the prober, country codes and client-message forwarding.
// docs/services/qr.md describes the protocol.
package qr

import (
	"context"
	"net"
	"net/netip"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
)

// CountryResolver maps a server's IP to an ISO country code or "" (upstream:
// GeoIP). It runs with Runtime.Mu held, so it must answer from memory.
type CountryResolver interface {
	Country(ip netip.Addr) string
}

// Deps are the service's optional collaborators.
type Deps struct {
	// Country, when set, assigns the "country" field of new servers.
	Country CountryResolver
}

// Options are the timings, with upstream's values as defaults.
type Options struct {
	// ExpireScan is how often idle servers are looked for (60 s,
	// SERVER_EXPIRE_SCAN_SECS).
	ExpireScan time.Duration
	// ExpireIdle marks a server deleted after this long without a
	// heartbeat (420 s: the 600 s key TTL less the 180 s minimum TTL).
	ExpireIdle time.Duration
	// TTL forgets a server this long after its last heartbeat (600 s,
	// MM_PUSH_EXPIRE_TIME).
	TTL time.Duration
	// ProbeInterval and ProbeRetries pace the prober (5 s, 3).
	ProbeInterval time.Duration
	ProbeRetries  int
	// MessageResend and MessageRetries pace client-message resends until
	// the game acknowledges (2 s, 3).
	MessageResend  time.Duration
	MessageRetries int
}

func (o Options) withDefaults() Options {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.ExpireScan, 60*time.Second)
	def(&o.ExpireIdle, 420*time.Second)
	def(&o.TTL, 600*time.Second)
	def(&o.ProbeInterval, 5*time.Second)
	def(&o.MessageResend, 2*time.Second)
	if o.ProbeRetries <= 0 {
		o.ProbeRetries = 3
	}
	if o.MessageRetries <= 0 {
		o.MessageRetries = 3
	}
	return o
}

// Service is the QR service. Its state lives in the registry and is
// guarded by the master Runtime.Mu.
type Service struct {
	rt   *service.Runtime
	reg  *registry.Registry
	deps Deps
	opts Options

	probeConn *net.UDPConn
	probes    map[string]*probe
	messages  map[msgKey]*pending
}

// New creates the service and subscribes its helpers to registry events.
func New(rt *service.Runtime, reg *registry.Registry, deps Deps, opts Options) *Service {
	s := &Service{
		rt: rt, reg: reg, deps: deps, opts: opts.withDefaults(),
		probes: map[string]*probe{}, messages: map[msgKey]*pending{},
	}
	reg.Annotate(s.assignCountry)
	reg.Subscribe(s.onEvent)
	return s
}

// Registry is the shared server registry.
func (s *Service) Registry() *registry.Registry { return s.reg }

// Handle is the UDPHandler for the QR port.
func (s *Service) Handle(ctx context.Context, d service.Datagram) error {
	if len(d.Data) == 0 {
		return nil
	}
	if d.Data[0] == '\\' {
		return s.handleV1(d)
	}
	return s.handleV2(d)
}

// Report lists the registered servers (stats.Reporter).
func (s *Service) Report(r *stats.Report) { s.reg.Report(r) }

// Run expires idle servers and resends probes and client messages until
// ctx ends.
func (s *Service) Run(ctx context.Context) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	lastScan, lastProbe := s.rt.Now(), s.rt.Now()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		s.rt.Mu.Lock()
		now := s.rt.Now()
		if now.Sub(lastScan) >= s.opts.ExpireScan {
			lastScan = now
			s.Expire()
		}
		if now.Sub(lastProbe) >= s.opts.ProbeInterval {
			lastProbe = now
			s.resendProbes()
		}
		s.resendMessages()
		s.Purge()
		s.rt.Mu.Unlock()
	}
}

// Expire marks servers idle for ExpireIdle deleted and announces them
// (qr.service ServerExpirationHandler). The caller holds Runtime.Mu.
func (s *Service) Expire() {
	now := s.rt.Now()
	for _, srv := range s.reg.All() {
		if srv.Deleted || now.Sub(srv.LastHeartbeat) < s.opts.ExpireIdle {
			continue
		}
		srv.Deleted = true
		s.rt.Log.Info("server expired", "ip", srv.Addr.Addr().String(), "port", int(srv.Addr.Port()),
			"server", srv.Key)
		s.reg.Publish(registry.DeleteServer, srv)
	}
}

// Purge forgets servers past TTL. The caller holds Runtime.Mu.
func (s *Service) Purge() {
	for _, srv := range s.reg.Purge(s.rt.Now(), s.opts.TTL) {
		delete(s.probes, srv.Key)
		s.rt.Log.Debug("server forgotten", "server", srv.Key)
	}
}

func (s *Service) onEvent(ev registry.Event) {
	if ev.Kind == registry.NewServer {
		s.probe(ev.Server)
	}
}

func (s *Service) assignCountry(ev registry.Event) {
	if ev.Kind != registry.NewServer || s.deps.Country == nil {
		return
	}
	if code := s.deps.Country.Country(ev.Server.Addr.Addr()); code != "" {
		ev.Server.Country = code
		s.rt.Log.Debug("country assigned", "server", ev.Server.Key, "country", code)
	}
}

// Package server runs the process: the service runtimes enabled by
// REOPENEDSPY_SERVICES, their listeners, and the loopback HTTP listener (health and
// stats). It binds every listener before serving any of them.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/app"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// StatsService is this service's name in the stats document.
const StatsService = "reopenedspy"

// Options are the process-wide dependencies.
type Options struct {
	Config  app.Config
	Catalog *catalog.Catalog
	Store   storage.Store
	Log     *slog.Logger
	// Ready, when set, is called once every listener is bound.
	Ready func()
}

// accessAdapter exposes app.AccessPolicy to services that key by IP string.
type accessAdapter struct {
	p       *app.AccessPolicy
	refused *refusals
}

func (a accessAdapter) AllowAuthentication(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	return err == nil && a.p.AllowAuthentication(addr)
}

func (a accessAdapter) HashSlot(ctx context.Context) (func(), error) { return a.p.AcquireHash(ctx) }

// admit returns one listener's admission, which logs its refusals.
func (a accessAdapter) admit(log *slog.Logger, name string) service.Admit {
	return func(ip string) (func(), bool) {
		addr, err := netip.ParseAddr(ip)
		if err == nil {
			err = a.p.Acquire(addr)
		}
		if err != nil {
			a.refused.warn(log, ip, name, err)
			return nil, false
		}
		return func() { a.p.Release(addr) }, true
	}
}

const (
	refusalInterval = time.Minute
	refusalTable    = 2048
)

// refusals rate-limits refused-connection warnings to one per IP per minute,
// tracking at most 2048 addresses.
type refusals struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (r *refusals) warn(log *slog.Logger, ip, listener string, reason error) {
	now := time.Now()
	r.mu.Lock()
	if _, seen := r.last[ip]; !seen && len(r.last) >= refusalTable {
		for key, t := range r.last {
			if now.Sub(t) >= refusalInterval {
				delete(r.last, key)
			}
		}
	}
	t, seen := r.last[ip]
	quiet := seen && now.Sub(t) < refusalInterval || !seen && len(r.last) >= refusalTable
	if !quiet {
		r.last[ip] = now
	}
	r.mu.Unlock()
	if !quiet {
		log.Warn("connection refused", "ip", ip, "listener", listener, "reason", reason.Error())
	}
}

type task struct {
	name string
	run  func(context.Context) error
}

// reporter is a stats source and the lock it reports under.
type reporter struct {
	rt *service.Runtime
	r  stats.Reporter
}

type process struct {
	o         Options
	access    accessAdapter
	policy    *app.AccessPolicy
	tasks     []task
	closers   []func()
	reporters []reporter
}

func (p *process) listenTCP(log *slog.Logger, name string, addr netip.Addr, port int) (net.Listener, error) {
	ln, err := net.Listen("tcp4", netip.AddrPortFrom(addr, uint16(port)).String())
	if err != nil {
		return nil, fmt.Errorf("%s listener: %w", name, err)
	}
	p.closers = append(p.closers, func() { ln.Close() })
	log.Info("listener bound", "service", name, "proto", "tcp", "address", ln.Addr().String())
	return ln, nil
}

func (p *process) listenUDP(log *slog.Logger, name string, addr netip.Addr, port int) (*net.UDPConn, error) {
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(addr, uint16(port))))
	if err != nil {
		return nil, fmt.Errorf("%s listener: %w", name, err)
	}
	p.closers = append(p.closers, func() { conn.Close() })
	log.Info("listener bound", "service", name, "proto", "udp", "address", conn.LocalAddr().String())
	return conn, nil
}

// serveTCP binds a TCP listener for a protocol on the game bind address.
func (p *process) serveTCP(rt *service.Runtime, proto service.Protocol, port int) error {
	ln, err := p.listenTCP(rt.Log, proto.Name(), p.o.Config.BindIP, port)
	if err != nil {
		return err
	}
	admit := p.access.admit(rt.Log, proto.Name())
	p.tasks = append(p.tasks, task{proto.Name(), func(ctx context.Context) error {
		return rt.Serve(ctx, ln, proto, admit)
	}})
	return nil
}

// newRuntime creates a runtime with the process's policies.
func (p *process) newRuntime(name string) *service.Runtime {
	rt := service.NewRuntime(name, p.o.Catalog, p.o.Store, p.o.Log)
	rt.Advertise, rt.Access = p.o.Config.AdvertiseIP, p.access
	return rt
}

// Run binds every listener, then serves until ctx ends or a service fails.
func Run(ctx context.Context, o Options) error {
	policy := app.NewAccessPolicy(o.Config.AllowedCIDRs, o.Config.Limits)
	p := &process{o: o, policy: policy, access: accessAdapter{policy, &refusals{last: map[string]time.Time{}}}}
	defer func() {
		for i := len(p.closers) - 1; i >= 0; i-- {
			p.closers[i]()
		}
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := p.wire(ctx); err != nil {
		return err
	}
	if err := p.health(); err != nil {
		return err
	}
	if o.Ready != nil {
		o.Ready()
	}
	o.Log.Info("server started", "games", o.Catalog.Len())
	errs := make(chan error, len(p.tasks))
	var wg sync.WaitGroup
	for _, t := range p.tasks {
		wg.Go(func() {
			err := t.run(ctx)
			if err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
				o.Log.Error("service failed", "service", t.name, "err", err)
				errs <- fmt.Errorf("%s: %w", t.name, err)
			}
			cancel()
		})
	}
	<-ctx.Done()
	o.Log.Info("server stopping")
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return err
	}
	return ctx.Err()
}

// health serves GET /healthz for the container healthcheck and
// GET /api/v1/stats (docs/stats-api.md), on loopback by default.
func (p *process) health() error {
	cfg := p.o.Config
	ln, err := p.listenTCP(p.o.Log, "health", cfg.HTTPBind, cfg.HTTPPort)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /api/v1/stats", p.stats)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	p.tasks = append(p.tasks, task{"health", func(ctx context.Context) error {
		stop := context.AfterFunc(ctx, func() { srv.Close() })
		defer stop()
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return ctx.Err()
	}})
	return nil
}

// stats serves the stats document to loopback clients only, whatever
// REOPENEDSPY_HTTP_BIND is, snapshotting each runtime under its lock.
func (p *process) stats(w http.ResponseWriter, r *http.Request) {
	if peer, err := netip.ParseAddrPort(r.RemoteAddr); err != nil || !peer.Addr().Unmap().IsLoopback() {
		http.NotFound(w, r)
		return
	}
	report := stats.NewReport()
	for _, rep := range p.reporters {
		rep.rt.Mu.Lock()
		rep.r.Report(report)
		rep.rt.Mu.Unlock()
	}
	doc := stats.Document{Schema: stats.Schema, Service: StatsService, GeneratedAt: stats.Timestamp(time.Now()),
		Games: []stats.Title{}}
	for _, name := range report.Games() {
		g, ok := p.o.Catalog.ByName(name)
		if !ok {
			continue
		}
		doc.Games = append(doc.Games, report.Title(g.Name, g.DisplayName(), g.Platform().Label))
	}
	body, err := json.Marshal(doc)
	if err != nil {
		p.o.Log.Error("stats encoding failed", "err", err)
		http.Error(w, "stats unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(body)
	p.o.Log.Debug("stats served", "games", len(doc.Games))
}

// Healthcheck asks a running server's health listener at addr.
func Healthcheck(addr string, timeout time.Duration) error {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check: %s", resp.Status)
	}
	return nil
}

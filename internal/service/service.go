// Package service is the framework ReOpenedSpy's services are built on. A Runtime
// is one group of cooperating services (for example QR and server browsing)
// with one state lock, Runtime.Mu, released only around storage calls and
// socket writes. docs/architecture.md describes it.
package service

import (
	"context"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Access is the process-wide resource policy (internal/app.AccessPolicy).
type Access interface {
	AllowAuthentication(ip string) bool
	// HashSlot limits concurrent password checks.
	HashSlot(ctx context.Context) (release func(), err error)
}

// Runtime is one group of services and their shared state lock.
type Runtime struct {
	// Mu guards every service's state in this runtime.
	Mu sync.Mutex
	// Name is the runtime's name in logs ("master", "presence", ...).
	Name    string
	Catalog *catalog.Catalog
	Store   storage.Store
	Log     *slog.Logger
	Now     func() time.Time
	// Advertise is the server address given to clients.
	Advertise netip.Addr
	// Access is optional (nil in many tests).
	Access Access
	// Timeout is a TCP connection's default idle limit; a Protocol may
	// override it (IdleTimeout).
	Timeout time.Duration
}

// NewRuntime creates an empty runtime; services keep their state in it.
func NewRuntime(name string, cat *catalog.Catalog, store storage.Store, log *slog.Logger) *Runtime {
	if log == nil {
		log = slog.Default()
	}
	return &Runtime{
		Name: name, Catalog: cat, Store: store, Log: log.With("runtime", name), Now: time.Now,
		Timeout: 5 * time.Minute,
	}
}

// Outcome is a handler's decision.
type Outcome uint8

const (
	// Keep marks the message handled; the connection stays open.
	Keep Outcome = iota
	// Close closes the connection once its replies are sent.
	Close
)

// Unlocked runs op with rt.Mu released; the caller holds rt.Mu. State read
// before the call may change while it runs.
func (rt *Runtime) Unlocked(ctx context.Context, op func(context.Context) error) error {
	rt.Mu.Unlock()
	defer rt.Mu.Lock()
	return op(ctx)
}

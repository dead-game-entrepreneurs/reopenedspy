// Package servicetest runs services on loopback for tests: a Runtime with the
// embedded catalog and a memory store, TCP protocols on ephemeral ports and
// UDP handlers on ephemeral sockets.
package servicetest

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

var cat = catalog.MustLoad()

// Catalog is the embedded catalog, loaded once.
func Catalog() *catalog.Catalog { return cat }

// Logger discards logs unless REOPENEDSPY_TEST_LOG is set.
func Logger() *slog.Logger {
	if os.Getenv("REOPENEDSPY_TEST_LOG") != "" {
		return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	return slog.New(slog.DiscardHandler)
}

// Runtime returns a runtime over store (a new Memory when nil) advertising
// 127.0.0.1.
func Runtime(t testing.TB, name string, store storage.Store) *service.Runtime {
	t.Helper()
	if store == nil {
		store = storage.NewMemory()
	}
	rt := service.NewRuntime(name, cat, store, Logger())
	rt.Advertise = netip.MustParseAddr("127.0.0.1")
	return rt
}

// ServeTCP serves p on a loopback port until the test ends and returns the
// address to dial.
func ServeTCP(t testing.TB, rt *service.Runtime, p service.Protocol) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.Serve(ctx, ln, p, nil)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return ln.Addr().String()
}

// ServeUDP serves handle on a loopback socket until the test ends and
// returns the socket (for its address, or to send from the server side).
func ServeUDP(t testing.TB, rt *service.Runtime, name string, handle service.UDPHandler) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.ServeUDP(ctx, conn, name, nil, handle)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return conn
}

// Dial connects to addr with a 5-second deadline on every operation.
func Dial(t testing.TB, network, addr string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout(network, addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	t.Cleanup(func() { c.Close() })
	return c
}

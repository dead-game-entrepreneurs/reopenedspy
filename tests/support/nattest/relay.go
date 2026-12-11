package nattest

import (
	"context"
	"math/rand/v2"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/relay"
)

// Relay runs a relay of ports ports on 127.0.0.1 until the test ends; edit
// adjusts the config before it starts.
func Relay(t testing.TB, rt *service.Runtime, ports int, edit func(*relay.Config)) (*relay.Relay, relay.Config) {
	t.Helper()
	for range 50 {
		first := 20000 + rand.IntN(40000)
		cfg := relay.Config{Bind: netip.MustParseAddr("127.0.0.1"), Address: netip.MustParseAddr("127.0.0.1"),
			First: first, Last: first + ports - 1}
		if edit != nil {
			edit(&cfg)
		}
		require.NoError(t, cfg.Validate())
		r := relay.New(rt, cfg)
		if r.Listen() != nil {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			r.Run(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})
		return r, cfg
	}
	t.Fatal("no free relay port range")
	return nil, relay.Config{}
}

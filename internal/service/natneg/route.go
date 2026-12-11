package natneg

import (
	"net/netip"
	"slices"
	"time"

	nn "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/natneg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/relay"
)

// reportPingTimeout is the REPORT result taken as a failed direct attempt:
// the SDK's nr_pingtimeout, a candidate reading (docs/services/natneg.md).
const reportPingTimeout = 3

// Adaptive signals, as logged.
const (
	signalForced    = "forced"
	signalReport    = "report-failure"
	signalRetry     = "retry"
	signalSymmetric = "symmetric-nat"
)

// pairKey is a pair's two public addresses, in order.
type pairKey [2]netip.Addr

func newPairKey(a, b netip.Addr) pairKey {
	if b.Less(a) {
		a, b = b, a
	}
	return pairKey{a, b}
}

type handoff struct {
	key pairKey
	at  time.Time
}

// adaptiveMemory remembers recent handoffs and reported failures per pair.
type adaptiveMemory struct {
	attempts map[pairKey]time.Time
	cookies  map[uint32]handoff
	failures map[pairKey]time.Time
}

func newAdaptiveMemory() adaptiveMemory {
	return adaptiveMemory{attempts: map[pairKey]time.Time{}, cookies: map[uint32]handoff{},
		failures: map[pairKey]time.Time{}}
}

func (m adaptiveMemory) signal(key pairKey) string {
	if _, ok := m.failures[key]; ok {
		return signalReport
	}
	if _, ok := m.attempts[key]; ok {
		return signalRetry
	}
	return ""
}

func (m adaptiveMemory) attempt(now time.Time, key pairKey, cookie uint32) {
	m.attempts[key] = now
	m.cookies[cookie] = handoff{key, now}
}

func (m adaptiveMemory) report(now time.Time, cookie uint32, result uint8) {
	if h, ok := m.cookies[cookie]; ok && result == reportPingTimeout {
		m.failures[h.key] = now
	}
}

func (m adaptiveMemory) expire(now time.Time, keep time.Duration) {
	for k, at := range m.attempts {
		if now.Sub(at) >= keep {
			delete(m.attempts, k)
		}
	}
	for k, h := range m.cookies {
		if now.Sub(h.at) >= keep {
			delete(m.cookies, k)
		}
	}
	for k, at := range m.failures {
		if now.Sub(at) >= keep {
			delete(m.failures, k)
		}
	}
}

// symmetricMapping reports upstream's symmetric verdict, or (a candidate
// check) INITs to two server sockets seen from different ports.
func symmetricMapping(c *client) bool {
	if t, _, _ := detectNAT(c); t == nn.Symmetric {
		return true
	}
	for i, a := range c.inits {
		if a.typ == serverGP {
			continue
		}
		for _, b := range c.inits[i+1:] {
			if b.typ != serverGP && a.drv != b.drv && a.addr.Port() != b.addr.Port() {
				return true
			}
		}
	}
	return false
}

// publicAddrs lists the addresses a client was seen from.
func publicAddrs(c *client) []netip.Addr {
	var out []netip.Addr
	for _, list := range [][]addrInfo{c.inits, c.erts} {
		for _, a := range list {
			if !slices.Contains(out, a.addr.Addr()) {
				out = append(out, a.addr.Addr())
			}
		}
	}
	return out
}

// chooseRoute fills each client's CONNECT target. It reports false when
// the session ended instead (forced relay with no free ports).
func (s *Service) chooseRoute(sess *session, now time.Time) bool {
	c0, c1 := &sess.clients[0], &sess.clients[1]
	key := newPairKey(c0.publicIP, c1.publicIP)
	switch s.opts.Mode {
	case relay.ModeRelay:
		sess.signal = signalForced
	case relay.ModeAdaptive:
		sess.signal = s.adaptive.signal(key)
		if sess.signal == "" && (symmetricMapping(c0) || symmetricMapping(c1)) {
			sess.signal = signalSymmetric
		}
		s.adaptive.attempt(now, key, sess.cookie)
	}
	if sess.signal != "" {
		eps, err := s.relay.Lease(relay.Pair{ID: pairID(sess.cookie), Game: sess.gamename,
			Peers: [2][]netip.Addr{publicAddrs(c0), publicAddrs(c1)}})
		if err == nil {
			// eps[i] stands for client i and goes to the other client.
			c1.connectTo, c0.connectTo = eps[0], eps[1]
			sess.route = "relay"
			return true
		}
		if s.opts.Mode == relay.ModeRelay {
			sess.route = "refused"
			s.endSession(sess, "relay-capacity", true)
			return false
		}
		sess.signal += "+relay-full"
	}
	sess.route = "direct"
	if c0.publicIP == c1.publicIP {
		c1.connectTo, c0.connectTo = c0.private, c1.private
	} else {
		c1.connectTo, c0.connectTo = resolveNAT(c0), resolveNAT(c1)
	}
	return true
}

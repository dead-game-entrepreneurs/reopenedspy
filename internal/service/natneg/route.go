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

// adaptiveMemory remembers recent handoffs and reported failures per pair,
// recent direct introductions per address, and pairs a game report proved
// connected (docs/services/natneg.md#adaptive-signals).
type adaptiveMemory struct {
	attempts  map[pairKey]time.Time
	cookies   map[uint32]handoff
	failures  map[pairKey]time.Time
	intros    map[netip.Addr][]intro
	connected map[pairKey]time.Time
}

// intro is a direct introduction of a pair for a game.
type intro struct {
	key  pairKey
	game string
	at   time.Time
}

func newAdaptiveMemory() adaptiveMemory {
	return adaptiveMemory{attempts: map[pairKey]time.Time{}, cookies: map[uint32]handoff{},
		failures: map[pairKey]time.Time{}, intros: map[netip.Addr][]intro{}, connected: map[pairKey]time.Time{}}
}

// signal is why a pair should be relayed: a reported failure, else a retry,
// unless the pair connected directly since (a desync is not a failed connection).
func (m adaptiveMemory) signal(key pairKey) string {
	if _, ok := m.failures[key]; ok {
		return signalReport
	}
	if _, ok := m.connected[key]; ok {
		return ""
	}
	if _, ok := m.attempts[key]; ok {
		return signalRetry
	}
	return ""
}

// introduced records a direct introduction for both addresses.
func (m adaptiveMemory) introduced(now time.Time, key pairKey, game string) {
	for _, ip := range key {
		m.intros[ip] = append(m.intros[ip], intro{key, game, now})
	}
}

// played marks every pair ip was recently introduced to directly for game as
// connected, and returns them.
func (m adaptiveMemory) played(now time.Time, ip netip.Addr, game string) []pairKey {
	var out []pairKey
	for _, in := range m.intros[ip] {
		if in.game == game {
			m.connected[in.key] = now
			delete(m.failures, in.key)
			out = append(out, in.key)
		}
	}
	return out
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
	for k, at := range m.connected {
		if now.Sub(at) >= keep {
			delete(m.connected, k)
		}
	}
	for ip, list := range m.intros {
		list = slices.DeleteFunc(list, func(in intro) bool { return now.Sub(in.at) >= keep })
		if len(list) == 0 {
			delete(m.intros, ip)
		} else {
			m.intros[ip] = list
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

// filtering is what a client's NAT admits, read from the ERT probes.
type filtering int

const (
	filterUnknown filtering = iota
	// filterOpen admits an address the client never contacted (IP probes).
	filterOpen
	// filterAddress admits another port of a contacted address (port probe).
	filterAddress
	// filterPort admits only the exact endpoints the client contacted.
	filterPort
)

func (f filtering) String() string {
	return [...]string{"unknown", "open", "address", "port"}[f]
}

// filtering classifies c once its ERT is over; a probe that is not
// configured, or skipped, leaves the answer unknown rather than restricted.
func (s *Service) filtering(c *client) filtering {
	if t, _, _ := detectNAT(c); t == nn.NoNAT || c.find(serverIPPortProbe) != nil ||
		(c.find(serverIPProbe) != nil && !probedMappingSentTo(c, roleIPProbe)) {
		return filterOpen
	}
	if c.find(serverPortProbe) != nil {
		return filterAddress
	}
	if c.ertDone && !s.opts.SkipERT && s.opts.PortProbe != nil {
		return filterPort
	}
	return filterUnknown
}

// probedMappingSentTo reports that the mapping ERT probes go to (sendERT) also
// sent an INIT to probe r's socket (natneg2 on the IP probe), so its reply proves nothing.
func probedMappingSentTo(c *client, r role) bool {
	target := c.find(serverGP)
	if target == nil {
		target = c.find(serverNN1)
	}
	if target == nil {
		return false
	}
	for _, in := range c.inits {
		if in.drv != nil && in.drv.role == r && in.addr == target.addr {
			return true
		}
	}
	return false
}

// directFails predicts that hole punching cannot open the pair: a NAT that
// maps each destination to a new port reaches only a peer admitting new ports
// of its address, since clients answer the ping's source (docs/services/natneg.md#adaptive-signals).
func (s *Service) directFails(c0, c1 *client) bool {
	sym0, sym1 := symmetricMapping(c0), symmetricMapping(c1)
	switch {
	case !sym0 && !sym1:
		return false
	case sym0 && sym1:
		return true
	case c0.publicIP == c1.publicIP:
		// They are sent private addresses, which public filtering says nothing about.
		return true
	case sym0:
		c0, c1 = c1, c0
	}
	f := s.filtering(c0)
	return f != filterOpen && f != filterAddress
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
		if _, proved := s.adaptive.connected[key]; sess.signal == "" && !proved && s.directFails(c0, c1) {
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
	if s.opts.Mode == relay.ModeAdaptive {
		s.adaptive.introduced(now, key, sess.gamename)
	}
	if c0.publicIP == c1.publicIP {
		c1.connectTo, c0.connectTo = c0.private, c1.private
	} else {
		c1.connectTo, c0.connectTo = resolveNAT(c0), resolveNAT(c1)
	}
	return true
}

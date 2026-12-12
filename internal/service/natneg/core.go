package natneg

import (
	"net/netip"
	"time"

	nn "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/natneg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/relay"
)

var zeroAddr = netip.AddrPortFrom(netip.IPv4Unspecified(), 0)

// addrInfo is one observed source address (NatNegSessionAddressInfo).
type addrInfo struct {
	at   time.Time
	typ  serverType
	addr netip.AddrPort
	drv  *driver
}

// client is one side of a session (NatNegSessionClient).
type client struct {
	version     uint8
	cookie      uint32
	gotClient   bool
	useGamePort bool
	initTime    time.Time
	private     netip.AddrPort
	publicIP    netip.Addr
	inits       []addrInfo

	erts       []addrInfo
	lastERT    time.Time
	ertResends int
	ertDone    bool

	connectTo      netip.AddrPort
	lastConnect    time.Time
	ackTime        time.Time
	connectResends int
}

func (c *client) find(typ serverType) *addrInfo {
	list := c.inits
	if typ >= serverIPPortProbe {
		list = c.erts
	}
	for i := range list {
		if list[i].typ == typ {
			return &list[i]
		}
	}
	return nil
}

func (c *client) gotRemoteData() uint8 {
	if c.find(serverIPPortProbe) != nil || c.find(serverIPProbe) != nil {
		return 1
	}
	return 0
}

// complete reports a client whose expected addresses have all arrived.
func (c *client) complete(waitERT bool) bool {
	if !c.lastConnect.IsZero() {
		return true
	}
	expected := 2
	if c.version >= 3 {
		expected = 3
	}
	if c.useGamePort {
		expected++
	}
	if !c.ertDone && waitERT {
		expected += 3
	}
	return len(c.inits)+len(c.erts) >= expected
}

// session is one cookie's negotiation (NatNegSession).
type session struct {
	cookie   uint32
	created  time.Time
	gamename string
	clients  [2]client
	route    string
	signal   string
}

func (s *Service) waitERT() bool { return s.opts.Mode != relay.ModeRelay }

func (s *Service) complete(sess *session) bool {
	return sess.clients[0].complete(s.waitERT()) && sess.clients[1].complete(s.waitERT())
}

func (s *Service) handleInit(drv *driver, from netip.AddrPort, p nn.Packet) {
	in := p.Init
	// Upstream's INIT_ACK loses the client index and local address (docs/services/natneg.md).
	var gamePort uint8
	if in.UseGamePort != 0 {
		gamePort = 1
	}
	s.send(drv, from, nn.Packet{Version: p.Version, Type: nn.InitAck, Cookie: p.Cookie,
		Init: nn.InitBody{PortType: in.PortType, UseGamePort: gamePort, Local: zeroAddr}})
	if in.ClientIndex > 1 {
		s.log.Debug("natneg init ignored", "ip", from.Addr().String(), "cookie", p.Cookie,
			"client_index", int(in.ClientIndex), "reason", "client-index")
		return
	}
	now := s.rt.Now()
	sess := s.sessions[p.Cookie]
	if sess == nil {
		if len(s.sessions) >= s.opts.MaxSessions {
			s.log.Warn("natneg session limit reached", "ip", from.Addr().String(), "cookie", p.Cookie,
				"limit", s.opts.MaxSessions)
			return
		}
		sess = &session{cookie: p.Cookie, created: now}
		for i := range sess.clients {
			sess.clients[i].cookie = p.Cookie
			sess.clients[i].ertDone = s.opts.SkipERT
		}
		s.sessions[p.Cookie] = sess
	}
	if in.Gamename != "" {
		sess.gamename = in.Gamename
	}
	c := &sess.clients[in.ClientIndex]
	first := !c.gotClient
	c.initTime, c.gotClient, c.version = now, true, p.Version
	if in.UseGamePort != 0 {
		c.useGamePort = true
	}
	if in.Local.Port() != 0 || !c.private.IsValid() {
		c.private = in.Local
	}
	info := addrInfo{at: now, typ: portServer(in.PortType), addr: from, drv: drv}
	if c.find(info.typ) != nil {
		return
	}
	c.inits = append(c.inits, info)
	c.publicIP = from.Addr()
	if first {
		s.log.Info("natneg client", "ip", from.Addr().String(), "port", int(from.Port()), "cookie", p.Cookie,
			"client_index", int(in.ClientIndex), "game", sess.gamename, "version", int(p.Version),
			"private", c.private.String(), "use_game_port", c.useGamePort)
	}
	if c.lastERT.IsZero() && !c.ertDone {
		s.sendERTRequests(c)
	}
	if s.complete(sess) {
		s.sendNegotiated(sess)
	}
}

func (s *Service) handleERTAck(drv *driver, from netip.AddrPort, p nn.Packet) {
	// An ack on any socket but the IP and IP+port probes counts as the port probe, as upstream.
	typ := serverPortProbe
	switch drv.role {
	case roleIPPortProbe:
		typ = serverIPPortProbe
	case roleIPProbe:
		typ = serverIPProbe
	}
	sess := s.sessions[p.Cookie]
	if sess == nil {
		s.log.Debug("natneg ert ack unknown", "ip", from.Addr().String(), "cookie", p.Cookie)
		return
	}
	rec := addrInfo{at: s.rt.Now(), typ: typ, addr: from, drv: drv}
	for i := range sess.clients {
		c := &sess.clients[i]
		if c.publicIP == from.Addr() {
			if c.find(typ) == nil {
				c.erts = append(c.erts, rec)
			}
			return
		}
	}
}

// clientAt finds the client one of whose INITs came from addr.
func (sess *session) clientAt(addr netip.AddrPort) *client {
	for i := range sess.clients {
		c := &sess.clients[i]
		if !c.publicIP.IsValid() || c.publicIP != addr.Addr() {
			continue
		}
		for _, in := range c.inits {
			if in.addr.Port() == addr.Port() {
				return c
			}
		}
	}
	return nil
}

func (s *Service) handleConnectAck(from netip.AddrPort, p nn.Packet) {
	sess := s.sessions[p.Cookie]
	if sess == nil {
		return
	}
	c := sess.clientAt(from)
	if c == nil {
		return
	}
	c.ackTime = s.rt.Now()
	s.log.Debug("natneg connect acknowledged", "ip", from.Addr().String(), "cookie", p.Cookie)
	if !sess.clients[0].ackTime.IsZero() && !sess.clients[1].ackTime.IsZero() {
		s.endSession(sess, "acknowledged", false)
	}
}

// sendERTRequests probes c from each probe socket it has not answered yet.
func (s *Service) sendERTRequests(c *client) {
	c.lastERT = s.rt.Now()
	if c.find(serverGP) == nil && c.find(serverNN1) == nil {
		return
	}
	for _, p := range []struct {
		typ serverType
		r   role
	}{{serverPortProbe, rolePortProbe}, {serverIPProbe, roleIPProbe}, {serverIPPortProbe, roleIPPortProbe}} {
		if c.find(p.typ) == nil {
			s.sendERT(c, p.r)
		}
	}
}

func (s *Service) sendERT(c *client, r role) {
	target := c.find(serverGP)
	if target == nil {
		target = c.find(serverNN1)
	}
	if target == nil {
		return
	}
	if s.probes[r] == nil {
		s.log.Debug("natneg ert skipped", "probe", r.String(), "reason", "unset", "cookie", c.cookie)
		return
	}
	s.send(s.probes[r], target.addr, nn.Packet{Version: c.version, Type: nn.ERTTest, Cookie: c.cookie,
		Init: nn.InitBody{Local: zeroAddr}})
}

func (s *Service) resendERT(c *client, now time.Time) {
	if c.ertDone {
		return
	}
	if c.lastERT.IsZero() || now.Sub(c.lastERT) > s.opts.RetryInterval {
		c.ertResends++
		s.sendERTRequests(c)
		if c.ertResends >= maxResends {
			c.ertDone = true
		}
	}
}

func (s *Service) sendConnect(c *client, to netip.AddrPort) {
	if !to.IsValid() {
		return
	}
	for _, in := range c.inits {
		s.send(in.drv, in.addr, nn.Packet{Version: c.version, Type: nn.Connect, Cookie: c.cookie,
			Connect: nn.ConnectBody{Remote: to, GotYourData: c.gotRemoteData(), Finished: nn.FinishedNoError}})
	}
}

func (s *Service) sendDeadbeat(c *client) {
	s.log.Info("natneg deadbeat", "ip", c.publicIP.String(), "cookie", c.cookie)
	for _, in := range c.inits {
		s.send(in.drv, in.addr, nn.Packet{Version: c.version, Type: nn.Connect, Cookie: c.cookie,
			Connect: nn.ConnectBody{Remote: zeroAddr, GotYourData: c.gotRemoteData(), Finished: nn.FinishedDeadbeat}})
	}
}

func (s *Service) endSession(sess *session, reason string, deadbeat bool) {
	delete(s.sessions, sess.cookie)
	if deadbeat {
		for i := range sess.clients {
			if sess.clients[i].gotClient {
				s.sendDeadbeat(&sess.clients[i])
			}
		}
	}
	s.log.Info("natneg session ended", "cookie", sess.cookie, "game", sess.gamename, "reason", reason,
		"route", sess.route)
}

// sendNegotiated sends each client its CONNECT once, choosing the route the
// first time (route.go).
func (s *Service) sendNegotiated(sess *session) {
	c0, c1 := &sess.clients[0], &sess.clients[1]
	if !c0.lastConnect.IsZero() && !c1.lastConnect.IsZero() {
		return
	}
	now := s.rt.Now()
	if sess.route == "" {
		if !s.chooseRoute(sess, now) {
			return
		}
	}
	for _, i := range []int{1, 0} {
		c := &sess.clients[i]
		if !c.lastConnect.IsZero() {
			continue
		}
		c.lastConnect = now
		natType, _, _ := detectNAT(c)
		s.log.Info("natneg connect", "ip", c.publicIP.String(), "cookie", sess.cookie, "client_index", i,
			"game", sess.gamename, "to", c.connectTo.String(), "route", sess.route, "signal", sess.signal, "nat_type", natType.String(),
			"symmetric_mapping", symmetricMapping(c), "filtering", s.filtering(c).String())
		s.sendConnect(c, c.connectTo)
	}
}

func (s *Service) tick(now time.Time) {
	for _, sess := range s.sessions {
		age := now.Sub(sess.created)
		switch {
		case age > s.opts.DeadbeatTimeout && (!sess.clients[0].gotClient || !sess.clients[1].gotClient):
			s.endSession(sess, "partner-missing", true)
		case age > s.opts.DeadbeatTimeout && !s.complete(sess):
			s.endSession(sess, "incomplete", false)
		case s.complete(sess):
			s.sendNegotiated(sess)
		}
	}
	for _, sess := range s.sessions {
		s.resendERT(&sess.clients[0], now)
		s.resendERT(&sess.clients[1], now)
	}
	for _, sess := range s.sessions {
		done := true
		for i := range sess.clients {
			c := &sess.clients[i]
			if !c.lastConnect.IsZero() && c.ackTime.IsZero() && now.Sub(c.lastConnect) > s.opts.RetryInterval &&
				c.connectResends <= maxResends {
				c.lastConnect = now
				c.connectResends++
				s.sendConnect(c, c.connectTo)
			}
			if c.ackTime.IsZero() && c.connectResends <= maxResends {
				done = false
			}
		}
		// Upstream required both to exhaust their resends, keeping one-sided acks forever.
		if done {
			s.endSession(sess, "connect-retries", false)
		}
	}
	s.adaptive.expire(now, s.opts.AdaptiveMemory)
}

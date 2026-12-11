package qr

import (
	"context"
	"math/rand/v2"
	"net"
	"net/netip"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/qr2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
)

// probe is one new server the prober is querying (qr.service ProbeInfo).
type probe struct {
	addr     netip.AddrPort
	prequery bool
	retries  int
}

// ServeProber runs the prober on conn (upstream UDP 16500); without it no
// server is probed. docs/services/qr.md#prober.
func (s *Service) ServeProber(ctx context.Context, conn *net.UDPConn, allowed func(netip.Addr) bool) error {
	s.rt.Mu.Lock()
	s.probeConn = conn
	s.rt.Mu.Unlock()
	defer func() {
		s.rt.Mu.Lock()
		if s.probeConn == conn {
			s.probeConn = nil
		}
		s.rt.Mu.Unlock()
	}()
	return s.rt.ServeUDP(ctx, conn, "qrprobe", allowed, s.handleProbeReply)
}

func (s *Service) probe(srv *registry.Server) {
	if s.probeConn == nil || !srv.Addr.IsValid() {
		return
	}
	p := &probe{addr: srv.Addr, prequery: srv.Game != nil && srv.Game.BackendFlags&catalog.FlagQueryChallenge != 0}
	s.probes[srv.Key] = p
	s.sendProbe(p)
}

func (s *Service) sendProbe(p *probe) {
	pkt := qr2.QueryPacket()
	if p.prequery {
		pkt = qr2.PrequeryPacket()
	}
	s.probeConn.WriteToUDPAddrPort(pkt, p.addr)
	s.rt.Log.Debug("server probed", "ip", p.addr.Addr().String(), "port", int(p.addr.Port()), "prequery", p.prequery)
}

func (s *Service) resendProbes() {
	for key, p := range s.probes {
		if p.retries >= s.opts.ProbeRetries || s.probeConn == nil {
			delete(s.probes, key)
			continue
		}
		p.retries++
		s.sendProbe(p)
	}
}

func (s *Service) handleProbeReply(ctx context.Context, d service.Datagram) error {
	if len(d.Data) < 6 {
		return nil
	}
	srv := s.reg.ByAddr(d.From)
	if srv == nil {
		s.rt.Log.Debug("probe reply from unknown server", "ip", d.From.Addr().String(), "port", int(d.From.Port()))
		return nil
	}
	delete(s.probes, srv.Key)
	srv.AllowUnsolicitedUDP = true
	srv.ICMPAddress = d.From.String()
	s.rt.Log.Debug("probe answered", "ip", d.From.Addr().String(), "port", int(d.From.Port()), "server", srv.Key)
	return nil
}

type msgKey struct {
	to   netip.AddrPort
	inst [4]byte
	id   uint32
}

// pending is a client message awaiting the game's ack (qr.service QRMessage).
type pending struct {
	data    []byte
	conn    *net.UDPConn
	retries int
	last    time.Time
}

// SendClientMessage forwards data to the game server at to, resending until
// acknowledged. The caller holds the master Runtime.Mu.
func (s *Service) SendClientMessage(from, to netip.AddrPort, data []byte) bool {
	srv := s.reg.ByAddr(to)
	if srv == nil || srv.Conn == nil {
		s.rt.Log.Debug("client message for unknown server", "ip", from.Addr().String(),
			"to", to.String(), "bytes", len(data))
		return false
	}
	k := msgKey{to: to, inst: srv.InstanceKey, id: rand.Uint32()}
	p := &pending{data: append([]byte(nil), data...), conn: srv.Conn, last: s.rt.Now()}
	s.messages[k] = p
	s.sendMessage(k, p)
	s.rt.Log.Debug("client message forwarded", "ip", from.Addr().String(), "to", to.String(),
		"bytes", len(data), "id", k.id)
	return true
}

// ClientMessage is SendClientMessage for callers outside the master
// runtime (natneg, for example).
func (s *Service) ClientMessage(from, to netip.AddrPort, data []byte) bool {
	s.rt.Mu.Lock()
	defer s.rt.Mu.Unlock()
	return s.SendClientMessage(from, to, data)
}

func (s *Service) sendMessage(k msgKey, p *pending) {
	p.conn.WriteToUDPAddrPort(qr2.ClientMessagePacket(k.inst, k.id, p.data), k.to)
}

func (s *Service) ack(from netip.AddrPort, inst [4]byte, id uint32) {
	delete(s.messages, msgKey{to: from, inst: inst, id: id})
}

func (s *Service) resendMessages() {
	now := s.rt.Now()
	for k, p := range s.messages {
		if p.retries >= s.opts.MessageRetries {
			delete(s.messages, k)
			continue
		}
		if now.Sub(p.last) < s.opts.MessageResend {
			continue
		}
		p.last = now
		p.retries++
		s.sendMessage(k, p)
	}
}

// PendingMessages is the number of unacknowledged client messages.
func (s *Service) PendingMessages() int { return len(s.messages) }

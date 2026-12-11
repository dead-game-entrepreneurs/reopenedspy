package qr

import (
	"maps"
	"net"
	"net/netip"
	"strconv"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gsmsalg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kvreader"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/qr2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
)

// v1ChallengeLen bounds QR version 1 challenges: old Unreal-engine games
// ignore anything longer (upstream V1_MAX_CHALLENGE_LEN).
const v1ChallengeLen = 8

// heartbeat is one heartbeat in either version (upstream MMPushRequest).
type heartbeat struct {
	version int
	from    netip.AddrPort
	inst    [4]byte
	conn    *net.UDPConn
	// addr is the server's query address (v1: from's IP and the
	// \heartbeat\ port; v2: from).
	addr           netip.AddrPort
	keys           map[string]string
	players, teams []map[string]string
	// replace swaps the keys and rows instead of merging them (v2).
	replace bool
}

// result is a task's outcome (upstream MMTaskResponse).
type result struct {
	err       string
	challenge string
	server    *registry.Server
	// silent means no reply at all (v1 validation of a listed server).
	silent bool
	// event, when set, is announced once the reply is sent (upstream's
	// AMQP events reached other services after the reply).
	event *registry.Kind
}

func kind(k registry.Kind) *registry.Kind { return &k }

// announce publishes a task's event.
func (s *Service) announce(res result) {
	if res.event != nil {
		s.reg.Publish(*res.event, res.server)
	}
}

// find is upstream GetServerKey_FromRequest: v1 looks up QR1MAP first.
func (s *Service) find(version int, inst [4]byte, from netip.AddrPort) *registry.Server {
	if version == 1 {
		if srv := s.reg.ByQR1(from); srv != nil {
			return srv
		}
	}
	return s.reg.ByInstance(inst, from)
}

// heartbeat is upstream PerformHeartbeat.
func (s *Service) heartbeat(hb heartbeat) result {
	statechanged := 1
	if v, ok := hb.keys["statechanged"]; ok {
		statechanged = kvreader.Atoi(v)
	}
	srv := s.find(hb.version, hb.inst, hb.from)
	if srv != nil && srv.Deleted && srv.PendingChallenge != "" && srv.Addr == hb.addr && statechanged != 2 {
		// Still waiting for the answer: resend the same challenge, so an answer
		// already in flight is not refused (docs/services/qr.md#registration).
		s.writeServerData(srv, hb)
		return result{challenge: srv.PendingChallenge, server: srv}
	}
	if srv == nil || statechanged == 3 || srv.Deleted {
		gamename, ok := hb.keys["gamename"]
		if !ok {
			return result{err: "No gamename supplied"}
		}
		game, ok := s.rt.Catalog.ByName(gamename)
		if !ok || game.SecretKey == "" {
			return result{err: "No such gamename"}
		}
		id := s.reg.ServerID(hb.addr)
		key := gamename + ":" + strconv.Itoa(id) + ":"
		challenge := qr2.NewChallenge(nil, hb.from, game.BackendFlags&catalog.FlagQueryChallenge != 0)
		response := gsmsalg.Response(challenge, game.SecretKey, 0)
		if hb.version == 1 {
			challenge = challenge[:v1ChallengeLen]
			response = response[:min(len(response), v1ChallengeLen)]
		}
		srv = s.reg.Ensure(key)
		s.writeServerData(srv, hb)
		setDeleted(srv, true, hb.version != 1)
		srv.ID, srv.Game, srv.Version = id, game, hb.version
		srv.From, srv.Addr, srv.Conn = hb.from, hb.addr, hb.conn
		srv.Challenge, srv.PendingChallenge = response, challenge
		return result{challenge: challenge, server: srv}
	}
	if statechanged == 2 {
		setDeleted(srv, true, true)
		srv.PendingChallenge = ""
		s.rt.Log.Info("server exited", "ip", hb.from.Addr().String(), "port", int(hb.from.Port()), "server", srv.Key)
		return result{server: srv, event: kind(registry.DeleteServer)}
	}
	srv.Updates++
	ev := registry.UpdateServer
	if srv.Updates == 1 && hb.version == 1 {
		ev = registry.NewServer
	}
	s.writeServerData(srv, hb)
	if ev == registry.NewServer {
		s.logListed(srv)
	}
	return result{server: srv, event: kind(ev)}
}

// writeServerData is upstream WriteServerData and WriteLastHeartbeatTime.
func (s *Service) writeServerData(srv *registry.Server, hb heartbeat) {
	s.reg.SetAddr(hb.addr, srv.Key)
	if hb.inst == [4]byte{} {
		s.reg.SetQR1(hb.addr, srv.Key)
		if hb.addr.Port() != hb.from.Port() {
			s.reg.SetQR1(hb.from, srv.Key)
		}
	}
	s.reg.SetInstance(hb.inst, hb.addr, srv.Key)
	srv.InstanceKey = hb.inst
	if hb.conn != nil {
		srv.Conn = hb.conn
	}
	if hb.replace {
		if len(hb.keys) > 0 {
			srv.Keys = maps.Clone(hb.keys)
		}
		srv.Players, srv.Teams = cloneRows(hb.players), cloneRows(hb.teams)
	} else {
		maps.Copy(srv.Keys, hb.keys)
		srv.Players = mergeRows(srv.Players, hb.players)
		srv.Teams = mergeRows(srv.Teams, hb.teams)
	}
	srv.LastHeartbeat = s.rt.Now()
}

func cloneRows(rows []map[string]string) []map[string]string {
	out := make([]map[string]string, len(rows))
	for i, r := range rows {
		out[i] = maps.Clone(r)
	}
	return out
}

// mergeRows is HMSET into each row's hash: values merge, rows stay.
func mergeRows(have, add []map[string]string) []map[string]string {
	for i, r := range add {
		for len(have) <= i {
			have = append(have, map[string]string{})
		}
		maps.Copy(have[i], r)
	}
	return have
}

func setDeleted(srv *registry.Server, deleted, resetCount bool) {
	srv.Deleted = deleted
	if resetCount {
		srv.Updates = 0
	}
}

// validate is upstream PerformValidate (a challenge response).
func (s *Service) validate(version int, inst [4]byte, from netip.AddrPort, response string) result {
	srv := s.find(version, inst, from)
	if srv == nil {
		return result{err: "Server not registered"}
	}
	chopped := response
	if len(chopped) > len(srv.Challenge) {
		chopped = chopped[:len(srv.Challenge)]
	}
	switch {
	case chopped != srv.Challenge:
		return result{err: "Invalid challenge response", server: srv}
	case srv.Deleted:
		setDeleted(srv, false, version != 1)
		srv.PendingChallenge = ""
		// Version 1 announces the server at its first status reply instead.
		if version != 1 {
			srv.Updates++
			s.logListed(srv)
			return result{server: srv, event: kind(registry.NewServer)}
		}
	case version == 1:
		return result{server: srv, silent: true}
	}
	return result{server: srv}
}

func (s *Service) logListed(srv *registry.Server) {
	s.rt.Log.Info("server registered", "ip", srv.Addr.Addr().String(), "port", int(srv.Addr.Port()),
		"game", srv.Game.Name, "server", srv.Key, "qr_version", srv.Version)
}

// keepalive is upstream PerformKeepalive.
func (s *Service) keepalive(version int, inst [4]byte, from netip.AddrPort) *registry.Server {
	srv := s.find(version, inst, from)
	if srv != nil {
		srv.LastHeartbeat = s.rt.Now()
	}
	return srv
}

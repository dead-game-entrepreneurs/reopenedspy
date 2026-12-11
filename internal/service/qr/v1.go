package qr

import (
	"log/slog"
	"net/netip"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kvreader"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
)

// handleV1 dispatches a QR version 1 text datagram (upstream V1Handler.cpp).
func (s *Service) handleV1(d service.Datagram) error {
	msg := kvreader.Parse(string(d.Data))
	log := s.rt.Log.With("ip", d.From.Addr().String(), "port", int(d.From.Port()))
	switch msg.Key(0) {
	case "heartbeat":
		port := uint16(kvreader.Atoi(msg.Value("heartbeat")))
		if port == 0 {
			port = d.From.Port()
		}
		query := netip.AddrPortFrom(d.From.Addr(), port)
		keys := map[string]string{}
		for _, p := range msg.Pairs[1:] {
			keys[p.Key] = p.Value
		}
		log.Debug("qr1 heartbeat", "query_port", int(port), "keys", len(keys))
		res := s.heartbeat(heartbeat{version: 1, from: d.From, conn: d.Conn, addr: query, keys: keys})
		switch {
		case res.err != "":
			// Upstream sends no \error\: some games answer it with more errors.
			log.Info("heartbeat refused", "reason", res.err, "qr_version", 1)
		case res.challenge != "":
			s.sendBoth(d, query, `\secure\`+res.challenge)
		default:
			s.sendBoth(d, query, `\status\`)
		}
		s.announce(res)
	case "validate":
		res := s.validate(1, [4]byte{}, d.From, msg.Value("validate"))
		switch {
		case res.err != "":
			log.Info("challenge refused", "reason", res.err, "qr_version", 1)
		case !res.silent:
			d.Conn.WriteToUDPAddrPort([]byte(`\status\`), res.server.Addr)
		}
	case "echo":
		if s.keepalive(1, [4]byte{}, d.From) != nil {
			d.Reply([]byte(`\echo\` + msg.ValueAt(0)))
		}
	default:
		s.heartbeatData(d, msg, log)
	}
	return nil
}

// sendBoth sends to the query address and, when different, the sender:
// Rogue Spear wants the query port, THPS4 (PS2) the heartbeat port.
func (s *Service) sendBoth(d service.Datagram, query netip.AddrPort, msg string) {
	d.Conn.WriteToUDPAddrPort([]byte(msg), query)
	if query != d.From {
		d.Reply([]byte(msg))
	}
}

// heartbeatData is a \status\ reply: server keys and player_N keys up to
// \final\ (upstream handle_v1_heartbeat_data).
func (s *Service) heartbeatData(d service.Datagram, msg kvreader.Reader, log *slog.Logger) {
	keys := map[string]string{}
	columns := map[string][]string{}
	var order []string
	for _, p := range msg.Pairs {
		if name, id, ok := playerKey(p.Key); ok {
			col, seen := columns[name]
			if !seen {
				order = append(order, name)
			}
			if len(col) <= id {
				col = append(col, p.Value)
			} else {
				col[id] = p.Value
			}
			columns[name] = col
			continue
		}
		if p.Key == "final" {
			break
		}
		keys[p.Key] = p.Value
	}
	var players []map[string]string
	for _, name := range order {
		for i, v := range columns[name] {
			for len(players) <= i {
				players = append(players, map[string]string{})
			}
			if v != "" {
				players[i][name] = v
			}
		}
	}
	log.Debug("qr1 status", "keys", len(keys), "players", len(players))
	res := s.heartbeat(heartbeat{version: 1, from: d.From, conn: d.Conn, addr: d.From, keys: keys, players: players})
	if res.err != "" {
		log.Info("heartbeat refused", "reason", res.err, "qr_version", 1)
	}
	s.announce(res)
}

// playerKey splits "name_N" (upstream isPlayerString; "name_" is player 0).
func playerKey(key string) (string, int, bool) {
	last := strings.LastIndexByte(key, '_')
	if last <= 0 {
		return "", 0, false
	}
	num := key[last+1:]
	for i := 0; i < len(num); i++ {
		if num[i] < '0' || num[i] > '9' {
			return "", 0, false
		}
	}
	return key[:last], kvreader.Atoi(num), true
}

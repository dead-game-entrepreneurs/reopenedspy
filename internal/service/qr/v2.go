package qr

import (
	"encoding/binary"
	"errors"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/qr2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
)

var errShort = errors.New("qr2: short packet")

// handleV2 dispatches a QR version 2 datagram (upstream V2Handler.cpp):
// type, 4-byte instance key, body.
func (s *Service) handleV2(d service.Datagram) error {
	r := qr2.NewReader(d.Data)
	typ := r.Byte()
	if r.Remaining() < qr2.InstanceKeyLen {
		return errShort
	}
	var key qr2.Key
	copy(key[:], r.Bytes(qr2.InstanceKeyLen))
	log := s.rt.Log.With("ip", d.From.Addr().String(), "port", int(d.From.Port()))
	switch typ {
	case qr2.Available:
		gamename := r.String()
		status := uint32(0)
		if g, ok := s.rt.Catalog.ByName(gamename); ok {
			status = uint32(g.Availability)
		}
		log.Debug("qr2 available", "gamename", gamename, "status", status)
		d.Reply(qr2.AvailablePacket(status))
	case qr2.Heartbeat:
		hb := qr2.ParseHeartbeat(r.Rest())
		log.Debug("qr2 heartbeat", "keys", len(hb.Keys), "players", len(hb.Players), "teams", len(hb.Teams))
		res := s.heartbeat(heartbeat{
			version: 2, from: d.From, inst: key, conn: d.Conn, addr: d.From,
			keys: hb.Keys, players: hb.Players, teams: hb.Teams, replace: true,
		})
		switch {
		case res.err != "":
			log.Info("heartbeat refused", "reason", res.err, "qr_version", 2)
			d.Reply(qr2.ErrorPacket(key, 1, res.err))
		case res.challenge != "":
			d.Reply(qr2.ChallengePacket(key, res.challenge))
		}
		s.announce(res)
	case qr2.Challenge:
		res := s.validate(2, key, d.From, r.String())
		if res.err != "" {
			log.Info("challenge refused", "reason", res.err, "qr_version", 2)
			d.Reply(qr2.ErrorPacket(key, 1, res.err))
			return nil
		}
		d.Reply(qr2.RegisteredPacket(key))
		s.announce(res)
	case qr2.Keepalive:
		if s.keepalive(2, key, d.From) != nil {
			d.Reply(qr2.KeepalivePacket(key, uint32(s.rt.Now().Unix())))
		}
	case qr2.ClientMsgAck:
		var id uint32
		if b := r.Bytes(4); b != nil {
			id = binary.LittleEndian.Uint32(b)
		}
		log.Debug("qr2 client message ack", "id", id)
		s.ack(d.From, key, id)
	default:
		log.Debug("qr2 unknown packet", "type", int(typ))
	}
	return nil
}

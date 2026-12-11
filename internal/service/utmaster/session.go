package utmaster

import (
	"net/netip"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/unreal"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
)

type connState uint8

const (
	waitChallengeResponse connState = iota
	waitApprovedResponse
	waitRequest
)

// Game-client request IDs (upstream EClientIncomingRequest).
const (
	clientServerList    = 0
	clientMOTD          = 1
	clientCommunityData = 3
)

// Game-server request IDs (upstream EServerIncomingRequest).
const (
	serverHeartbeat       = 1
	serverStatsUpdate     = 2
	serverPackagesVersion = 4
)

// Master-to-server message IDs (upstream EServerOutgoingRequest).
const (
	outDetectedPorts = 1
	outMatchID       = 3
	outPackagesData  = 4
)

// noStatsID is the stats ID that suppresses the match-ID message.
const noStatsID = 0xffffffff

// modernVersion is the first UT2004 build; older builds are UT2003.
const modernVersion = 3000

type conn struct {
	state   connState
	client  *mapping
	version uint32
	statsID uint32
	// server is the address last registered by this connection's heartbeats.
	server netip.AddrPort
}

var connKey = service.NewKey[conn]("utmaster")

func (s *Service) handle(ss *service.Session, body []byte) (service.Outcome, error) {
	c := service.State(ss, connKey)
	r := unreal.NewReader(body)
	switch c.state {
	case waitChallengeResponse:
		return s.challengeResponse(ss, c, r)
	case waitApprovedResponse:
		c.state = waitRequest
		if c.client.Server {
			s.uplinkInfo(ss, c, r)
		} else {
			ss.Send(new(unreal.Writer).String("VERIFIED").Frame())
		}
		return service.Keep, nil
	}
	id := r.Byte()
	if c.client.Server {
		switch id {
		case serverHeartbeat:
			s.heartbeat(ss, c, r)
			return service.Keep, nil
		case serverStatsUpdate:
			data := r.String(false)
			ss.Log.Debug("utmaster stats update", "bytes", len(data))
			return service.Keep, nil
		case serverPackagesVersion:
			s.packagesVersion(ss, c, r)
			return service.Keep, nil
		}
	} else {
		switch id {
		case clientServerList:
			return s.serverList(ss, c, r)
		case clientMOTD:
			return s.motd(ss, c)
		case clientCommunityData:
			return s.communityData(ss, c, r)
		}
	}
	return service.Close, service.Errorf("unhandled request type %d", id)
}

func (s *Service) challengeResponse(ss *service.Session, c *conn, r *unreal.Reader) (service.Outcome, error) {
	r.String(false) // CD key hash; upstream never checks it
	r.String(false) // CD key response
	name := r.String(false)
	m, ok := s.clients[name]
	if !ok {
		ss.Send(new(unreal.Writer).String("DENIED").Frame())
		return service.Close, service.Errorf("unknown client %q", name)
	}
	c.client = m
	c.version = r.Uint32()
	var os byte
	if c.version >= modernVersion || !m.Server {
		os = r.Byte() - 3
	} else {
		r.Uint32()
		r.Byte()
	}
	language := r.String(false)
	c.statsID = 1234
	if c.version >= modernVersion {
		if m.Server {
			id := r.Uint32()
			r.Byte() // UTAN bans disabled
			if id == noStatsID || id > 0 {
				c.statsID = id
			}
		} else {
			r.Uint32() // GPU device ID
			r.Uint32() // GPU vendor ID
			r.Uint32() // CPU cycles
			r.Byte()   // running CPU
		}
	}
	ss.Log.Info("utmaster client identified", "client", name, "game", m.gamename, "version", c.version,
		"os", int(os), "language", language, "server", m.Server)
	if c.version >= modernVersion || m.Server {
		c.state = waitApprovedResponse
	} else {
		c.state = waitRequest
	}
	w := new(unreal.Writer).String("APPROVED")
	if !m.Server && c.version >= modernVersion {
		w.Uint32(3)
	}
	ss.Send(w.Frame())
	return service.Keep, nil
}

func (s *Service) uplinkInfo(ss *service.Session, c *conn, r *unreal.Reader) {
	port := uint32(s.opts.GamePort)
	w := new(unreal.Writer).Byte(outDetectedPorts)
	if c.version >= modernVersion {
		w.Uint32(120).Uint32(port + 1).Uint32(port).Uint32(port + 10)
	} else {
		w.Byte(0).Uint32(port)
	}
	ss.Send(w.Frame())
	behindNAT, uplink := r.Uint32(), r.Uint32()
	ss.Log.Debug("utmaster uplink info", "behind_nat", behindNAT, "gamespy_uplink", uplink)
}

func (s *Service) packagesVersion(ss *service.Session, c *conn, r *unreal.Reader) {
	version := r.Uint32()
	ss.Log.Debug("utmaster packages version", "version", version)
	if c.statsID != noStatsID {
		ss.Send(new(unreal.Writer).Byte(outMatchID).Uint32(c.statsID).Frame())
	}
	var newer []Package
	for _, p := range c.client.Packages {
		if p.Version > int(version) {
			newer = append(newer, p)
		}
	}
	if len(newer) == 0 {
		return
	}
	w := new(unreal.Writer).Byte(outPackagesData).CompactInt(len(newer))
	for _, p := range newer {
		w.String(p.GUID).String(p.MD5).Uint32(uint32(p.Version))
	}
	ss.Send(w.Frame())
}

func (s *Service) motd(ss *service.Session, c *conn) (service.Outcome, error) {
	w := new(unreal.Writer).String(c.client.MOTD)
	if c.version >= modernVersion {
		w.Uint32(0)
	}
	ss.Send(w.Frame())
	return service.Close, nil
}

func (s *Service) communityData(ss *service.Session, c *conn, r *unreal.Reader) (service.Outcome, error) {
	ss.Send(new(unreal.Writer).Byte(0).String(c.client.CommunityMOTD).Frame())
	version := int32(r.Uint32())
	for _, m := range c.client.Maps {
		if m.Version <= int(version) {
			continue
		}
		w := new(unreal.Writer)
		for i, text := range []string{m.Name, m.Description, m.URL} {
			w.Byte(1).Uint32(uint32(i)).Uint32(uint32(m.Version)).String(text)
		}
		ss.Send(w.Frame())
	}
	ss.Send(new(unreal.Writer).Byte(2).Frame())
	return service.Close, nil
}

func (s *Service) closed(ss *service.Session) {
	c := service.State(ss, connKey)
	if c.client != nil && c.client.Server && c.server.IsValid() {
		s.remove(c.server, "disconnected")
	}
}

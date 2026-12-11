// Package registry is the master server's shared state: the game servers QR
// registers and SB lists, replacing upstream's Redis QR database. Every
// method needs the master Runtime.Mu held. docs/services/registry.md.
package registry

import (
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kvreader"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
)

// Server is one game server (upstream's "gamename:id:" Redis hashes).
type Server struct {
	// Key is "gamename:id:" with the gamename as the heartbeat sent it.
	Key  string
	ID   int
	Game *catalog.Game
	// Addr is the public query address (wan_ip, wan_port).
	Addr netip.AddrPort
	// From is where heartbeats come from (qr_port); it differs from Addr
	// for QR version 1 games whose query port is not their heartbeat port.
	From        netip.AddrPort
	InstanceKey [4]byte
	Version     int
	// Deleted servers are not listed: unvalidated, exited or expired.
	Deleted bool
	// Updates counts heartbeats since registration (num_updates).
	Updates int
	// Challenge is the expected challenge response; PendingChallenge the
	// challenge sent and not yet answered ("" once validated or exited).
	Challenge, PendingChallenge string
	// Keys are the server's custom keys; Players and Teams its rows.
	Keys           map[string]string
	Players, Teams []map[string]string
	// Country is the assigned country code (the basic "country" field).
	Country string
	// AllowUnsolicitedUDP and ICMPAddress are set when the prober got a
	// reply; ICMPAddress keeps upstream's "ip:port" form.
	AllowUnsolicitedUDP bool
	ICMPAddress         string
	// Conn is the QR socket the server reports to (upstream driver).
	Conn          *net.UDPConn
	LastHeartbeat time.Time
}

// GroupID is the server's groupid key (0 when unset).
func (s *Server) GroupID() int { return kvreader.Atoi(s.Keys["groupid"]) }

// Kind is an event's type.
type Kind int

// Event kinds (upstream server.event messages \new\, \update\, \del\).
const (
	NewServer Kind = iota
	UpdateServer
	DeleteServer
)

func (k Kind) String() string {
	return [...]string{"new", "update", "del"}[k]
}

// Event announces a change to a server.
type Event struct {
	Kind   Kind
	Server *Server
}

type instanceAddr struct {
	key  [4]byte
	addr netip.AddrPort
}

// Registry holds the servers and their address indexes.
type Registry struct {
	rt      *service.Runtime
	servers map[string]*Server
	// byAddr, byInstance and byQR1 are upstream's IPMAP_, IPINSTMAP_ and
	// QR1MAP_ keys; they map to server keys.
	byAddr     map[netip.AddrPort]string
	byInstance map[instanceAddr]string
	byQR1      map[netip.AddrPort]string
	lastID     int
	annotators []func(Event)
	listeners  []func(Event)
}

// New creates an empty registry for the master runtime.
func New(rt *service.Runtime) *Registry {
	return &Registry{
		rt: rt, servers: map[string]*Server{}, byAddr: map[netip.AddrPort]string{},
		byInstance: map[instanceAddr]string{}, byQR1: map[netip.AddrPort]string{},
	}
}

// Annotate registers fn to see events before Subscribe listeners, so it may
// fill in fields (the country) they then read.
func (r *Registry) Annotate(fn func(Event)) { r.annotators = append(r.annotators, fn) }

// Subscribe registers fn for every event.
func (r *Registry) Subscribe(fn func(Event)) { r.listeners = append(r.listeners, fn) }

// Publish delivers an event to annotators, then listeners.
func (r *Registry) Publish(kind Kind, s *Server) {
	ev := Event{Kind: kind, Server: s}
	for _, fn := range r.annotators {
		fn(ev)
	}
	for _, fn := range r.listeners {
		fn(ev)
	}
}

// Get returns a server by key.
func (r *Registry) Get(key string) *Server { return r.servers[key] }

// Ensure returns the server with key, creating an empty one.
func (r *Registry) Ensure(key string) *Server {
	s, ok := r.servers[key]
	if !ok {
		s = &Server{Key: key, Keys: map[string]string{}}
		r.servers[key] = s
	}
	return s
}

func (r *Registry) lookup(key string, ok bool) *Server {
	if !ok {
		return nil
	}
	return r.servers[key]
}

// ByAddr finds the server last registered at a public address (IPMAP).
func (r *Registry) ByAddr(a netip.AddrPort) *Server {
	k, ok := r.byAddr[a]
	return r.lookup(k, ok)
}

// ByInstance finds a server by instance key and address (IPINSTMAP).
func (r *Registry) ByInstance(key [4]byte, a netip.AddrPort) *Server {
	k, ok := r.byInstance[instanceAddr{key, a}]
	return r.lookup(k, ok)
}

// ByQR1 finds a QR version 1 server by either of its addresses (QR1MAP).
func (r *Registry) ByQR1(a netip.AddrPort) *Server {
	k, ok := r.byQR1[a]
	return r.lookup(k, ok)
}

// SetAddr, SetInstance and SetQR1 point an index entry at a server.
func (r *Registry) SetAddr(a netip.AddrPort, key string) { r.byAddr[a] = key }

// SetInstance points an instance-key entry at a server.
func (r *Registry) SetInstance(k [4]byte, a netip.AddrPort, key string) {
	r.byInstance[instanceAddr{k, a}] = key
}

// SetQR1 points a QR version 1 address at a server.
func (r *Registry) SetQR1(a netip.AddrPort, key string) { r.byQR1[a] = key }

// ServerID reuses the ID of the server last at a, or allocates the next
// (upstream TryFindServerID, then INCR QRID).
func (r *Registry) ServerID(a netip.AddrPort) int {
	if s := r.ByAddr(a); s != nil {
		return s.ID
	}
	r.lastID++
	return r.lastID
}

// Servers lists a game's servers, deleted ones included, by ID.
func (r *Registry) Servers(gameID int) []*Server {
	var out []*Server
	for _, s := range r.servers {
		if s.Game != nil && s.Game.ID == gameID {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// All lists every server by key.
func (r *Registry) All() []*Server {
	out := make([]*Server, 0, len(r.servers))
	for _, s := range r.servers {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Len is the number of servers, deleted ones included.
func (r *Registry) Len() int { return len(r.servers) }

// GroupServers counts a group's listed servers (upstream numservers).
func (r *Registry) GroupServers(gameID, groupID int) int {
	n := 0
	for _, s := range r.servers {
		if !s.Deleted && s.Game != nil && s.Game.ID == gameID && s.GroupID() == groupID {
			n++
		}
	}
	return n
}

// Purge removes servers without a heartbeat for ttl (the Redis expiry of
// upstream's keys) and their index entries.
func (r *Registry) Purge(now time.Time, ttl time.Duration) []*Server {
	var gone []*Server
	for key, s := range r.servers {
		if now.Sub(s.LastHeartbeat) >= ttl {
			delete(r.servers, key)
			gone = append(gone, s)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	for a, k := range r.byAddr {
		if r.servers[k] == nil {
			delete(r.byAddr, a)
		}
	}
	for a, k := range r.byInstance {
		if r.servers[k] == nil {
			delete(r.byInstance, a)
		}
	}
	for a, k := range r.byQR1 {
		if r.servers[k] == nil {
			delete(r.byQR1, a)
		}
	}
	return gone
}

// Report lists every listed server as a hosted game: counts and settings
// only, never hostnames, player names or addresses (docs/services/registry.md#stats).
func (r *Registry) Report(rep *stats.Report) {
	for _, s := range r.All() {
		mode := strings.ToLower(s.Keys["gamemode"])
		if s.Deleted || s.Game == nil || mode == "exiting" {
			continue
		}
		l := stats.Lobby{
			ID:         "server-" + strconv.Itoa(s.ID),
			State:      stats.Waiting,
			Players:    kvreader.Atoi(s.Keys["numplayers"]),
			GameType:   stats.Text(s.Keys["gametype"]),
			Map:        stats.Text(s.Keys["mapname"]),
			Attributes: map[string]any{},
		}
		if v, ok := s.Keys["maxplayers"]; ok {
			l.MaxPlayers = stats.Int(kvreader.Atoi(v))
		}
		if strings.Contains(mode, "playing") {
			l.State = stats.Playing
		}
		if v := stats.Text(s.Keys["gamever"]); v != nil {
			l.Attributes["version"] = *v
		}
		for _, k := range []string{"password", "haspass"} {
			if v, ok := s.Keys[k]; ok {
				switch strings.ToLower(strings.TrimSpace(v)) {
				case "", "0", "false", "no":
					l.Attributes["password"] = false
				default:
					l.Attributes["password"] = true
				}
				break
			}
		}
		rep.Lobby(s.Game.Name, l)
	}
}

package sb

import (
	"maps"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/sb/filter"
)

// entry is a server or group as a list sees it (upstream MM::Server loaded
// from Redis by the tasks in serverbrowsing/tasks).
type entry struct {
	ip   [4]byte
	port uint16
	// queryPort is the game's standard port the entry is compared with;
	// upstream knew it only for list requests, not pushes or info requests.
	queryPort   int
	unsolicited bool
	icmp        [4]byte
	kv          map[string]string
	players     []map[string]string
	teams       []map[string]string
}

var broadcast = [4]byte{255, 255, 255, 255}

// inetAddr is C inet_addr for a dotted quad; anything else is
// INADDR_NONE (255.255.255.255), as upstream stored it.
func inetAddr(s string) [4]byte {
	a, err := netip.ParseAddr(s)
	if err != nil || !a.Is4() {
		return broadcast
	}
	return a.As4()
}

func ip4(a netip.Addr) [4]byte {
	a = a.Unmap()
	if !a.Is4() {
		return [4]byte{}
	}
	return a.As4()
}

func baseEntry(srv *registry.Server) entry {
	e := entry{ip: ip4(srv.Addr.Addr()), port: srv.Addr.Port(), unsolicited: srv.AllowUnsolicitedUDP,
		kv: map[string]string{}}
	if srv.ICMPAddress != "" {
		e.icmp = inetAddr(srv.ICMPAddress)
	}
	if srv.Country != "" {
		e.kv["country"] = srv.Country
	}
	return e
}

// listEntry loads only the keys a list asked for (AppendServerEntries).
func listEntry(srv *registry.Server, keys []string, queryPort int) entry {
	e := baseEntry(srv)
	for _, k := range keys {
		if v, ok := srv.Keys[k]; ok {
			e.kv[k] = v
		}
	}
	e.kv["backend_id"] = srv.Key
	e.queryPort = queryPort
	return e
}

// fullEntry loads every key (AppendServerEntries_AllKeys), with the
// player and team rows when rows is set.
func fullEntry(srv *registry.Server, rows bool) entry {
	e := baseEntry(srv)
	maps.Copy(e.kv, srv.Keys)
	e.kv["backend_id"] = srv.Key
	if rows {
		e.players, e.teams = srv.Players, srv.Teams
	}
	return e
}

// listed returns the game's servers that are not deleted.
func (s *Service) listed(gameID int) []*registry.Server {
	var out []*registry.Server
	for _, srv := range s.reg.Servers(gameID) {
		if !srv.Deleted {
			out = append(out, srv)
		}
	}
	return out
}

// lookupKeys is BuildServerListRequestData's custom key list.
func lookupKeys(fields []string, f filter.Filter, v2 bool) []string {
	keys := append(append([]string(nil), fields...), f.Variables()...)
	if v2 {
		keys = append(keys, "localport", "localip0", "natneg")
	}
	return keys
}

// servers lists a game's matching servers for a list request.
func (s *Service) servers(game *catalog.Game, fields []string, f filter.Filter, v2 bool, max int) []entry {
	var out []entry
	keys := lookupKeys(fields, f, v2)
	for _, srv := range s.listed(game.ID) {
		e := listEntry(srv, keys, game.QueryPort)
		if !f.Match(e.kv) {
			continue
		}
		if max == 0 || len(out) < max {
			out = append(out, e)
		}
	}
	return out
}

// groupKeys are a group's catalog extras, split as upstream's web backend
// did (later duplicates win, a trailing key is dropped), and numservers.
func (s *Service) groupKeys(gameID int, g catalog.Group) map[string]string {
	kv := map[string]string{}
	if len(g.Other) > 1 {
		parts := strings.Split(g.Other[1:], `\`)
		for i := 1; i < len(parts); i += 2 {
			kv[parts[i-1]] = parts[i]
		}
	}
	kv["numservers"] = strconv.Itoa(s.reg.GroupServers(gameID, g.ID))
	return kv
}

// groups lists a game's matching lobby groups (upstream GetGroups); all
// loads every custom key instead of the requested ones.
func (s *Service) groups(game *catalog.Game, fields []string, f filter.Filter, all bool, max int) []entry {
	list := append([]catalog.Group(nil), s.rt.Catalog.Groups(game.ID)...)
	// Upstream scanned a sorted set whose members all scored 1, so the
	// members ("gamename:groupid:") come back in byte order.
	sort.SliceStable(list, func(i, j int) bool {
		return strconv.Itoa(list[i].ID)+":" < strconv.Itoa(list[j].ID)+":"
	})
	keys := lookupKeys(fields, f, false)
	var out []entry
	for _, g := range list {
		e := entry{kv: map[string]string{
			"groupid": strconv.Itoa(g.ID), "maxwaiting": strconv.Itoa(g.MaxWaiting), "hostname": g.Name,
		}}
		e.ip = [4]byte{byte(g.ID >> 24), byte(g.ID >> 16), byte(g.ID >> 8), byte(g.ID)}
		if s.deps.Waiting != nil {
			if n, ok := s.deps.Waiting.Waiting(game.ID, g.ID); ok {
				e.kv["numwaiting"] = strconv.Itoa(n)
			}
		}
		cust := s.groupKeys(game.ID, g)
		if all {
			maps.Copy(e.kv, cust)
		} else {
			for _, k := range keys {
				if v, ok := cust[k]; ok {
					e.kv[k] = v
				}
			}
		}
		if !f.Match(e.kv) {
			continue
		}
		if max == 0 || len(out) < max {
			out = append(out, e)
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

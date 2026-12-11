package utmaster

import (
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/unreal"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
)

// xmpVersion is the build upstream calls UT2XMP; it sends an extra
// player field and receives no flags.
const xmpVersion = 2226

type record struct {
	id                                   int
	key, gamename                        string
	gameID                               int
	addr                                 netip.AddrPort
	hostname, level, gameGroup, botLevel string
	numPlayers, maxPlayers               int
	mutators                             []string
	// keys is the custkeys view used by filters, flags and the Publisher.
	keys        map[string]string
	first, last time.Time
}

func (rec *record) listing() Listing {
	return Listing{Key: rec.key, ID: rec.id, Gamename: rec.gamename, GameID: rec.gameID, Addr: rec.addr,
		Keys: rec.keys, Mutators: rec.mutators}
}

func (s *Service) heartbeat(ss *service.Session, c *conn, r *unreal.Reader) {
	for n := r.CompactInt(); n > 0 && r.Remaining() > 0; n-- {
		r.String(true) // connected clients' IPs
	}
	r.Uint32()
	r.String(true) // the server's own idea of its address; upstream uses the TCP peer
	port := uint16(r.Uint32())
	r.Uint32()
	rec := record{
		hostname: r.String(true), level: r.String(true), gameGroup: r.String(true),
		numPlayers: int(int32(r.Uint32())), maxPlayers: int(int32(r.Uint32())),
	}
	r.Uint32()
	if c.version >= modernVersion {
		r.Uint32()
		rec.botLevel = r.String(true)
	}
	rules := map[string]string{}
	for n := r.CompactInt(); n > 0 && r.Remaining() > 0; n-- {
		field, value := r.String(true), r.String(true)
		if field == "mutator" {
			rec.mutators = append(rec.mutators, value)
		} else {
			rules[field] = value
		}
	}
	players := 0
	for n := r.CompactInt(); n > 0 && r.Remaining() > 0; n-- {
		r.Uint32() // player ID
		if c.version == xmpVersion {
			r.Uint32()
		}
		r.String(true) // name
		r.Uint32()     // ping
		r.Uint32()     // score
		r.Uint32()     // stats ID
		players++
	}
	rules["ServerVersion"] = strconv.FormatUint(uint64(c.version), 10)
	if port == 0 {
		ss.Log.Debug("utmaster heartbeat without a port ignored")
		return
	}
	addr := netip.AddrPortFrom(ss.Peer, port)
	if c.server.IsValid() && c.server != addr {
		s.remove(c.server, "port changed")
	}
	c.server = addr
	m := c.client
	if old, ok := s.servers[addr]; ok && old.gamename != m.gamename {
		s.remove(addr, "game changed")
	}
	now := s.rt.Now()
	old, exists := s.servers[addr]
	if exists {
		rec.id, rec.key, rec.first = old.id, old.key, old.first
	} else {
		s.nextID++
		rec.id, rec.key, rec.first = s.nextID, m.gamename+":"+strconv.Itoa(s.nextID)+":", now
	}
	rec.gamename, rec.gameID, rec.addr, rec.last = m.gamename, m.GameID, addr, now
	rec.keys = custKeys(&rec, rules)
	s.servers[addr] = &rec
	if exists {
		ss.Log.Debug("utmaster heartbeat", "server_id", rec.id, "players", rec.numPlayers, "player_entries", players)
	} else {
		ss.Log.Info("utmaster server registered", "game", rec.gamename, "server_id", rec.id,
			"server_port", int(port), "hostname", rec.hostname, "players", rec.numPlayers, "max_players", rec.maxPlayers)
	}
	if s.deps.Publisher != nil {
		s.deps.Publisher.ServerUpdated(rec.listing(), !exists)
	}
}

// custKeys builds upstream's custkeys hash: base keys, then the rules, then
// the filter keys (PerformHeartbeat.cpp WriteServerData, injectFilterVariables).
func custKeys(rec *record, rules map[string]string) map[string]string {
	keys := map[string]string{
		"gamename":   rec.gamename,
		"hostname":   rec.hostname,
		"mapname":    rec.level,
		"gametype":   rec.gameGroup,
		"botlevel":   rec.botLevel,
		"numplayers": strconv.Itoa(rec.numPlayers),
		"maxplayers": strconv.Itoa(rec.maxPlayers),
	}
	for k, v := range rules {
		keys[k] = v
	}
	rule := func(name, def string) string {
		if v, ok := rules[name]; ok {
			return v
		}
		return def
	}
	nobots := true
	if v, ok := rules["MinPlayers"]; ok {
		nobots = atoi(v) == 0
	}
	keys["currentplayers"] = strconv.Itoa(rec.numPlayers)
	keys["category"] = rec.botLevel
	keys["freespace"] = boolDigit(rec.numPlayers < rec.maxPlayers)
	keys["nomutators"] = strconv.FormatBool(len(rec.mutators) == 0)
	keys["standard"] = "true"
	keys["nobots"] = strconv.FormatBool(nobots)
	keys["transloc"] = rule("Translocator", "False")
	keys["weaponstay"] = rule("WeaponStay", "False")
	keys["stats"] = rule("GameStats", "False")
	keys["password"] = rule("GamePassword", "False")
	return keys
}

func boolDigit(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func (s *Service) remove(addr netip.AddrPort, reason string) {
	rec, ok := s.servers[addr]
	if !ok {
		return
	}
	delete(s.servers, addr)
	s.rt.Log.Info("utmaster server removed", "game", rec.gamename, "server_id", rec.id,
		"server_ip", addr.Addr().String(), "server_port", int(addr.Port()), "reason", reason)
	if s.deps.Publisher != nil {
		s.deps.Publisher.ServerRemoved(rec.listing())
	}
}

func (s *Service) expire(now time.Time) {
	for addr, rec := range s.servers {
		if now.Sub(rec.last) >= s.opts.Expiry {
			s.remove(addr, "expired")
		}
	}
}

// Query types (upstream EQueryType, from MasterServerClient.uc).
const (
	qtEquals = iota
	qtNotEquals
	qtLessThan
	qtLessThanEquals
	qtGreaterThan
	qtGreaterThanEquals
)

type filter struct {
	field, value string
	typ          byte
}

var queryOps = []string{"==", "!=", "<", "<=", ">", ">="}

func (s *Service) serverList(ss *service.Session, c *conn, r *unreal.Reader) (service.Outcome, error) {
	n := int(int8(r.Byte()))
	filters := make([]filter, 0, max(n, 0))
	var desc strings.Builder
	for i := 0; i < n; i++ {
		f := filter{field: r.String(false), value: r.String(false), typ: r.Byte()}
		filters = append(filters, f)
		if int(f.typ) < len(queryOps) {
			desc.WriteString(f.field + queryOps[f.typ] + f.value + ",")
		}
	}
	var found []*record
	for _, rec := range s.sorted() {
		if rec.gamename == c.client.gamename && rec.addr.Addr().Is4() && matchAll(rec, filters) {
			found = append(found, rec)
		}
	}
	ss.Log.Info("utmaster server list", "game", c.client.gamename, "filters", desc.String(), "servers", len(found))
	ss.Send(new(unreal.Writer).Uint32(uint32(len(found))).Byte(1).Frame())
	for _, rec := range found {
		ip := rec.addr.Addr().As4()
		port := rec.addr.Port()
		w := new(unreal.Writer).Raw(ip[:]).Uint16(port).Uint16(port + 1).
			String(rec.hostname).String(rec.level).String(rec.gameGroup).
			Byte(byte(rec.numPlayers)).Byte(byte(rec.maxPlayers))
		if c.version != xmpVersion {
			f := serverFlags(rec, c.version, c.client.LatestVersion)
			if c.version >= modernVersion {
				w.Uint32(f).String(rec.botLevel)
			} else {
				w.Byte(byte(f))
			}
		}
		ss.Send(w.Frame())
	}
	return service.Close, nil
}

// serverFlags is upstream get_server_flags: UT2004 and UT2003 lay the bits
// out differently, and build 3000 itself takes the UT2003 layout.
func serverFlags(rec *record, version uint32, latest int) uint32 {
	k := rec.keys
	latestBuild := false
	if v, ok := k["ServerVersion"]; ok {
		latestBuild = atoi(v) == latest
	}
	set := func(cond bool, bit uint) uint32 {
		if cond {
			return 1 << bit
		}
		return 0
	}
	password, gameStats := k["GamePassword"] == "True", k["GameStats"] == "True"
	listen := k["ServerMode"] == "non-dedicated"
	if version <= modernVersion {
		f := set(password, 6) | set(gameStats, 5) | set(latestBuild, 4) | set(listen, 3)
		for _, m := range rec.mutators {
			f |= set(m == "MutInstaGib", 2)
		}
		return f
	}
	f := set(password, 0) | set(gameStats, 1) | set(latestBuild, 2) | set(listen, 3) | 1<<5
	for _, m := range rec.mutators {
		f |= set(m == "MutUTClassic", 6) | set(m == "MutInstaGib", 4)
	}
	return f
}

func matchAll(rec *record, filters []filter) bool {
	for _, f := range filters {
		if !matches(rec, f) {
			return false
		}
	}
	return true
}

// matches is upstream filterPropertyMatches, quirks included; see
// docs/services/utmaster.md#filters.
func matches(rec *record, f filter) bool {
	value, ok := rec.keys[f.field]
	if !ok {
		return true
	}
	cmp := 0
	switch {
	case foldEqual(f.field, "mutator"):
		if !hasMutator(rec, f.value) {
			cmp = 1
		}
	case foldEqual(f.field, "nomutators"):
		if len(rec.mutators) == 0 {
			cmp = 1
		}
	case f.typ == qtEquals || f.typ == qtNotEquals:
		if !foldEqual(f.value, value) {
			cmp = 1
		}
	default:
		a, b := atoi(value), atoi(f.value)
		switch {
		case a < b:
			cmp = -1
		case a > b:
			cmp = 1
		}
	}
	switch f.typ {
	case qtEquals:
		return cmp == 0
	case qtNotEquals:
		return cmp != 0
	case qtLessThan:
		return cmp < 0
	case qtLessThanEquals:
		return cmp <= 0
	case qtGreaterThan:
		return cmp > 0
	case qtGreaterThanEquals:
		return cmp >= 0
	}
	return false
}

func hasMutator(rec *record, name string) bool {
	for _, m := range rec.mutators {
		if m == name {
			return true
		}
	}
	return false
}

// foldEqual compares ASCII case-insensitively, like stricmp() == 0.
func foldEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if lower(a[i]) != lower(b[i]) {
			return false
		}
	}
	return true
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// atoi is C atoi: optional space and sign, then digits up to the first other
// byte; anything else is 0.
func atoi(s string) int {
	i := 0
	for i < len(s) && (s[i] == ' ' || (s[i] >= '\t' && s[i] <= '\r')) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	n := 0
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		n = n*10 + int(s[i]-'0')
		if n > 1<<31 {
			n = 1 << 31
		}
	}
	if neg {
		return -n
	}
	return n
}

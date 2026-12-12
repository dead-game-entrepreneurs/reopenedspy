package peerchat

import (
	"context"
	"sort"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/peerchat"
)

// injectedKeys are channel keys computed from the channel itself; SETCHANKEY
// cannot set them (upstream chankey_inject_keys).
var injectedKeys = []string{"topic", "limit", "key"}

func injected(c *channel, key string) (string, bool) {
	switch key {
	case "topic":
		return c.topic, true
	case "limit":
		return itoa(c.limit), true
	case "key":
		if c.password != "" {
			return "1", true
		}
		return "0", true
	}
	return "", false
}

// combinedKV returns field i with a leading ':' dropped and, in that case,
// the later fields appended with spaces.
func combinedKV(f []string, i int) string {
	if len(f[i]) > 1 && f[i][0] == ':' {
		return peerchat.Trailing(f, i)
	}
	return f[i]
}

func requestedKeys(field string) []string {
	return peerchat.KeyList(peerchat.StripColon(field))
}

// userKey is a user key; the standard details are always current.
func userKey(t *user, key string) string {
	for _, p := range t.standardKeys() {
		if p.Key == key {
			return p.Value
		}
	}
	return t.keys.get(key)
}

func broadcastKeys(pairs []peerchat.Pair) []peerchat.Pair {
	var out []peerchat.Pair
	for _, p := range pairs {
		if len(p.Key) > 2 && strings.HasPrefix(p.Key, "b_") {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func handleSetKey(_ context.Context, so *Service, u *user, f []string) {
	for _, p := range peerchat.ParseKV(peerchat.StripColon(f[1])) {
		u.keys.set(p.Key, p.Value)
	}
	u.applyKeys()
}

func handleGetKey(_ context.Context, so *Service, u *user, f []string) {
	t := so.nicks[peerchat.ToLower(f[1])]
	if t == nil {
		so.noSuchTarget(u, f[1])
		return
	}
	var values []peerchat.Pair
	for _, k := range requestedKeys(f[4]) {
		values = append(values, peerchat.Pair{Key: k, Value: userKey(t, k)})
	}
	so.numeric(u, 700, "", t.nick+" "+t.nick+" "+f[2]+" :"+peerchat.Values(values), false)
}

// overlaid replaces the pairs of t's channel keys a KeyOverlay supplies.
func (so *Service) overlaid(t *user, pairs []peerchat.Pair) []peerchat.Pair {
	over := so.overlay(t)
	if over == nil {
		return pairs
	}
	out := make([]peerchat.Pair, len(pairs))
	for i, p := range pairs {
		if v, ok := over[p.Key]; ok {
			p.Value = v
		}
		out[i] = p
	}
	return out
}

func (so *Service) overlay(t *user) map[string]string {
	if so.deps.KeyOverlay == nil || t == nil {
		return nil
	}
	pid := t.peerProfileID()
	if pid == 0 {
		return nil
	}
	return so.deps.KeyOverlay.ChannelKeys(t.gameID, pid)
}

func handleSetCKey(_ context.Context, so *Service, u *user, f []string) {
	c := so.channel(f[1])
	t := so.nicks[peerchat.ToLower(f[2])]
	if t != u && !so.checkAction(u, f[1], c.flagsOf(u), 0, chanOp) {
		return
	}
	if c == nil || t == nil || c.members[u.id] == nil {
		return
	}
	tm := c.members[t.id]
	if tm == nil {
		return
	}
	pairs := so.overlaid(t, peerchat.ParseKV(combinedKV(f, 3)))
	for _, p := range pairs {
		tm.keys.set(p.Key, p.Value)
	}
	u.applyKeys()
	// Channel keys are game state (flags, ranks), not chat text.
	u.s.Log.Debug("peerchat channel keys set", "channel", c.name, "target", t.nick, "keys", peerchat.Format(pairs),
		"members", len(c.members))
	if b := broadcastKeys(pairs); len(b) > 0 {
		text := c.name + " " + t.nick + " BCAST :" + peerchat.Format(b)
		for _, m := range c.sorted() {
			so.numericAs(m.u, 702, c.name, text, false)
		}
	}
}

// keyValues answers a key list from a hash: plain keys as values, wildcard
// keys as name/value pairs of every matching key.
func keyValues(keys []string, plain func(string) string, wild func(string) []peerchat.Pair) (string, string) {
	var values, named []peerchat.Pair
	seen := map[string]bool{}
	for _, k := range keys {
		if !strings.Contains(k, "*") {
			values = append(values, peerchat.Pair{Key: k, Value: plain(k)})
			continue
		}
		for _, p := range wild(k) {
			if !seen[p.Key] {
				seen[p.Key] = true
				named = append(named, p)
			}
		}
	}
	return peerchat.Values(values), peerchat.Format(named)
}

func handleGetCKey(_ context.Context, so *Service, u *user, f []string) {
	c := so.channel(f[1])
	keys, numeric := requestedKeys(f[5]), f[3]
	if f[2] == "*" {
		if c == nil {
			return
		}
		members := c.sorted()
		for i, m := range members {
			so.getCKeyReply(u, c, c.name, m.u, m.flags, m.keys, keys, numeric, i == len(members)-1)
		}
		return
	}
	t := so.nicks[peerchat.ToLower(f[2])]
	name, flags := f[1], 0
	var store *keyStore
	if c != nil {
		name = c.name
		if t != nil {
			if m := c.members[t.id]; m != nil {
				flags, store = m.flags, m.keys
			}
		}
	}
	if store == nil {
		store = newKeyStore()
	}
	if c == nil || t == nil {
		keys = nil
	}
	so.getCKeyReply(u, c, name, t, flags, store, keys, numeric, true)
}

func (so *Service) getCKeyReply(u *user, c *channel, name string, t *user, flags int, store *keyStore,
	keys []string, numeric string, last bool) {
	skip := false
	if c != nil && t != u {
		if c.modes&cmAuditorium != 0 || (c.modes&cmShowVOP != 0 && flags&(chanRanked|chanVoice) == 0) {
			skip = true
		}
	}
	if flags&chanInvisible != 0 && u.oper&operInvisible == 0 {
		skip = true
	}
	if !skip {
		nick := ""
		if t != nil {
			nick = t.nick
		}
		get, matching := store.get, store.matching
		if over := so.overlay(t); over != nil {
			get = func(k string) string {
				if v, ok := over[k]; ok {
					return v
				}
				return store.get(k)
			}
			matching = func(k string) []peerchat.Pair { return so.overlaid(t, store.matching(k)) }
		}
		values, named := keyValues(keys, get, matching)
		so.numeric(u, 702, name, nick+" "+numeric+" :"+values+named, false)
	}
	if last {
		so.numeric(u, 703, name, numeric+" :End of GETCKEY", false)
	}
}

func handleSetChanKey(_ context.Context, so *Service, u *user, f []string) {
	so.setChanKeys(u, f[1], peerchat.ParseKV(combinedKV(f, 2)))
}

func handleSetGroup(_ context.Context, so *Service, u *user, f []string) {
	so.setChanKeys(u, f[1], []peerchat.Pair{{Key: "groupname", Value: f[2]}})
}

// setChanKeys is Perform_SetChannelKeys: ops only, members only, and the
// b_ keys broadcast to the channel.
func (so *Service) setChanKeys(u *user, name string, pairs []peerchat.Pair) {
	c := so.channel(name)
	if c == nil || !so.checkAction(u, name, c.flagsOf(u), 0, chanOp) || c.flagsOf(u)&chanIn == 0 {
		return
	}
	var set []peerchat.Pair
	for _, p := range pairs {
		if _, inj := injected(c, p.Key); inj {
			continue
		}
		c.keys.set(p.Key, p.Value)
		set = append(set, p)
	}
	if b := broadcastKeys(set); len(b) > 0 {
		text := c.name + " BCAST :" + peerchat.Format(b)
		for _, m := range c.sorted() {
			so.numericAs(m.u, 704, c.name, text, false)
		}
	}
}

func handleGetChanKey(_ context.Context, so *Service, u *user, f []string) {
	c := so.channel(f[1])
	name, values, named := f[1], "", ""
	if c != nil {
		name = c.name
		plain := func(k string) string {
			if v, ok := injected(c, k); ok {
				return v
			}
			return c.keys.get(k)
		}
		wild := func(pattern string) []peerchat.Pair {
			all := c.keys.matching("*")
			for _, k := range injectedKeys {
				if peerchat.Match(pattern, k) {
					v, _ := injected(c, k)
					all = append(all, peerchat.Pair{Key: k, Value: v})
				}
			}
			return all
		}
		values, named = keyValues(requestedKeys(f[4]), plain, wild)
	}
	so.numeric(u, 704, "", name+" "+f[2]+" :"+values+named, false)
}

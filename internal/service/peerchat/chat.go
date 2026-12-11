package peerchat

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/peerchat"
)

func messageHandler(typ string) handler {
	return func(_ context.Context, so *Service, u *user, f []string) {
		if (typ == "PRIVMSG" || typ == "NOTICE") && u.modes&modeGagged != 0 {
			return
		}
		text := peerchat.Trailing(f, 2)
		// Only CTCP ACTION (/me) passes in a PRIVMSG without the CTCP privilege.
		if typ == "PRIVMSG" && text != "" && text[0] == 0x01 && u.oper&operCTCP == 0 &&
			!(len(text) >= 7 && text[1:7] == "ACTION") {
			return
		}
		for _, target := range strings.Split(f[1], ",") {
			if target != "" {
				so.sendTo(u, typ, target, text)
			}
		}
	}
}

// sendTo is Perform_SendMessageToTarget.
func (so *Service) sendTo(u *user, typ, target, text string) {
	if strings.HasPrefix(target, "#") {
		c := so.channel(target)
		if c == nil {
			so.noSuchTarget(u, target)
			return
		}
		if !canSend(c, u) {
			so.numeric(u, 404, target, "Cannot send to channel", true)
			return
		}
		so.toChannel(c, chanMsg{typ: typ, from: u.origin(), fromFlags: c.flagsOf(u), content: text})
		return
	}
	to := so.nicks[peerchat.ToLower(target)]
	if to == nil || to.closing {
		so.noSuchTarget(u, target)
		return
	}
	from := u.origin()
	from.private = true
	so.message(to, typ, from, to.nick, "", text, false)
}

// canSend is CheckUserCanSendMessage: moderation, +n and channel gags.
func canSend(c *channel, u *user) bool {
	f := c.flagsOf(u)
	switch {
	case c.modes&cmModerated != 0 && f&(chanVoice|chanRanked) == 0:
		return false
	case c.modes&cmNoOutside != 0 && f&chanIn == 0:
		return false
	}
	return f&chanGagged == 0
}

func handleJoin(_ context.Context, so *Service, u *user, f []string) {
	password := ""
	if len(f) > 2 {
		password = f[2]
	}
	flags := 0
	if u.oper&operInvisible != 0 && len(f) > 3 {
		flags = flagsFromString(f[3])
	}
	for _, name := range strings.Split(f[1], ",") {
		if name == "" || u.closing {
			continue
		}
		if !peerchat.ValidChannel(name) {
			so.numeric(u, 476, name, "Bad channel name", true)
			continue
		}
		so.join(u, name, password, flags)
	}
}

func handlePart(_ context.Context, so *Service, u *user, f []string) {
	reason := peerchat.Trailing(f, 2)
	if reason == "" {
		reason = "Parted"
	}
	so.part(u, f[1], reason)
}

func handleKick(_ context.Context, so *Service, u *user, f []string) {
	so.kick(u, f[1], f[2], peerchat.Trailing(f, 3))
}

func handleTopic(_ context.Context, so *Service, u *user, f []string) {
	c := so.channel(f[1])
	if len(f) == 2 {
		so.sendTopic(u, f[1], c)
		return
	}
	if c == nil || !so.checkAction(u, f[1], c.flagsOf(u), 0, chanHalfOp) {
		return
	}
	topic := peerchat.Trailing(f, 2)
	if topic == "" {
		c.topic, c.topicTime, c.topicBy = "", time.Time{}, ""
		return
	}
	c.topic, c.topicTime, c.topicBy = topic, so.rt.Now(), u.nick
	so.toChannel(c, chanMsg{typ: "TOPIC", from: u.origin(), fromFlags: c.flagsOf(u), content: topic, self: true})
}

func handleNames(_ context.Context, so *Service, u *user, f []string) {
	so.sendNames(u, f[1], so.channel(f[1]))
}

func handleList(_ context.Context, so *Service, u *user, f []string) {
	filter, keys, gotFilter := "*", false, false
	for i := 1; i < len(f); i++ {
		if f[i] == "k" && i == len(f)-1 {
			keys = true
		} else if !gotFilter {
			filter, gotFilter = f[i], true
		}
	}
	so.list(u, filter, keys, 0)
}

func handleListLimit(_ context.Context, so *Service, u *user, f []string) {
	so.list(u, f[2], false, max(atoi(f[1]), 0))
}

type listRow struct {
	c        *channel
	name     string
	topic    string
	password string
	limit    int
	modes    int
}

// list is LIST / LISTLIMIT: live channels matching the mask or group name,
// then stay-open chanprops whose channel does not exist yet.
func (so *Service) list(u *user, filter string, keys bool, limit int) {
	so.numeric(u, 321, "", "Channel :Users Name", false)
	var rows []listRow
	for _, c := range so.sortedChannels() {
		if limit > 0 && len(rows) >= limit {
			break
		}
		if filter == c.keys.get("groupname") || peerchat.MatchName(filter, c.name) {
			rows = append(rows, listRow{c, c.name, c.topic, c.password, c.limit, c.modes})
		}
	}
	for _, p := range so.chanprops {
		if p.ModeFlags&cmStayOpen == 0 || so.channels[p.ChannelMask] != nil {
			continue
		}
		if !p.ExpiresAt.IsZero() && !p.ExpiresAt.After(so.rt.Now()) {
			continue
		}
		if filter == p.GroupName || peerchat.MatchName(filter, p.ChannelMask) {
			rows = append(rows, listRow{nil, p.ChannelMask, p.Topic, p.Password, p.Limit, p.ModeFlags})
		}
	}
	seeInvisible := u.oper&operInvisible != 0
	for _, r := range rows {
		if u.oper&operOverride == 0 && r.modes&(cmPrivate|cmSecret) != 0 && r.c.flagsOf(u)&chanIn == 0 {
			continue
		}
		count := 0
		if r.c != nil {
			count = r.c.visibleCount(seeInvisible)
		}
		if count == 0 && r.modes&cmStayOpen == 0 {
			continue
		}
		text := r.name + " " + itoa(count) + " :"
		if keys {
			if r.topic != "" {
				text += `\topic\` + r.topic
			}
			if r.limit > 0 {
				text += `\limit\` + itoa(r.limit)
			}
			if r.password != "" {
				text += `\key\1`
			}
		} else {
			text += r.topic
		}
		so.numeric(u, 322, "", text, false)
	}
	so.numeric(u, 323, "", "End of /LIST", true)
}

func (so *Service) whoLine(u, t *user, flags int, prefixFlags bool) string {
	addr := "*"
	if so.canSee(u, t.origin()) {
		addr = t.host
	}
	status := "H"
	if prefixFlags {
		if flags&chanRanked != 0 {
			status += "@"
		} else if flags&chanVoice != 0 {
			status += "+"
		}
	}
	return t.username + " " + addr + " " + prefix + " " + t.nick + " " + status + " :0 " + t.realname
}

func handleWho(_ context.Context, so *Service, u *user, f []string) {
	target := f[1]
	if strings.HasPrefix(target, "#") {
		c := so.channel(target)
		if c == nil {
			so.noSuchTarget(u, target)
			return
		}
		for _, m := range c.sorted() {
			if namesVisible(c, u, m, false) {
				so.numeric(u, 352, c.name, so.whoLine(u, m.u, m.flags, true), false)
			}
		}
		so.numeric(u, 315, "", "End of /WHO list.", true)
		return
	}
	t := so.nicks[peerchat.ToLower(target)]
	if t == nil {
		so.noSuchTarget(u, target)
		so.numeric(u, 315, target, "End of /WHO list.", true)
		return
	}
	so.numeric(u, 352, t.nick, so.whoLine(u, t, 0, false), false)
	so.numeric(u, 315, t.nick, "End of /WHO list.", true)
}

func handleWhois(_ context.Context, so *Service, u *user, f []string) {
	t := so.nicks[peerchat.ToLower(f[1])]
	if t == nil {
		so.noSuchTarget(u, f[1])
		so.numeric(u, 318, f[1], "End of WHOIS list", true)
		return
	}
	addr := "*"
	if so.canSee(u, t.origin()) {
		addr = t.host
	}
	so.numeric(u, 311, t.nick, t.username+" "+addr+" * :"+t.realname, false)
	var names []string
	for _, c := range t.sortedChannels() {
		visible := c.modes&(cmPrivate|cmSecret) == 0
		if c.flagsOf(u)&chanIn != 0 || u.oper&operGlobalOwner != 0 {
			visible = true
		}
		if c.flagsOf(t)&chanInvisible != 0 && u.oper&operInvisible == 0 {
			visible = false
		}
		if visible {
			names = append(names, c.name)
		}
	}
	if len(names) > 0 {
		so.numeric(u, 319, t.nick, strings.Join(names, " "), true)
	}
	if t.oper != 0 && u.oper&operListOpers != 0 {
		so.numeric(u, 313, t.nick, "Is an IRC Operator ("+itoa(t.oper)+")", true)
	}
	so.numeric(u, 318, t.nick, "End of WHOIS list", true)
}

// handleInvite is not in upstream: it lets a half-op admit one user to an
// invite-only (+i) channel.
func handleInvite(_ context.Context, so *Service, u *user, f []string) {
	t := so.nicks[peerchat.ToLower(f[1])]
	if t == nil {
		so.noSuchTarget(u, f[1])
		return
	}
	c := so.channel(f[2])
	if c == nil {
		so.noSuchTarget(u, f[2])
		return
	}
	if c.flagsOf(u)&chanIn == 0 {
		so.numeric(u, 442, c.name, "You're not on that channel", true)
		return
	}
	if !so.checkAction(u, c.name, c.flagsOf(u), 0, chanHalfOp) {
		return
	}
	c.invited[t.id] = true
	so.numeric(u, 341, "", t.nick+" "+c.name, false)
	so.message(t, "INVITE", u.origin(), t.nick, "", c.name, false)
}

func handleMode(_ context.Context, so *Service, u *user, f []string) {
	if strings.HasPrefix(f[1], "#") {
		so.channelMode(u, f)
	} else {
		so.userMode(u, f)
	}
}

func (so *Service) userMode(u *user, f []string) {
	if len(f) == 2 {
		t := so.nicks[peerchat.ToLower(f[1])]
		if t == nil {
			so.noSuchTarget(u, f[1])
			return
		}
		s := "+"
		for _, m := range userModeMap {
			if t.modes&m.flag != 0 {
				s += string(m.char)
			}
		}
		so.numeric(u, 221, "", s, false)
		return
	}
	set, setF, unsetF := true, 0, 0
	for i := 0; i < len(f[2]); i++ {
		switch ch := f[2][i]; ch {
		case '+':
			set = true
		case '-':
			set = false
		default:
			for _, m := range userModeMap {
				if m.char == ch && set {
					setF, unsetF = setF|m.flag, unsetF&^m.flag
				} else if m.char == ch {
					unsetF, setF = unsetF|m.flag, setF&^m.flag
				}
			}
		}
	}
	// The gag comes from usermodes; users may not lift it themselves.
	setF, unsetF = setF&^modeGagged, unsetF&^modeGagged
	u.modes = (u.modes | setF) &^ unsetF
	if unsetF&modeQuiet != 0 && setF&modeQuiet == 0 {
		for _, c := range u.sortedChannels() {
			so.sendNames(u, c.name, c)
		}
	}
}

type modeChange struct {
	set, unset     int
	setUM, unsetUM map[string]int
	updatePassword bool
	password       string
	updateLimit    bool
	limit          int
	banLookup      bool
	bans           []banChange
}

type banChange struct {
	mask string
	set  bool
}

func parseChannelModes(f []string) modeChange {
	mc := modeChange{setUM: map[string]int{}, unsetUM: map[string]int{}}
	set, off := true, 2
	next := func() (string, bool) {
		off++
		if off > len(f)-1 {
			return "", false
		}
		return f[off], true
	}
	userFlags := map[byte]int{'v': chanVoice, 'h': chanHalfOp, 'o': chanOp, 'O': chanOwner}
	for i := 0; i < len(f[2]); i++ {
		ch := f[2][i]
		switch {
		case ch == '+':
			set = true
		case ch == '-':
			set = false
		case ch == 'b':
			if mask, ok := next(); ok {
				mc.bans = append(mc.bans, banChange{mask, set})
			} else {
				mc.banLookup = true
			}
		case ch == 'k':
			mc.updatePassword = true
			if !set {
				mc.password = ""
			} else if v, ok := next(); ok {
				mc.password = v
			}
		case ch == 'l':
			mc.updateLimit = true
			if !set {
				mc.limit = 0
			} else if v, ok := next(); ok {
				mc.limit = atoi(v)
			}
		case userFlags[ch] != 0:
			if nick, ok := next(); ok && set {
				mc.setUM[nick] |= userFlags[ch]
			} else if ok {
				mc.unsetUM[nick] |= userFlags[ch]
			}
		default:
			for _, m := range channelModeMap {
				if m.char == ch && set {
					mc.set, mc.unset = mc.set|m.flag, mc.unset&^m.flag
				} else if m.char == ch {
					mc.unset, mc.set = mc.unset|m.flag, mc.set&^m.flag
				}
			}
		}
	}
	return mc
}

// minimumFor is GetMinimumModeFlagsFromUpdateSet: the rank needed to give
// or take the highest flag in update (owner when there is none).
func minimumFor(update int) int {
	for _, f := range []int{chanOwner, chanOp, chanHalfOp, chanVoice} {
		if update&f != 0 {
			return f
		}
	}
	return chanOwner
}

func sortedNames(m map[string]int) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (so *Service) channelMode(u *user, f []string) {
	c := so.channel(f[1])
	if len(f) == 2 {
		if c == nil {
			so.noSuchTarget(u, f[1])
			return
		}
		s := c.name + " +"
		for _, m := range channelModeMap {
			if c.modes&m.flag != 0 {
				s += string(m.char)
			}
		}
		if c.password != "" {
			s += "k"
		}
		if c.limit > 0 {
			s += "l"
		}
		if c.password != "" {
			s += " " + c.password
		}
		if c.limit > 0 {
			s += " " + itoa(c.limit)
		}
		so.numeric(u, 324, "", s, false)
		so.numeric(u, 329, "", c.name+" "+itoa(int(c.created.Unix())), false)
		return
	}
	mc := parseChannelModes(f)
	if c != nil && so.modePermitted(u, f[1], c, mc) {
		so.applyModes(u, c, mc)
		for _, b := range mc.bans {
			if so.channels[c.name] == c {
				so.banMask(u, c, b.mask, b.set)
			}
		}
	}
	if mc.banLookup {
		so.banList(u, f[1])
	}
}

func (so *Service) modePermitted(u *user, name string, c *channel, mc modeChange) bool {
	from := c.flagsOf(u)
	if !so.checkAction(u, name, from, 0, chanHalfOp) {
		return false
	}
	if u.oper&operOverride != 0 {
		return true
	}
	for _, um := range []map[string]int{mc.setUM, mc.unsetUM} {
		for _, nick := range sortedNames(um) {
			t := so.nicks[peerchat.ToLower(nick)]
			if t == nil {
				so.noSuchTarget(u, nick)
				return false
			}
			if !so.checkAction(u, c.name, from, c.flagsOf(t), minimumFor(um[nick])) {
				return false
			}
		}
	}
	return true
}

// applyModes is Perform_UpdateChannelModes; the MODE line it announces is
// built exactly as upstream builds it, quirks included.
func (so *Service) applyModes(u *user, c *channel, mc modeChange) {
	var b strings.Builder
	userModes := func(um map[string]int, unset bool) {
		users := ""
		for _, nick := range sortedNames(um) {
			t := so.nicks[peerchat.ToLower(nick)]
			if t == nil {
				continue
			}
			modes := um[nick]
			if modes&chanVoice != 0 {
				b.WriteByte('v')
				users += nick + " "
			}
			if modes&chanRanked != 0 {
				b.WriteByte('o')
				users += nick + " "
			}
			if m := c.members[t.id]; m != nil {
				if unset {
					m.flags &^= modes
				} else {
					m.flags |= modes
				}
			}
		}
		b.WriteString(" " + users)
	}
	if mc.set != 0 || mc.updatePassword || mc.updateLimit || len(mc.setUM) > 0 {
		added := false
		plus := func() {
			if !added {
				b.WriteByte('+')
				added = true
			}
		}
		for _, m := range channelModeMap {
			if mc.set&m.flag != 0 && c.modes&m.flag == 0 {
				plus()
				b.WriteByte(m.char)
				c.modes |= m.flag
			}
		}
		if len(mc.setUM) > 0 {
			plus()
			userModes(mc.setUM, false)
		}
		if mc.updatePassword && mc.password != "" {
			plus()
			b.WriteByte('k')
		}
		if mc.updateLimit && mc.limit != 0 {
			plus()
			b.WriteByte('l')
		}
		if mc.updatePassword && mc.password != "" {
			b.WriteString(" " + mc.password)
		}
		if mc.updateLimit && mc.limit != 0 {
			b.WriteString(" " + itoa(mc.limit))
		}
	}
	if mc.unset != 0 || mc.updatePassword || mc.updateLimit || len(mc.unsetUM) > 0 {
		removed := false
		minus := func() {
			if !removed {
				b.WriteByte('-')
				removed = true
			}
		}
		for _, m := range channelModeMap {
			if mc.unset&m.flag != 0 && c.modes&m.flag != 0 {
				minus()
				b.WriteByte(m.char)
				c.modes &^= m.flag
			}
		}
		if mc.updatePassword && mc.password == "" {
			minus()
			b.WriteByte('k')
		}
		if mc.updateLimit && mc.limit == 0 {
			minus()
			b.WriteByte('l')
		}
		if len(mc.unsetUM) > 0 {
			minus()
			userModes(mc.unsetUM, true)
		}
	}
	if mc.updateLimit {
		c.limit = max(mc.limit, 0)
	}
	if mc.updatePassword {
		c.password = mc.password
	}
	if b.Len() > 0 {
		so.toChannel(c, chanMsg{typ: "MODE", from: u.origin(), fromFlags: c.flagsOf(u), content: b.String(), self: true})
		u.s.Log.Debug("peerchat mode", "channel_id", c.id)
	}
}

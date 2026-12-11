package peerchat

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/peerchat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Channel modes (upstream EChannelBasicModes).
const (
	cmNoOutside    = 1 << 0  // +n
	cmTopicProtect = 1 << 1  // +t
	cmModerated    = 1 << 2  // +m
	cmPrivate      = 1 << 3  // +p
	cmSecret       = 1 << 4  // +s
	cmInviteOnly   = 1 << 5  // +i
	cmStayOpen     = 1 << 6  // +z
	cmUserCreated  = 1 << 7  // +r, staging rooms
	cmOpsObeyLimit = 1 << 8  // +e
	cmAuditorium   = 1 << 9  // +u
	cmShowVOP      = 1 << 10 // +q
)

var channelModeMap = []modeFlag{
	{cmNoOutside, 'n'}, {cmTopicProtect, 't'}, {cmModerated, 'm'}, {cmPrivate, 'p'}, {cmSecret, 's'},
	{cmInviteOnly, 'i'}, {cmStayOpen, 'z'}, {cmUserCreated, 'r'}, {cmOpsObeyLimit, 'e'},
	{cmAuditorium, 'u'}, {cmShowVOP, 'q'},
}

// Channel-user flags (EUserChannelFlag), also usermode flags.
const (
	chanIn              = 1 << 0
	chanVoice           = 1 << 1
	chanHalfOp          = 1 << 2
	chanOp              = 1 << 3
	chanOwner           = 1 << 4
	chanInvisible       = 1 << 5
	chanGagged          = 1 << 6
	chanInvited         = 1 << 7
	chanQuiet           = 1 << 8
	chanBanned          = 1 << 9
	chanGameidPermitted = 1 << 10
	chanRanked          = chanOwner | chanOp | chanHalfOp
)

var joinFlagMap = []modeFlag{
	{chanQuiet, 'q'}, {chanInvisible, 'i'}, {chanGagged, 'g'}, {chanInvited, 'I'}, {chanVoice, 'v'},
	{chanHalfOp, 'h'}, {chanOp, 'o'}, {chanOwner, 'O'}, {chanBanned, 'b'}, {chanGameidPermitted, 'p'},
}

// flagsFromString reads usermode letters (channelUserModesStringToFlags).
func flagsFromString(s string) int {
	f := 0
	for _, m := range joinFlagMap {
		if strings.IndexByte(s, m.char) >= 0 {
			f |= m.flag
		}
	}
	return f
}

func flagsString(f int) string {
	var b []byte
	for _, m := range joinFlagMap {
		if f&m.flag != 0 {
			b = append(b, m.char)
		}
	}
	return string(b)
}

// level is GetUserChannelModeLevel: owner 4, op 3, half-op 2, voice 1.
func level(f int) int {
	switch {
	case f&chanOwner != 0:
		return 4
	case f&chanOp != 0:
		return 3
	case f&chanHalfOp != 0:
		return 2
	case f&chanVoice != 0:
		return 1
	}
	return 0
}

// Room kinds counted as lobbies in the stats document.
const (
	roomOther = iota
	roomGroup
	roomStaging
)

type member struct {
	u     *user
	flags int
	keys  *keyStore
}

type channel struct {
	id         int
	name       string // lowercase, as upstream stores every channel
	modes      int
	password   string
	limit      int
	created    time.Time
	topic      string
	topicTime  time.Time
	topicBy    string
	entryMsg   string
	keys       *keyStore
	members    map[int]*member
	invited    map[int]bool
	emptySince time.Time

	gamename string
	kind     int
	groupMax int
}

// sorted lists members in upstream's order: a Redis sorted set of user IDs
// with equal scores, so IDs compare as strings.
func (c *channel) sorted() []*member {
	out := make([]*member, 0, len(c.members))
	for _, m := range c.members {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return strconv.Itoa(out[i].u.id) < strconv.Itoa(out[j].u.id) })
	return out
}

func (c *channel) flagsOf(u *user) int {
	if c == nil || u == nil {
		return 0
	}
	if m := c.members[u.id]; m != nil {
		return m.flags
	}
	return 0
}

func (c *channel) visibleCount(seeInvisible bool) int {
	n := 0
	for _, m := range c.members {
		if seeInvisible || m.flags&chanInvisible == 0 {
			n++
		}
	}
	return n
}

func (so *Service) channel(name string) *channel { return so.channels[peerchat.ToLower(name)] }

func (so *Service) createChannel(name string, creator *user) *channel {
	so.nextChan++
	c := &channel{
		id: so.nextChan, name: peerchat.ToLower(name), created: so.rt.Now(), keys: newKeyStore(),
		members: map[int]*member{}, invited: map[int]bool{}, gamename: creator.gamename,
	}
	so.channels[c.name] = c
	switch rest, ok := strings.CutPrefix(c.name, "#gpg!"); {
	case ok:
		if id, err := strconv.Atoi(rest); err == nil {
			c.kind = roomGroup
			if g, found := so.rt.Catalog.Group(creator.gameID, id); found && creator.gameID >= 0 {
				c.groupMax = g.MaxWaiting
				c.keys.set("groupname", g.Name)
			}
		}
	case strings.HasPrefix(c.name, "#gsp!") && strings.Count(c.name, "!") >= 2:
		c.kind = roomStaging
	}
	if p := so.effectiveChanprops(c.name); p != nil {
		so.applyChanprops(c, p, false)
	}
	so.rt.Log.Debug("peerchat channel created", "channel_id", c.id)
	return c
}

// chanMsg is a message to a channel's members (upstream OnChannelMessage).
type chanMsg struct {
	typ             string
	from            origin
	fromFlags       int
	content, target string
	self            bool
	reqChan         int
	reqOper         int
	only            int
}

func (so *Service) toChannel(c *channel, m chanMsg) {
	exempt := m.typ == "NOTICE" || m.typ == "MODE" || m.typ == "TOPIC" || m.typ == "KICK"
	for _, mem := range c.sorted() {
		p := mem.u
		if p.closing {
			continue
		}
		if !exempt && m.fromFlags&chanInvisible != 0 && p.oper&operInvisible == 0 {
			continue
		}
		if m.reqChan != 0 && mem.flags&m.reqChan == 0 && !(m.typ == "PART" && p.id == m.from.id) {
			continue
		}
		if (m.reqOper != 0 && p.oper&m.reqOper == 0) || (!m.self && p.id == m.from.id) {
			continue
		}
		if m.only != 0 && m.only != p.id {
			continue
		}
		so.message(p, m.typ, m.from, c.name, m.target, m.content, m.typ == "MODE")
	}
}

// checkAction is CheckActionPermissions: a minimum rank and no acting on a
// higher-ranked user, unless the actor has operator override.
func (so *Service) checkAction(u *user, channel string, from, to, min int) bool {
	if u.oper&operOverride != 0 {
		return true
	}
	if level(min) > level(from) {
		so.numeric(u, 482, channel, "You're not channel operator (Does not meet minimum rank)", true)
		return false
	}
	if level(to) > level(from) {
		so.numeric(u, 482, channel, "You're not channel operator (Target user ranked higher)", true)
		return false
	}
	return true
}

func (so *Service) join(u *user, name, password string, setFlags int) {
	c := so.channel(name)
	created := c == nil
	if created {
		c = so.createChannel(name, u)
	}
	if c.members[u.id] != nil {
		return
	}
	flags := chanIn | setFlags
	if created && c.modes&cmUserCreated != 0 {
		so.stagingRecords(c, u)
	}
	flags |= so.effectiveUsermode(c.name, u)
	if !so.canJoin(c, u, password, flags) {
		if len(c.members) == 0 && c.modes&cmStayOpen == 0 {
			so.deleteChannel(c)
		}
		return
	}
	delete(c.invited, u.id)
	m := &member{u: u, flags: flags, keys: newKeyStore()}
	for _, p := range u.standardKeys() {
		m.keys.set(p.Key, p.Value)
	}
	c.members[u.id] = m
	c.emptySince = time.Time{}
	u.channels[c] = true
	u.s.Log.Debug("peerchat join", "channel_id", c.id)
	so.toChannel(c, chanMsg{typ: "JOIN", from: u.origin(), fromFlags: flags, self: true})
	so.joinEvents(c, u)
}

// canJoin is CheckUserCanJoinChannel.
func (so *Service) canJoin(c *channel, u *user, password string, flags int) bool {
	if u.oper&operOverride != 0 {
		return true
	}
	switch {
	case len(u.channels) > maxUserChannels:
		so.numeric(u, 405, c.name, "You have joined too many channels", true)
	case c.modes&cmInviteOnly != 0 && flags&chanInvited == 0 && !c.invited[u.id]:
		so.numeric(u, 473, c.name, "Cannot join channel (+i)", true)
	case c.limit != 0 && len(c.members) >= c.limit && (c.modes&cmOpsObeyLimit != 0 || level(flags) < 3):
		so.numeric(u, 471, c.name, "Cannot join channel (+l)", true)
	case c.password != "" && c.password != password:
		so.numeric(u, 475, c.name, "Cannot join channel (+k)", true)
	case flags&chanBanned != 0:
		so.numeric(u, 474, c.name, "Cannot join channel (+b)", true)
	default:
		return true
	}
	return false
}

// joinEvents is Perform_UserJoinEvents: topic, names, automatic modes and
// the entry message.
func (so *Service) joinEvents(c *channel, u *user) {
	so.sendTopic(u, c.name, c)
	so.sendNames(u, c.name, c)
	m := c.members[u.id]
	initial := m.flags
	if u.oper&operGlobalOwner != 0 {
		initial |= chanOwner
	}
	if u.oper&operGetVoice != 0 {
		initial |= chanVoice
	}
	req := 0
	if initial&chanInvisible != 0 {
		req = operInvisible
		so.toChannel(c, chanMsg{typ: "NOTICE", from: serverUser, content: "INVISIBLE USER " + u.nick + " JOINED CHANNEL",
			self: true, reqOper: operInvisible})
	}
	if initial&chanVoice != 0 {
		so.toChannel(c, chanMsg{typ: "MODE", from: serverUser, content: "+v " + u.nick, self: true, reqOper: req})
	}
	if initial&chanRanked != 0 {
		so.toChannel(c, chanMsg{typ: "MODE", from: serverUser, content: "+o " + u.nick, self: true, reqOper: req})
	}
	if c.entryMsg != "" {
		so.toChannel(c, chanMsg{typ: "NOTICE", from: serverUser, content: c.entryMsg, self: true, only: u.id})
	}
	m.flags |= initial
}

func (so *Service) sendTopic(u *user, name string, c *channel) {
	if c == nil || c.topicTime.IsZero() {
		if c != nil {
			name = c.name
		}
		so.numeric(u, 331, name, "No topic set", true)
		return
	}
	so.numeric(u, 332, c.name, c.topic, true)
	so.numeric(u, 333, c.name, c.topicBy+" "+itoa(int(c.topicTime.Unix())), false)
}

func (so *Service) sendNames(u *user, name string, c *channel) {
	seeInvisible := u.oper&operInvisible != 0
	if c != nil {
		name = c.name
	}
	if c.flagsOf(u)&chanIn == 0 && !seeInvisible {
		so.numeric(u, 366, name, "End of /NAMES list.", true)
		return
	}
	var b strings.Builder
	if c != nil {
		for _, m := range c.sorted() {
			if !namesVisible(c, u, m, seeInvisible) {
				continue
			}
			if m.flags&chanRanked != 0 {
				b.WriteByte('@')
			} else if m.flags&chanVoice != 0 {
				b.WriteByte('+')
			}
			b.WriteString(m.u.nick + " ")
		}
	}
	so.numeric(u, 353, "= "+name, b.String(), true)
	so.numeric(u, 366, name, "End of /NAMES list.", true)
}

// namesVisible applies invisibility and the auditorium modes (+u shows
// nobody else, +q only voiced and ranked users).
func namesVisible(c *channel, viewer *user, m *member, seeInvisible bool) bool {
	if m.flags&chanInvisible != 0 && !seeInvisible {
		return false
	}
	if m.u == viewer {
		return true
	}
	if c.modes&cmAuditorium != 0 {
		return false
	}
	return c.modes&cmShowVOP == 0 || m.flags&(chanRanked|chanVoice) != 0
}

func (so *Service) part(u *user, name, reason string) {
	c := so.channel(name)
	if c == nil {
		so.noSuchTarget(u, name)
		return
	}
	m := c.members[u.id]
	if m == nil {
		so.numeric(u, 403, c.name, "You're not on that channel", true)
		return
	}
	req := 0
	if m.flags&chanInvisible != 0 {
		req = chanInvisible
		so.toChannel(c, chanMsg{typ: "NOTICE", from: u.origin(), fromFlags: m.flags,
			content: "INVISIBLE USER " + u.nick + " PARTED CHANNEL", self: true, reqChan: chanInvisible})
	}
	so.toChannel(c, chanMsg{typ: "PART", from: u.origin(), fromFlags: m.flags, content: reason, self: true, reqChan: req})
	u.s.Log.Debug("peerchat part", "channel_id", c.id)
	so.removeMember(c, u)
}

func (so *Service) kick(u *user, name, targetNick, reason string) {
	c := so.channel(name)
	target := so.nicks[peerchat.ToLower(targetNick)]
	from, to := c.flagsOf(u), c.flagsOf(target)
	if !so.checkAction(u, name, from, to, chanHalfOp) {
		return
	}
	if target == nil {
		so.noSuchTarget(u, targetNick)
		return
	}
	if c == nil {
		return
	}
	req := 0
	if to&chanInvisible != 0 {
		req = chanInvisible
		so.toChannel(c, chanMsg{typ: "NOTICE", from: target.origin(), fromFlags: to,
			content: "INVISIBLE USER " + target.nick + " KICKED FROM CHANNEL", self: true, reqChan: chanInvisible})
	}
	so.toChannel(c, chanMsg{typ: "KICK", from: u.origin(), fromFlags: from, target: target.nick, content: reason,
		self: true, reqChan: req})
	u.s.Log.Info("peerchat kick", "channel_id", c.id, "target", target.nick)
	if c.members[target.id] != nil {
		so.removeMember(c, target)
	}
}

// removeMember takes u out of c silently; an empty channel is deleted
// unless it stays open (+z).
func (so *Service) removeMember(c *channel, u *user) {
	delete(c.members, u.id)
	delete(u.channels, c)
	if len(c.members) > 0 {
		return
	}
	if c.modes&cmStayOpen != 0 {
		c.emptySince = so.rt.Now()
		return
	}
	so.deleteChannel(c)
}

// deleteChannel removes c and its temporary usermodes.
func (so *Service) deleteChannel(c *channel) {
	if so.channels[c.name] == c {
		delete(so.channels, c.name)
	}
	for _, m := range c.sorted() {
		delete(m.u.channels, c)
	}
	kept := so.temporary[:0]
	for _, t := range so.temporary {
		if t.channelMask != c.name {
			kept = append(kept, t)
		}
	}
	so.temporary = kept
	so.rt.Log.Debug("peerchat channel deleted", "channel_id", c.id)
}

// effectiveChanprops is the longest unexpired chanprops mask matching name
// (ChanpropsRepository.GetEffectiveChanprops).
func (so *Service) effectiveChanprops(name string) *storage.PeerchatChanprops {
	now := so.rt.Now()
	var best *storage.PeerchatChanprops
	for i := range so.chanprops {
		p := &so.chanprops[i]
		if !p.ExpiresAt.IsZero() && !p.ExpiresAt.After(now) {
			continue
		}
		if peerchat.Match(p.ChannelMask, name) && (best == nil || len(p.ChannelMask) > len(best.ChannelMask)) {
			best = p
		}
	}
	return best
}

// applyChanprops is ApplyEffectiveChanprops, announcing each change; kick
// empties and deletes the channel instead.
func (so *Service) applyChanprops(c *channel, p *storage.PeerchatChanprops, kick bool) {
	if kick {
		for _, m := range c.sorted() {
			so.toChannel(c, chanMsg{typ: "KICK", from: serverUser, target: m.u.nick, content: "Channel Reset", self: true})
			delete(m.u.channels, c)
		}
		c.members = map[int]*member{}
		so.deleteChannel(c)
		return
	}
	if p == nil {
		return
	}
	server := origin{}
	if p.Topic == "" {
		c.topic, c.topicTime, c.topicBy = "", time.Time{}, ""
	} else if p.Topic != c.topic {
		c.topic, c.topicTime, c.topicBy = p.Topic, p.SetAt, "SERVER"
		so.toChannel(c, chanMsg{typ: "TOPIC", from: server, content: p.Topic, self: true})
	}
	mode := func(s string) {
		so.toChannel(c, chanMsg{typ: "MODE", from: serverUser, content: s, self: true})
	}
	old := c.password
	c.password = p.Password
	if old != "" && p.Password == "" {
		mode("-k")
	} else if p.Password != "" && p.Password != old {
		mode("+k " + p.Password)
	}
	if limit := max(p.Limit, 0); limit != c.limit {
		c.limit = limit
		if limit == 0 {
			mode("-l")
		} else {
			mode("+l " + itoa(limit))
		}
	}
	removed, added := "", ""
	for _, f := range channelModeMap {
		if c.modes&f.flag != 0 && p.ModeFlags&f.flag == 0 {
			removed += string(f.char)
		}
		if c.modes&f.flag == 0 && p.ModeFlags&f.flag != 0 {
			added += string(f.char)
		}
	}
	c.modes = p.ModeFlags
	if s := prefixed("-", removed) + prefixed("+", added); s != "" {
		mode(s)
	}
	c.entryMsg = p.EntryMsg
	if p.GroupName != "" {
		c.keys.set("groupname", p.GroupName)
	}
}

func prefixed(sign, s string) string {
	if s == "" {
		return ""
	}
	return sign + s
}

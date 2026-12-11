package peerchat

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/peerchat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Special usermode game IDs (upstream Usermode.cpp UsermodeMatchesUser).
const (
	gameUnencrypted = -2
	gameAny         = -3
	gameEncrypted   = -4
)

// usermode is a persistent (positive ID) or temporary (negative ID)
// usermode record.
type usermode struct {
	id                               int64
	channelMask, hostMask, machineID string
	comment                          string
	profileID, modeFlags             int
	gameID                           *int
	expiresAt, setAt                 time.Time
	setByNick, setByHost             string
	setByPID                         int
	dies                             time.Time // temporary records only
}

func fromStored(m storage.PeerchatUsermode) usermode {
	return usermode{
		id: m.ID, channelMask: m.ChannelMask, hostMask: m.HostMask, machineID: m.MachineID, comment: m.Comment,
		profileID: m.ProfileID, modeFlags: m.ModeFlags, gameID: m.GameID, expiresAt: m.ExpiresAt, setAt: m.SetAt,
		setByNick: m.SetByNick, setByHost: m.SetByHost, setByPID: m.SetByPID,
	}
}

func (m usermode) stored() storage.PeerchatUsermode {
	return storage.PeerchatUsermode{
		ChannelMask: m.channelMask, HostMask: m.hostMask, MachineID: m.machineID, Comment: m.comment,
		ProfileID: m.profileID, ModeFlags: m.modeFlags, GameID: m.gameID, ExpiresAt: m.expiresAt,
		SetByNick: m.setByNick, SetByHost: m.setByHost, SetByPID: m.setByPID, SetAt: m.setAt,
	}
}

func (m usermode) appliesTo(channel string) bool {
	return peerchat.Match(m.channelMask, channel) || peerchat.ToLower(m.channelMask) == peerchat.ToLower(channel)
}

// matchesUser is UsermodeMatchesUser with its inverted host and machine ID
// tests fixed: empty masks match anyone.
func (m usermode) matchesUser(u *user) bool {
	if m.profileID != 0 && m.profileID != u.profileID {
		return false
	}
	if m.hostMask != "" && !peerchat.Match(m.hostMask, u.host) {
		return false
	}
	if m.machineID != "" && !peerchat.Match(m.machineID, u.realname) {
		return false
	}
	if m.gameID == nil {
		return true
	}
	switch *m.gameID {
	case gameUnencrypted:
		return u.gameID == -1
	case gameAny:
		return true
	case gameEncrypted:
		return u.gameID != -1
	}
	return u.gameID == *m.gameID
}

func (m usermode) live(now time.Time) bool {
	return (m.expiresAt.IsZero() || m.expiresAt.After(now)) && (m.dies.IsZero() || m.dies.After(now))
}

// allUsermodes lists live temporary records, then persistent ones.
func (so *Service) allUsermodes() []usermode {
	now := so.rt.Now()
	var out []usermode
	for _, list := range [][]usermode{so.temporary, so.usermodes} {
		for _, m := range list {
			if m.live(now) {
				out = append(out, m)
			}
		}
	}
	return out
}

// effectiveUsermode ORs the flags of every usermode matching channel and u.
func (so *Service) effectiveUsermode(channel string, u *user) int {
	flags := 0
	for _, m := range so.allUsermodes() {
		if m.appliesTo(channel) && m.matchesUser(u) {
			flags |= m.modeFlags
		}
	}
	return flags
}

func (so *Service) addTemporary(m usermode) usermode {
	so.nextTemp++
	m.id = -so.nextTemp
	m.channelMask = peerchat.ToLower(m.channelMask)
	m.setAt = so.rt.Now()
	m.dies = m.setAt.Add(so.opts.TemporaryUsermodeLifetime)
	so.temporary = append(so.temporary, m)
	return m
}

func (so *Service) expireTemporary(now time.Time) {
	kept := so.temporary[:0]
	for _, m := range so.temporary {
		if m.live(now) {
			kept = append(kept, m)
		}
	}
	so.temporary = kept
}

func setBy(m *usermode, u *user) {
	m.setByNick, m.setByHost, m.setByPID = u.nick, u.host, u.profileID
}

// stagingRecords gives the creator of a +r room op by host and a game
// record (Create_StagingRoom_UsermodeRecords).
func (so *Service) stagingRecords(c *channel, u *user) {
	op := usermode{channelMask: c.name, hostMask: u.host, comment: "Staging room - Creator record", modeFlags: chanOp}
	setBy(&op, u)
	so.addTemporary(op)
	game := usermode{channelMask: c.name, comment: "Staging room - Gameid Record", modeFlags: chanGameidPermitted}
	setBy(&game, u)
	so.addTemporary(game)
}

// applyFlags moves a member to new flags and announces the change from
// SERVER; gaining the ban flag kicks (UsermodeRepository.ApplyUsermode).
func (so *Service) applyFlags(c *channel, m *member, next int) {
	cur := m.flags
	next |= chanIn
	removed := func(f int) bool { return next&f == 0 && cur&f != 0 }
	added := func(f int) bool { return cur&f == 0 && next&f != 0 }
	rm, add, users := "", "", ""
	nick := " " + m.u.nick
	if removed(chanVoice) {
		rm, users = rm+"v", users+nick
	}
	if removed(chanHalfOp) || removed(chanOp) || removed(chanOwner) {
		rm, users = rm+"o", users+nick
	}
	if added(chanVoice) {
		add, users = add+"v", users+nick
	}
	if added(chanHalfOp) || added(chanOp) || added(chanOwner) {
		add, users = add+"o", users+nick
	}
	m.flags = next
	if s := prefixed("-", rm) + prefixed("+", add) + users; s != "" {
		so.toChannel(c, chanMsg{typ: "MODE", from: serverUser, content: s, self: true})
	}
	if added(chanBanned) {
		so.toChannel(c, chanMsg{typ: "KICK", from: serverUser, target: m.u.nick, content: "Banned", self: true})
		so.removeMember(c, m.u)
	}
}

// usermodeAdded announces a new usermode in the channels it covers: the
// ban mask, then each matching member's new flags.
func (so *Service) usermodeAdded(um usermode) {
	for _, c := range so.sortedChannels() {
		if !um.appliesTo(c.name) {
			continue
		}
		if um.modeFlags&chanBanned != 0 && um.hostMask != "" {
			so.toChannel(c, chanMsg{typ: "MODE", from: serverUser, content: "+b *@" + um.hostMask, self: true})
		}
		for _, m := range c.sorted() {
			if c.members[m.u.id] == m && um.matchesUser(m.u) {
				so.applyFlags(c, m, m.flags|um.modeFlags)
			}
		}
	}
}

// usermodeRemoved takes a deleted usermode's flags from the members it
// covered unless another usermode still gives them.
func (so *Service) usermodeRemoved(um usermode) {
	for _, c := range so.sortedChannels() {
		if !um.appliesTo(c.name) {
			continue
		}
		if um.id < 0 && um.modeFlags&chanBanned != 0 && um.hostMask != "" {
			so.toChannel(c, chanMsg{typ: "MODE", from: serverUser, content: "-b *@" + um.hostMask, self: true})
		}
		for _, m := range c.sorted() {
			if c.members[m.u.id] != m || !um.matchesUser(m.u) {
				continue
			}
			gone := um.modeFlags &^ so.effectiveUsermode(c.name, m.u) &^ chanIn
			so.applyFlags(c, m, m.flags&^gone)
		}
	}
}

func (so *Service) removeTemporary(match func(usermode) bool) []usermode {
	var gone []usermode
	kept := so.temporary[:0]
	for _, m := range so.temporary {
		if match(m) {
			gone = append(gone, m)
		} else {
			kept = append(kept, m)
		}
	}
	so.temporary = kept
	return gone
}

// banMask applies MODE +b / -b: a temporary channel ban by host.
func (so *Service) banMask(u *user, c *channel, mask string, set bool) {
	host := mask
	if i := strings.LastIndexByte(mask, '@'); i >= 0 {
		host = mask[i+1:]
	}
	if set {
		m := usermode{channelMask: c.name, hostMask: host, comment: "Issued via MODE command", modeFlags: chanBanned}
		setBy(&m, u)
		so.usermodeAdded(so.addTemporary(m))
		u.s.Log.Info("peerchat ban set", "channel_id", c.id, "hostmask", host)
		return
	}
	for _, m := range so.removeTemporary(func(m usermode) bool {
		return m.channelMask == c.name && m.modeFlags&chanBanned != 0 && strings.EqualFold(m.hostMask, host)
	}) {
		so.usermodeRemoved(m)
		u.s.Log.Info("peerchat ban removed", "channel_id", c.id, "hostmask", host)
	}
}

func (so *Service) banList(u *user, name string) {
	for _, m := range so.allUsermodes() {
		if m.appliesTo(name) && m.modeFlags&chanBanned != 0 && m.hostMask != "" {
			so.numeric(u, 367, name, "*@"+m.hostMask+" "+m.setByNick+" "+itoa(int(m.setAt.Unix())), false)
		}
	}
	so.numeric(u, 368, name, "End of Channel Ban List", true)
}

const dateLayout = "01/02/2006 15:04"

func formatDate(t time.Time) string { return t.Local().Format(dateLayout) }

// serializeUsermode is Peer::SerializeUsermodeRecord.
func serializeUsermode(m usermode) string {
	var b strings.Builder
	add := func(k, v string) { b.WriteString(`\` + k + `\` + v) }
	add("usermodeid", itoa(int(m.id)))
	add("chanmask", m.channelMask)
	add("modeflags", flagsString(m.modeFlags))
	if m.hostMask != "" {
		add("hostmask", m.hostMask)
	}
	if m.machineID != "" {
		add("machineid", m.machineID)
	}
	if m.profileID != 0 {
		add("profileid", itoa(m.profileID))
	}
	if m.gameID != nil {
		add("gameid", itoa(*m.gameID))
	}
	global := "0"
	if m.id > 0 {
		global = "1"
	}
	add("isGlobal", global)
	if !m.expiresAt.IsZero() {
		add("expires", formatDate(m.expiresAt))
	}
	if m.setByNick != "" {
		add("setbynick", m.setByNick)
	}
	if m.setByPID != 0 {
		add("setbypid", itoa(m.setByPID))
	}
	if m.setByHost != "" {
		add("setbyhost", m.setByHost)
	}
	if m.comment != "" {
		add("comment", m.comment)
	}
	if !m.setAt.IsZero() {
		add("setondate", formatDate(m.setAt))
	}
	return b.String()
}

// unlocked runs a storage call without Runtime.Mu and reports whether the
// user is still connected afterwards.
func (so *Service) unlocked(ctx context.Context, u *user, op func(context.Context) error) (bool, error) {
	err := u.s.Unlocked(ctx, op)
	return !u.closing, err
}

func handleSetUsermode(ctx context.Context, so *Service, u *user, f []string) {
	text := strings.TrimPrefix(f[2], ":")
	for _, s := range f[3:] {
		text += " " + s
	}
	props := peerchat.ParseKV(text)
	m := usermode{channelMask: f[1]}
	global := true
	if v, ok := peerchat.Get(props, "modeflags"); ok {
		m.modeFlags = flagsFromString(v)
	} else if v, ok := peerchat.Get(props, "mode"); ok {
		m.modeFlags = flagsFromString(v)
	}
	if m.modeFlags == 0 {
		so.serverPrivmsg(u, "No modeflags specified")
	}
	m.hostMask, _ = peerchat.Get(props, "hostmask")
	m.comment, _ = peerchat.Get(props, "comment")
	m.machineID, _ = peerchat.Get(props, "machineid")
	if v, ok := peerchat.Get(props, "profileid"); ok {
		m.profileID = atoi(v)
	}
	if v, ok := peerchat.Get(props, "isGlobal"); ok {
		global = atoi(v) != 0
	}
	if v, ok := peerchat.Get(props, "gameid"); ok {
		g := atoi(v)
		m.gameID = &g
	}
	now := so.rt.Now()
	if v, ok := peerchat.Get(props, "expiressec"); ok && atoi(v) > 0 {
		m.expiresAt = now.Add(time.Duration(atoi(v)) * time.Second)
	}
	setBy(&m, u)
	m.setAt = now
	if !global {
		if strings.Contains(m.channelMask, "*") {
			so.serverPrivmsg(u, "Failed to set usermode")
			return
		}
		m = so.addTemporary(m)
	} else {
		var stored storage.PeerchatUsermode
		ok, err := so.unlocked(ctx, u, func(ctx context.Context) (err error) {
			stored, err = so.deps.Store.CreatePeerchatUsermode(ctx, m.stored())
			return err
		})
		if !ok {
			return
		}
		if err != nil {
			u.s.Log.Warn("peerchat usermode not stored", "error", err)
			so.serverPrivmsg(u, "Failed to set usermode")
			return
		}
		m = fromStored(stored)
		so.usermodes = append(so.usermodes, m)
	}
	u.s.Log.Info("peerchat usermode set", "usermode_id", m.id, "chanmask", m.channelMask, "modeflags", flagsString(m.modeFlags))
	so.usermodeAdded(m)
	so.serverPrivmsg(u, "SETUSERMODE "+serializeUsermode(m))
}

func handleListUsermodes(ctx context.Context, so *Service, u *user, f []string) {
	query := f[1]
	var list []storage.PeerchatUsermode
	ok, err := so.unlocked(ctx, u, func(ctx context.Context) (err error) {
		list, err = so.deps.Store.PeerchatUsermodes(ctx, so.rt.Now())
		return err
	})
	if !ok {
		return
	}
	if err != nil {
		so.serverPrivmsg(u, "Failed to list usermodes")
		return
	}
	so.usermodes = so.usermodes[:0]
	for _, m := range list {
		so.usermodes = append(so.usermodes, fromStored(m))
	}
	var out []usermode
	if !strings.Contains(query, "*") {
		now := so.rt.Now()
		for _, m := range so.temporary {
			if m.live(now) && m.appliesTo(query) {
				out = append(out, m)
			}
		}
	}
	for _, m := range so.usermodes {
		if peerchat.Match(m.channelMask, query) {
			out = append(out, m)
		}
	}
	for _, m := range out {
		so.serverPrivmsg(u, "LISTUSERMODE "+serializeUsermode(m))
	}
	so.serverPrivmsg(u, `LISTUSERMODE \final\1`)
}

func handleDelUsermode(ctx context.Context, so *Service, u *user, f []string) {
	id := int64(atoi(f[1]))
	var gone []usermode
	switch {
	case id < 0:
		gone = so.removeTemporary(func(m usermode) bool { return m.id == id })
	case id > 0:
		var stored storage.PeerchatUsermode
		ok, err := so.unlocked(ctx, u, func(ctx context.Context) (err error) {
			stored, err = so.deps.Store.DeletePeerchatUsermode(ctx, id)
			return err
		})
		if !ok {
			return
		}
		if err == nil {
			gone = append(gone, fromStored(stored))
			for i, m := range so.usermodes {
				if m.id == id {
					so.usermodes = append(so.usermodes[:i], so.usermodes[i+1:]...)
					break
				}
			}
		} else if !errors.Is(err, storage.ErrNotFound) {
			u.s.Log.Warn("peerchat usermode not deleted", "error", err)
		}
	}
	if len(gone) == 0 {
		so.serverPrivmsg(u, "Failed to delete usermode")
		return
	}
	u.s.Log.Info("peerchat usermode deleted", "usermode_id", id)
	for _, m := range gone {
		so.usermodeRemoved(m)
	}
	so.serverPrivmsg(u, "Usermode deleted")
}

func handleSetChanprops(ctx context.Context, so *Service, u *user, f []string) {
	props := peerchat.ParseKV(strings.Join(f[2:], " "))
	get := func(k string) string { v, _ := peerchat.Get(props, k); return v }
	p := storage.PeerchatChanprops{
		ChannelMask: peerchat.ToLower(f[1]), Password: get("password"), EntryMsg: get("entrymsg"),
		Comment: get("comment"), Topic: get("topic"), GroupName: get("groupname"), Limit: atoi(get("limit")),
		SetByNick: u.nick, SetByHost: u.host, SetByPID: u.profileID, SetAt: so.rt.Now(),
	}
	if sec := atoi(get("expiresinsec")); sec > 0 {
		p.ExpiresAt = p.SetAt.Add(time.Duration(sec) * time.Second)
	}
	kick := atoi(get("kickexisting")) != 0
	mode := get("mode")
	for _, m := range channelModeMap {
		if strings.IndexByte(mode, m.char) >= 0 {
			p.ModeFlags |= m.flag
		}
	}
	var stored storage.PeerchatChanprops
	ok, err := so.unlocked(ctx, u, func(ctx context.Context) (err error) {
		stored, err = so.deps.Store.SetPeerchatChanprops(ctx, p)
		return err
	})
	if !ok {
		return
	}
	if err != nil {
		u.s.Log.Warn("peerchat chanprops not stored", "error", err)
		so.serverPrivmsg(u, "Failed to set chanprops")
		return
	}
	replaced := false
	for i := range so.chanprops {
		if so.chanprops[i].ChannelMask == stored.ChannelMask {
			so.chanprops[i], replaced = stored, true
		}
	}
	if !replaced {
		so.chanprops = append(so.chanprops, stored)
	}
	u.s.Log.Info("peerchat chanprops set", "chanprops_id", stored.ID, "chanmask", stored.ChannelMask)
	for _, c := range so.sortedChannels() {
		if peerchat.Match(stored.ChannelMask, c.name) {
			so.applyChanprops(c, so.effectiveChanprops(c.name), kick)
		}
	}
	so.serverPrivmsg(u, `SETCHANPROPS \id\`+itoa(int(stored.ID))+`\final\1`)
}

func serializeChanprops(p storage.PeerchatChanprops) string {
	var b strings.Builder
	add := func(k, v string) { b.WriteString(`\` + k + `\` + v) }
	owner := "0"
	if p.OnlyOwner {
		owner = "1"
	}
	add("id", itoa(int(p.ID)))
	add("chanmask", p.ChannelMask)
	add("password", p.Password)
	add("entrymsg", p.EntryMsg)
	add("comment", p.Comment)
	add("groupname", p.GroupName)
	add("limit", itoa(p.Limit))
	add("modeflags", itoa(p.ModeFlags))
	add("onlyOwner", owner)
	add("topic", p.Topic)
	add("setByNick", p.SetByNick)
	add("setByHost", p.SetByHost)
	add("setByPid", itoa(p.SetByPID))
	add("setAt", formatDate(p.SetAt))
	if !p.ExpiresAt.IsZero() {
		add("expiresAt", formatDate(p.ExpiresAt))
	}
	return b.String()
}

func handleListChanprops(ctx context.Context, so *Service, u *user, f []string) {
	var list []storage.PeerchatChanprops
	ok, err := so.unlocked(ctx, u, func(ctx context.Context) (err error) {
		list, err = so.deps.Store.PeerchatChanprops(ctx)
		return err
	})
	if !ok {
		return
	}
	if err != nil {
		so.serverPrivmsg(u, "Failed to list chanprops")
		return
	}
	so.chanprops = list
	for _, p := range list {
		if strings.EqualFold(p.ChannelMask, f[1]) {
			so.serverPrivmsg(u, "LISTCHANPROPS "+serializeChanprops(p))
		}
	}
	so.serverPrivmsg(u, `LISTCHANPROPS \final\1`)
}

func handleDelChanprops(ctx context.Context, so *Service, u *user, f []string) {
	mask := peerchat.ToLower(f[1])
	ok, err := so.unlocked(ctx, u, func(ctx context.Context) error {
		return so.deps.Store.DeletePeerchatChanprops(ctx, mask)
	})
	if !ok {
		return
	}
	switch {
	case err == nil:
		for i := range so.chanprops {
			if so.chanprops[i].ChannelMask == mask {
				so.chanprops = append(so.chanprops[:i], so.chanprops[i+1:]...)
				break
			}
		}
		u.s.Log.Info("peerchat chanprops deleted", "chanmask", mask)
	case errors.Is(err, storage.ErrNotFound):
	default:
		u.s.Log.Warn("peerchat chanprops not deleted", "error", err)
		so.serverPrivmsg(u, "Failed to delete chanprops")
	}
}

// atoi is C's atoi: optional sign and leading digits, 0 otherwise.
func atoi(s string) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	n := 0
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9' && n < 1<<31; i++ {
		n = n*10 + int(s[i]-'0')
	}
	if neg {
		return -n
	}
	return n
}

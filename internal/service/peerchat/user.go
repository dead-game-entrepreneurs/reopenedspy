package peerchat

import (
	"crypto/rand"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/peerchat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
)

// Operator privileges (upstream tasks.h EOperPrivileges).
const (
	operInvisible    = 1 << 0
	operBanExempt    = 1 << 1
	operGetOps       = 1 << 2
	operGlobalOwner  = 1 << 3
	operGetVoice     = 1 << 4
	operOverride     = 1 << 5
	operWallops      = 1 << 6
	operKill         = 1 << 7
	operFloodExempt  = 1 << 8
	operListOpers    = 1 << 9
	operCTCP         = 1 << 10
	operHidden       = 1 << 11
	operSeeHidden    = 1 << 12
	operManipulate   = 1 << 13
	operServerManage = 1 << 14
	operWebPanel     = 1 << 15
)

// User modes (EUserModes).
const (
	modeQuiet     = 1 << 0 // +q
	modeInvisible = 1 << 1 // +i
	modeGagged    = 1 << 2 // +g
)

// modeFlag maps a mode character to its flag, in upstream's order.
type modeFlag struct {
	flag int
	char byte
}

var userModeMap = []modeFlag{{modeQuiet, 'q'}, {modeInvisible, 'i'}, {modeGagged, 'g'}}

// origin is a message's sender. ID 0 is the server name, -1 the SERVER
// pseudo-user; private origins show their address to global owners only.
type origin struct {
	id                   int
	nick, username, host string
	private              bool
}

var serverUser = origin{id: -1, nick: "SERVER", username: "SERVER", host: "0.0.0.0"}

// user is one connection's peerchat state, guarded by Runtime.Mu.
type user struct {
	s                        *service.Session
	id                       int
	nick, username, realname string
	host                     string
	gameID                   int
	gamename                 string
	profileID, userID        int
	uniquenick               string
	namespaceID              int
	modes                    int
	oper                     int
	registered               bool
	out                      *peerchat.Cipher
	keys                     *keyStore
	channels                 map[*channel]bool
	flood                    int
	connected, lastRecv      time.Time
	lastPing                 time.Time
	closing, done            bool
	reason                   string
}

func (u *user) name() string {
	if u.nick != "" {
		return u.nick
	}
	return "*"
}

func (u *user) origin() origin {
	return origin{id: u.id, nick: u.nick, username: u.username, host: u.host}
}

// peerProfileID is the logged-in profile, or else the profile ID the Peer
// SDK puts in the username ("X<ip>X|<pid>"), which is not proved.
func (u *user) peerProfileID() int {
	if u.profileID != 0 {
		return u.profileID
	}
	i := strings.LastIndexByte(u.username, '|')
	if i < 0 {
		return 0
	}
	n, err := strconv.Atoi(u.username[i+1:])
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// summary is nick!username@ip (UserSummary::ToString).
func (u *user) summary() string { return u.nick + "!" + u.username + "@" + u.host }

func (u *user) sortedChannels() []*channel {
	out := make([]*channel, 0, len(u.channels))
	for c := range u.channels {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// standardKeys are the user details upstream writes into every user and
// channel-user key hash (ApplyUserKeys).
func (u *user) standardKeys() []peerchat.Pair {
	return []peerchat.Pair{
		{Key: "username", Value: u.username}, {Key: "nick", Value: u.nick},
		{Key: "realname", Value: u.realname}, {Key: "gameid", Value: itoa(u.gameID)},
		{Key: "hostname", Value: u.host}, {Key: "profileid", Value: itoa(u.profileID)},
		{Key: "userid", Value: itoa(u.userID)}, {Key: "backendid", Value: itoa(u.id)},
	}
}

func (u *user) applyKeys() {
	for _, p := range u.standardKeys() {
		u.keys.set(p.Key, p.Value)
	}
}

// keyStore is an ordered string hash (a Redis custkeys hash upstream).
type keyStore struct {
	order []string
	vals  map[string]string
}

func newKeyStore() *keyStore { return &keyStore{vals: map[string]string{}} }

func (k *keyStore) set(key, value string) {
	if _, ok := k.vals[key]; !ok {
		k.order = append(k.order, key)
	}
	k.vals[key] = value
}

func (k *keyStore) get(key string) string { return k.vals[key] }

// matching lists the keys matching a wildcard pattern, with their values.
func (k *keyStore) matching(pattern string) []peerchat.Pair {
	var out []peerchat.Pair
	for _, key := range k.order {
		if peerchat.MatchName(pattern, key) {
			out = append(out, peerchat.Pair{Key: key, Value: k.vals[key]})
		}
	}
	return out
}

func (so *Service) send(u *user, line string) {
	b := []byte(line)
	if u.out != nil {
		u.out.Crypt(b)
	}
	u.s.Send(b)
}

// numeric sends ":s NNN <nick>[ <target>] [:]text" (Peer::send_numeric).
func (so *Service) numeric(u *user, num int, target, text string, colon bool) {
	name := u.name()
	if target != "" {
		name += " " + target
	}
	so.numericAs(u, num, name, text, colon)
}

func (so *Service) numericAs(u *user, num int, name, text string, colon bool) {
	c := ""
	if colon {
		c = ":"
	}
	so.send(u, fmt.Sprintf(":%s %03d %s %s%s\r\n", prefix, num, name, c, text))
}

func (so *Service) noSuchTarget(u *user, target string) {
	so.numeric(u, 401, target, "No such nick/channel", true)
}

// message sends ":from TYPE[ dest][ target][ [:]content]"
// (Peer::send_message); users in quiet mode (+q) receive none.
func (so *Service) message(to *user, typ string, from origin, dest, target, content string, noColon bool) {
	if to.modes&modeQuiet != 0 {
		return
	}
	var b strings.Builder
	b.WriteByte(':')
	if from.id == 0 {
		b.WriteString(prefix)
	} else {
		b.WriteString(from.nick + "!" + from.username + "@")
		if so.canSee(to, from) {
			b.WriteString(from.host)
		} else {
			b.WriteByte('*')
		}
	}
	b.WriteString(" " + typ)
	if dest != "" {
		b.WriteString(" " + dest)
	}
	if target != "" {
		b.WriteString(" " + target)
	}
	if content != "" {
		b.WriteByte(' ')
		if !noColon {
			b.WriteByte(':')
		}
		b.WriteString(content)
	}
	b.WriteString("\r\n")
	so.send(to, b.String())
}

// serverPrivmsg is a PRIVMSG from SERVER to u (operator tool replies).
func (so *Service) serverPrivmsg(u *user, text string) {
	so.message(u, "PRIVMSG", serverUser, u.nick, "", text, false)
}

// canSee reports whether viewer sees from's address: global owners always,
// half-ops and above in a shared channel (upstream visibility list).
func (so *Service) canSee(viewer *user, from origin) bool {
	if viewer.oper&operGlobalOwner != 0 {
		return true
	}
	if from.id <= 0 || from.private || from.id == viewer.id {
		return false
	}
	for c := range viewer.channels {
		if m := c.members[viewer.id]; m != nil && level(m.flags) > 1 && c.members[from.id] != nil {
			return true
		}
	}
	return false
}

// toVisible sends a message from u to everyone sharing a channel with it
// (upstream OnChannelBroadcast): QUIT and NICK.
func (so *Service) toVisible(u *user, typ, content string, self bool, from origin) {
	sent := map[int]bool{u.id: true}
	if self {
		so.message(u, typ, from, "", "", content, false)
	}
	for _, c := range u.sortedChannels() {
		m := c.members[u.id]
		if m == nil {
			continue
		}
		for _, other := range c.sorted() {
			p := other.u
			if sent[p.id] || p.closing {
				continue
			}
			if m.flags&chanInvisible == 0 || p.oper&operInvisible != 0 {
				sent[p.id] = true
				so.message(p, typ, from, "", "", content, false)
			}
		}
	}
}

const alphanum = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// randomString is upstream's gen_random: n characters of [0-9A-Za-z].
func randomString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = alphanum[int(b[i])%len(alphanum)]
	}
	return string(b)
}

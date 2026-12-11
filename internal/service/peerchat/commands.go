package peerchat

import (
	"context"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/peerchat"
)

type handler func(ctx context.Context, so *Service, u *user, f []string)

// command is an entry of Peer::m_commands: registration needed, minimum
// arguments, operator privilege and flood weight.
type command struct {
	login  bool
	min    int
	oper   int
	weight int
	fn     handler
}

var commands = map[string]command{
	"CRYPT":         {false, 3, 0, 50, handleCrypt},
	"NICK":          {false, 1, 0, 150, handleNick},
	"REGISTERNICK":  {false, 2, 0, 150, handleRegisterNick},
	"USER":          {false, 4, 0, 50, handleUser},
	"PING":          {false, 0, 0, 50, handlePing},
	"PONG":          {false, 0, 0, 50, func(context.Context, *Service, *user, []string) {}},
	"CDKEY":         {false, 1, 0, 50, handleCDKey},
	"OPER":          {false, 3, 0, 250, handleOper},
	"LOGIN":         {false, 3, 0, 250, handleLogin},
	"LOGINPREAUTH":  {false, 2, 0, 250, handleLoginPreAuth},
	"PRIVMSG":       {true, 2, 0, 50, messageHandler("PRIVMSG")},
	"NOTICE":        {true, 2, 0, 50, messageHandler("NOTICE")},
	"UTM":           {true, 2, 0, 50, messageHandler("UTM")},
	"ATM":           {true, 2, 0, 50, messageHandler("ATM")},
	"JOIN":          {true, 1, 0, 100, handleJoin},
	"PART":          {true, 1, 0, 50, handlePart},
	"QUIT":          {false, 1, 0, 50, handleQuit},
	"MODE":          {true, 1, 0, 100, handleMode},
	"NAMES":         {true, 1, 0, 50, handleNames},
	"USRIP":         {false, 0, 0, 50, handleUserhost},
	"USERHOST":      {false, 0, 0, 50, handleUserhost},
	"TOPIC":         {true, 1, 0, 100, handleTopic},
	"LIST":          {true, 0, 0, 300, handleList},
	"LISTLIMIT":     {true, 2, 0, 300, handleListLimit},
	"WHOIS":         {true, 1, 0, 100, handleWhois},
	"WHO":           {true, 1, 0, 50, handleWho},
	"INVITE":        {true, 2, 0, 100, handleInvite},
	"SETCKEY":       {true, 3, 0, 10, handleSetCKey},
	"GETCKEY":       {true, 5, 0, 10, handleGetCKey},
	"SETCHANKEY":    {true, 2, 0, 10, handleSetChanKey},
	"GETCHANKEY":    {true, 4, 0, 10, handleGetChanKey},
	"SETKEY":        {true, 1, 0, 10, handleSetKey},
	"GETKEY":        {true, 4, 0, 10, handleGetKey},
	"KICK":          {true, 2, 0, 200, handleKick},
	"SETGROUP":      {true, 2, 0, 100, handleSetGroup},
	"LUSERS":        {true, 0, operListOpers, 50, handleLusers},
	"KILL":          {true, 2, operKill, 50, handleKill},
	"SETUSERMODE":   {true, 2, operGlobalOwner, 50, handleSetUsermode},
	"DELUSERMODE":   {true, 1, operGlobalOwner, 50, handleDelUsermode},
	"LISTUSERMODES": {true, 1, operGlobalOwner, 50, handleListUsermodes},
	"LISTCHANPROPS": {true, 1, operGlobalOwner, 50, handleListChanprops},
	"SETCHANPROPS":  {true, 1, operGlobalOwner, 50, handleSetChanprops},
	"DELCHANPROPS":  {true, 1, operGlobalOwner, 50, handleDelChanprops},
}

// command dispatches one line (Peer::handle_command). Unknown commands and
// commands the user may not use yet both answer 421.
func (so *Service) command(ctx context.Context, u *user, line string) {
	f := peerchat.Fields(line)
	if len(f) == 0 {
		return
	}
	name := peerchat.ToUpper(f[0])
	cmd, ok := commands[name]
	if ok && cmd.login && !u.registered {
		ok = false
	}
	if ok && cmd.oper != 0 && u.oper&cmd.oper == 0 {
		ok = false
	}
	if !ok {
		so.numeric(u, 421, "", name+" :Unknown Command", false)
		return
	}
	if len(f) < cmd.min+1 {
		so.numeric(u, 461, "", name+" :Not enough parameters", false)
		return
	}
	u.flood += cmd.weight
	if u.flood >= floodWarningWeight {
		so.serverPrivmsg(u, "Excess Flood: "+itoa(u.flood))
	}
	u.s.Log.Debug("peerchat command", "command", name, "args", loggableArgs(name, f))
	cmd.fn(ctx, so, u, f)
}

func handleCrypt(_ context.Context, so *Service, u *user, f []string) {
	game, ok := so.rt.Catalog.ByName(f[3])
	if !ok || game.SecretKey == "" {
		so.drop(u, "Invalid gamename")
		return
	}
	client, server := randomString(peerchat.ChallengeLen), randomString(peerchat.ChallengeLen)
	so.numeric(u, 705, "", client+" "+server, false)
	if l, ok := u.s.LocalState.(*local); ok {
		l.in = peerchat.NewCipher([]byte(client), []byte(game.SecretKey))
	}
	u.out = peerchat.NewCipher([]byte(server), []byte(game.SecretKey))
	u.gameID, u.gamename = game.ID, game.Name
	u.applyKeys()
	u.s.Log.Info("peerchat crypt", "game", game.Name)
}

func handleNick(_ context.Context, so *Service, u *user, f []string) {
	nick := strings.TrimPrefix(f[1], ":")
	switch {
	case nick == "*" && u.uniquenick != "":
		nick = u.uniquenick + "-gs"
	case nick == "*":
		so.numeric(u, 709, "", "No uniquenick registered", true)
		return
	case !peerchat.ValidNick(nick):
		so.numeric(u, 432, nick, "Erroneous nickname", true)
		return
	}
	key := peerchat.ToLower(nick)
	if holder := so.nicks[key]; holder != nil && holder != u {
		own := u.profileID != 0 && u.uniquenick != "" &&
			(strings.EqualFold(nick, u.uniquenick) || strings.EqualFold(nick, u.uniquenick+"-gs"))
		if !own {
			so.numeric(u, 433, nick, "Nickname is already in use", true)
			return
		}
		so.drop(holder, "Duplicate Login")
	}
	if u.nick != "" && so.nicks[peerchat.ToLower(u.nick)] == u {
		delete(so.nicks, peerchat.ToLower(u.nick))
	}
	so.nicks[key] = u
	if u.registered {
		so.toVisible(u, "NICK", nick, true, u.origin())
		u.s.Log.Info("peerchat nick changed", "nick", nick)
		u.nick = nick
		u.s.Identify(nick)
		return
	}
	u.nick = nick
	so.maybeRegistered(u)
}

func handleUser(_ context.Context, so *Service, u *user, f []string) {
	username, realname := f[1], peerchat.StripColon(f[4])
	if !peerchat.ValidNick(username) {
		so.numeric(u, 468, username, "Erroneous User", true)
		return
	}
	if !peerchat.ValidNick(realname) {
		so.numeric(u, 468, realname, "Erroneous Realname", true)
		return
	}
	u.username, u.realname = username, realname
	so.maybeRegistered(u)
}

// maybeRegistered completes registration once NICK and USER arrived: the
// global usermode check (K-line, gag), then the welcome numerics.
func (so *Service) maybeRegistered(u *user) {
	if u.nick == "" || u.username == "" || u.registered {
		return
	}
	u.registered = true
	global := so.effectiveUsermode("x", u)
	if global&chanBanned != 0 {
		so.drop(u, "KILLED - KLINE")
		return
	}
	if global&chanGagged != 0 {
		u.modes |= modeGagged
	}
	u.applyKeys()
	u.s.Identify(u.nick)
	u.s.Log.Info("peerchat registered", "nick", u.nick, "game", u.gamename, "backend_id", u.id)
	so.numeric(u, 1, "", "Welcome to the "+so.opts.ServerName+" "+u.nick, true)
	so.numeric(u, 2, "", "Your host is "+so.opts.ServerName+", running version 1.0", true)
	so.numeric(u, 3, "", "This server was created Fri Oct 19 1979 at 21:50:00 PDT", true)
	so.numeric(u, 4, "", "s 1.0 iq biklmnopqustvhe", false)
	so.numeric(u, 375, "", "- (M) Message of the day - ", true)
	so.numeric(u, 372, "", "- Welcome to GameSpy", true)
	so.numeric(u, 376, "", "End of MOTD command", true)
	so.numeric(u, 377, "", "Your backend ID is "+itoa(u.id), true)
}

func handlePing(_ context.Context, so *Service, u *user, f []string) {
	end := ""
	if len(f) > 1 {
		end = strings.TrimPrefix(f[1], ":")
	}
	u.lastPing = so.rt.Now()
	so.message(u, "PONG", origin{}, prefix, "", end, false)
}

func handleCDKey(_ context.Context, so *Service, u *user, _ []string) {
	so.numeric(u, 706, "", "1 Success", false)
}

// authenticate runs one Accounts check within the authentication limits.
func (so *Service) authenticate(ctx context.Context, u *user, check func(context.Context, Accounts) (Profile, error)) (Profile, bool) {
	if so.deps.Accounts == nil || !u.s.AllowAuthentication() {
		return Profile{}, false
	}
	var p Profile
	err := u.s.Storage(ctx, func(ctx context.Context) (err error) {
		p, err = check(ctx, so.deps.Accounts)
		return err
	})
	if u.closing {
		return Profile{}, false
	}
	if err != nil {
		u.s.Log.Info("peerchat login failed", "err", err)
		return Profile{}, false
	}
	return p, true
}

func handleOper(ctx context.Context, so *Service, u *user, f []string) {
	p, ok := so.authenticate(ctx, u, func(ctx context.Context, a Accounts) (Profile, error) {
		return a.LoginUniquenick(ctx, f[1], 1, 0, f[3])
	})
	if !ok {
		return
	}
	so.loggedIn(u, p)
	u.oper = 0
	so.message(u, "NOTICE", serverUser, u.nick, "", "Authenticated", false)
	so.operCheck(ctx, u)
}

func handleLogin(ctx context.Context, so *Service, u *user, f []string) {
	namespace, password := atoi(f[1]), f[3]
	var check func(context.Context, Accounts) (Profile, error)
	if len(f) == 4 {
		check = func(ctx context.Context, a Accounts) (Profile, error) {
			return a.LoginUniquenick(ctx, f[2], namespace, -1, password)
		}
	} else {
		nick, email, found := strings.Cut(strings.TrimPrefix(f[4], ":"), "@")
		if !found || len(nick) > 31 {
			so.numeric(u, 708, "", "Invalid login information (0)", true)
			return
		}
		check = func(ctx context.Context, a Accounts) (Profile, error) {
			return a.LoginEmail(ctx, email, nick, namespace, password)
		}
	}
	so.finishLogin(ctx, u, check)
}

func handleLoginPreAuth(ctx context.Context, so *Service, u *user, f []string) {
	so.finishLogin(ctx, u, func(ctx context.Context, a Accounts) (Profile, error) {
		return a.LoginPreAuth(ctx, f[1], f[2])
	})
}

func (so *Service) finishLogin(ctx context.Context, u *user, check func(context.Context, Accounts) (Profile, error)) {
	p, ok := so.authenticate(ctx, u, check)
	if u.closing {
		return
	}
	if !ok {
		so.numeric(u, 708, "", "Invalid login information (0)", true)
		return
	}
	so.loggedIn(u, p)
	so.numeric(u, 707, "", itoa(p.UserID)+" "+itoa(p.ProfileID), false)
	so.operCheck(ctx, u)
}

func (so *Service) loggedIn(u *user, p Profile) {
	u.profileID, u.userID, u.uniquenick, u.namespaceID = p.ProfileID, p.UserID, p.Uniquenick, p.NamespaceID
	u.s.Log.Info("peerchat login", "profile_id", p.ProfileID, "uniquenick", p.Uniquenick)
}

// operCheck loads the profile's global operator flags (Perform_OperCheck).
func (so *Service) operCheck(ctx context.Context, u *user) {
	u.applyKeys()
	var flags int
	ok, err := so.unlocked(ctx, u, func(ctx context.Context) (err error) {
		flags, err = so.deps.Store.PeerchatOperFlags(ctx, u.profileID)
		return err
	})
	if !ok {
		return
	}
	if err != nil {
		u.s.Log.Warn("peerchat operator check failed", "err", err)
		flags = 0
	}
	u.oper = flags
	if flags != 0 {
		u.s.Log.Info("peerchat operator", "operflags", flags)
		so.message(u, "NOTICE", serverUser, u.nick, "", "Rights Granted", false)
	}
}

func handleRegisterNick(ctx context.Context, so *Service, u *user, f []string) {
	namespace, uniquenick := atoi(f[1]), f[2]
	var err error = errNoAccounts
	if so.deps.Accounts != nil && u.profileID != 0 {
		var ok bool
		ok, err = so.unlocked(ctx, u, func(ctx context.Context) error {
			return so.deps.Accounts.RegisterUniquenick(ctx, u.profileID, namespace, uniquenick)
		})
		if !ok {
			return
		}
	}
	if err != nil {
		so.numeric(u, 711, "", `0 \`, true)
		return
	}
	u.uniquenick = uniquenick
	u.s.Log.Info("peerchat uniquenick registered", "uniquenick", uniquenick)
}

type staticError string

func (e staticError) Error() string { return string(e) }

const errNoAccounts = staticError("peerchat: no account service or profile")

func handleQuit(_ context.Context, so *Service, u *user, f []string) {
	so.disconnect(u, peerchat.Trailing(f, 1), "quit")
}

func handleUserhost(_ context.Context, so *Service, u *user, f []string) {
	if len(f) < 2 {
		so.numericAs(u, 302, u.nick, u.nick+"=+"+u.username+"@"+u.host, true)
		return
	}
	t := so.nicks[peerchat.ToLower(f[1])]
	if t == nil {
		so.noSuchTarget(u, f[1])
		return
	}
	addr := "*"
	if t == u || so.canSee(u, t.origin()) {
		addr = t.host
	}
	so.numeric(u, 302, "", t.nick+"=+"+t.username+"@"+addr, true)
}

func handleLusers(_ context.Context, so *Service, u *user, _ []string) {
	so.numeric(u, 251, "", "There are "+itoa(len(so.nicks))+" users", true)
}

func handleKill(_ context.Context, so *Service, u *user, f []string) {
	t := so.nicks[peerchat.ToLower(f[1])]
	if t == nil {
		so.noSuchTarget(u, f[1])
		return
	}
	reason := "KILLED by " + u.nick + ": " + peerchat.Trailing(f, 2)
	u.s.Log.Info("peerchat kill", "target", t.nick)
	so.disconnect(t, reason, "killed")
}

// loggableArgs are the arguments of commands that carry only names, masks and
// modes; anything that can hold a password, key value or message text is "".
func loggableArgs(name string, f []string) string {
	switch name {
	case "LIST", "LISTLIMIT", "NAMES", "WHO", "WHOIS", "MODE", "GETKEY", "GETCKEY", "GETCHANKEY", "USERHOST", "PART":
	case "JOIN":
		if len(f) > 2 {
			f = f[:2] // the channel, never its password
		}
	default:
		return ""
	}
	if name == "PART" && len(f) > 2 {
		f = f[:2] // the channel, never the parting message
	}
	return strings.Join(f[1:], " ")
}

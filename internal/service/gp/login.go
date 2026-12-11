package gp

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Login kinds, in upstream's order of precedence (handle_login.cpp).
const (
	loginNickEmail = "nick"
	loginPreAuth   = "authtoken"
	loginUnique    = "uniquenick"
	loginTicket    = "lt"
)

// loginError maps an account error to GP's (upstream m_auth_cb, with the
// uniquenick task's NoSuchUser remap).
func loginError(kind string, err error) gp.ErrorCode {
	switch {
	case errors.Is(err, accounts.ErrNoSuchUser):
		if kind == loginUnique {
			return gp.ErrLoginBadUniquenick
		}
		return gp.ErrLoginBadEmail
	case errors.Is(err, accounts.ErrInvalidCredentials):
		return gp.ErrLoginBadPassword
	case errors.Is(err, accounts.ErrNickInvalid):
		return gp.ErrLoginBadProfile
	case errors.Is(err, accounts.ErrUniquenickInvalid):
		return gp.ErrLoginBadUniquenick
	}
	return gp.ErrLogin
}

// splitNickEmail splits \user\ at the first '@'; upstream's nick buffer holds
// 31 characters.
func splitNickEmail(user string) (nick, email string) {
	at := strings.IndexByte(user, '@')
	if at < 0 {
		return user, ""
	}
	if at > 31 {
		return "", user[at+1:]
	}
	return user[:at], user[at+1:]
}

// lists is what a login loads besides the account.
type lists struct {
	buddies, blocks, blockedBy []int64
	requests                   []storage.BuddyRequest
	messages                   []storage.OfflineMessage
}

func (g *Service) login(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	if !m.Has("challenge") {
		return g.fail(p, gp.ErrParse, "")
	}
	var kind string
	for _, k := range []string{"user", loginPreAuth, loginUnique, loginTicket} {
		if m.Has(k) {
			kind = k
			break
		}
	}
	if kind == "" {
		return g.fail(p, gp.ErrLoginConnectionFailed, "")
	}
	if kind == "user" {
		kind = loginNickEmail
	}
	if !m.Has("response") {
		return g.fail(p, gp.ErrParse, "")
	}
	id := gp.ID(gp.Value(m, "id"))
	if !p.s.AllowAuthentication() {
		p.s.Log.Warn("gp login throttled")
		return g.fail(p, gp.ErrLogin, id)
	}
	response := m.Value("response")
	if len(response) > 32 {
		response = response[:32] // UT3 appends garbage (upstream)
	}
	c := accounts.Challenge{Server: p.challenge, Client: m.Value("challenge"), Response: response}
	partner, ns := gp.Value(m, "partnerid"), gp.Value(m, "namespaceid")
	nick, email := splitNickEmail(m.Value("user"))
	var res accounts.GPLogin
	var lerr error
	var l lists
	err := p.s.Storage(ctx, func(ctx context.Context) error {
		a := g.deps.Accounts
		switch kind {
		case loginNickEmail:
			res, lerr = a.ProofNickEmail(ctx, accounts.NickEmail{Nick: nick, Email: email, PartnerCode: partner, NamespaceID: ns}, c, g.opts.App)
		case loginPreAuth:
			res, lerr = a.ProofPreAuth(ctx, m.Value(loginPreAuth), c, g.opts.App)
		case loginUnique:
			res, lerr = a.ProofUniquenick(ctx, m.Value(loginUnique), ns, c, g.opts.App)
		case loginTicket:
			res, lerr = a.ProofLoginTicket(ctx, m.Value(loginTicket), c, g.opts.App)
		}
		if lerr != nil {
			return nil
		}
		var err error
		l, err = g.loadLists(ctx, res.Profile.ID)
		return err
	})
	if err == nil {
		err = lerr
	}
	if p.s.Closed() {
		if lerr == nil {
			g.deps.Accounts.DeleteSession(res.Session.Key)
			g.restoreMessages(ctx, p.s, l.messages)
		}
		return service.Keep, nil
	}
	if err != nil {
		code := loginError(kind, err)
		nick, _ := splitNickEmail(m.Value("user")) // the e-mail half is never logged
		p.s.Log.Info("gp login rejected", "method", kind, "nick", nick, "uniquenick", m.Value(loginUnique),
			"reason", err.Error(), "err", int(code))
		return g.fail(p, code, id)
	}
	if p.loggedIn {
		g.leave(p, "relogin")
	}
	g.enter(p, res, l, m, ns)
	return service.Keep, nil
}

func (g *Service) loadLists(ctx context.Context, pid int64) (lists, error) {
	var l lists
	var err error
	if l.buddies, err = g.deps.Lists.Buddies(ctx, pid); err != nil {
		return l, err
	}
	if l.blocks, err = g.deps.Lists.Blocks(ctx, pid); err != nil {
		return l, err
	}
	if l.blockedBy, err = g.deps.Lists.BlockedBy(ctx, pid); err != nil {
		return l, err
	}
	if l.requests, err = g.deps.Lists.BuddyRequests(ctx, pid, g.deps.Accounts.BuddyRequestCutoff()); err != nil {
		return l, err
	}
	l.messages, err = g.deps.Lists.TakeOfflineMessages(ctx, pid)
	return l, err
}

// restoreMessages puts back offline messages taken for a connection that
// closed before they were sent.
func (g *Service) restoreMessages(ctx context.Context, s *service.Session, ms []storage.OfflineMessage) {
	if len(ms) == 0 {
		return
	}
	s.Unlocked(ctx, func(ctx context.Context) error {
		for _, msg := range ms {
			g.deps.Lists.AddOfflineMessage(ctx, msg, max(g.opts.OfflineMessages, len(ms)))
		}
		return nil
	})
}

// enter completes a login: \lc\2, then the buddy (\bdy\) and block (\blk\)
// lists, statuses, pending requests and offline messages.
func (g *Service) enter(p *peer, res accounts.GPLogin, l lists, m kv.Message, ns int) {
	p.loggedIn, p.user, p.profile, p.namespace = true, res.User, res.Profile, ns
	p.key, p.renewAt = res.Session.Key, res.Session.ExpiresAt.Add(-renewEarly)
	p.gamename = m.Value("gamename")
	p.status = gp.Status{Status: gp.StatusOffline, Addr: p.s.PeerAddr}
	p.buddies, p.blocks, p.blockedBy = map[int64]gp.Status{}, map[int64]bool{}, map[int64]bool{}
	name := res.Profile.Uniquenick
	if name == "" {
		name = res.Profile.Nick
	}
	p.s.Identify(name)
	p.s.Log.Info("gp login accepted", "profile_id", res.Profile.ID, "user_id", res.User.ID, "nick", res.Profile.Nick,
		"uniquenick", res.Profile.Uniquenick, "namespaceid", ns, "game", p.gamename)

	var b strings.Builder
	b.WriteString(`\lc\2\sesskey\1\userid\` + strconv.FormatInt(res.User.ID, 10) + `\profileid\` +
		strconv.FormatInt(res.Profile.ID, 10))
	if res.Profile.Uniquenick != "" {
		b.WriteString(`\uniquenick\` + res.Profile.Uniquenick)
	}
	b.WriteString(`\lt\` + res.Session.Key + `\proof\` + res.Proof + gp.ID(gp.Value(m, "id")))
	g.send(p, b.String())

	if len(l.buddies) > 0 {
		g.send(p, `\bdy\`+strconv.Itoa(len(l.buddies))+`\list\`+joinIDs(l.buddies))
	}
	if len(l.blocks) > 0 {
		g.send(p, `\blk\`+strconv.Itoa(len(l.blocks))+`\list\`+joinIDs(l.blocks))
	}
	for _, id := range l.buddies {
		p.buddies[id] = g.currentStatus(id)
	}
	for _, id := range l.blocks {
		p.blocks[id] = true
	}
	for _, id := range l.blockedBy {
		p.blockedBy[id] = true
	}
	// upstream send_list_status: blocks first, then buddies
	for _, id := range l.blocks {
		g.inform(p, id, gp.OfflineStatus, false)
	}
	for _, id := range l.buddies {
		g.inform(p, id, p.buddies[id], false)
	}
	for _, r := range l.requests {
		if !p.blocks[r.From] {
			g.send(p, requestMessage(r.From, r.Reason))
		}
	}
	for _, msg := range l.messages {
		g.send(p, gp.BuddyMessage(msg.Type, msg.From, msg.CreatedAt.Unix(), msg.Message))
	}
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

func requestMessage(from int64, reason string) string {
	return gp.BuddyMessage(gp.BMRequest, from, 0, reason+"|signed|"+gp.UnsignedSignature)
}

// password reads passenc, passwordenc, password or pass, in upstream's order.
func password(m kv.Message) (string, bool) {
	for _, k := range []string{"passenc", "passwordenc"} {
		if v, ok := m.Get(k); ok {
			return gp.DecodePassword(v), true
		}
	}
	for _, k := range []string{"password", "pass"} {
		if v, ok := m.Get(k); ok {
			return v, true
		}
	}
	return "", false
}

// cdkey reads cdkey or cdkeyenc.
func cdkey(m kv.Message) string {
	if v, ok := m.Get("cdkey"); ok {
		return v
	}
	if v, ok := m.Get("cdkeyenc"); ok {
		return gp.DecodePassword(v)
	}
	return ""
}

// newUserError maps a register error (upstream m_newuser_cb; UserExists is
// a password mismatch here, as in search).
func newUserError(err error) gp.ErrorCode {
	switch {
	case errors.Is(err, accounts.ErrUniquenickInUse):
		return gp.ErrNewUserUniquenickInUse
	case errors.Is(err, accounts.ErrInvalidCredentials), errors.Is(err, accounts.ErrUserExists):
		return gp.ErrNewUserBadPassword
	case errors.Is(err, accounts.ErrNickInvalid):
		return gp.ErrNewUserBadNick
	case errors.Is(err, accounts.ErrUniquenickInvalid):
		return gp.ErrNewUserUniquenickInvalid
	case errors.Is(err, accounts.ErrEmailInvalid):
		return gp.ErrNewUser
	}
	return gp.ErrDatabase
}

// newUser registers a user and profile; it does not log in.
func (g *Service) newUser(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	partner := gp.Value(m, "partnerid")
	if !m.Has("partnerid") {
		partner = gp.Value(m, "partnercode")
	}
	email, ok := m.Get("email")
	if !ok {
		return g.fail(p, gp.ErrParse, "")
	}
	pw, ok := password(m)
	if !ok {
		return g.fail(p, gp.ErrParse, "")
	}
	id := gp.ID(gp.Value(m, "id"))
	if !p.s.AllowAuthentication() {
		p.s.Log.Warn("gp newuser throttled")
		return g.fail(p, gp.ErrNewUser, id)
	}
	key := cdkey(m)
	gameID, gameKnown := 0, false
	if game, ok := g.rt.Catalog.ByName(m.Value("gamename")); ok {
		gameID, gameKnown = game.ID, true
	}
	r := accounts.Registration{Email: email, Password: pw, PartnerCode: partner, Nick: m.Value("nick"),
		Uniquenick: m.Value("uniquenick"), NamespaceID: gp.Value(m, "namespaceid")}
	var u storage.User
	var pr storage.Profile
	var rerr, kerr error
	err := p.s.Storage(ctx, func(ctx context.Context) error {
		u, pr, rerr = g.deps.Accounts.Register(ctx, r)
		if rerr == nil && key != "" && gameKnown && g.deps.CDKeys != nil {
			kerr = g.deps.CDKeys.AssociateCDKey(ctx, gameID, pr.ID, key)
		}
		return nil
	})
	if kerr != nil {
		p.s.Log.Info("gp newuser cd key not registered", "profile_id", pr.ID, "reason", kerr.Error())
	}
	if err == nil {
		err = rerr
	}
	if err != nil {
		code := newUserError(err)
		extra := ""
		var inUse *accounts.InUseError
		if errors.As(err, &inUse) && inUse.ProfileID != 0 {
			extra = `\pid\` + strconv.FormatInt(inUse.ProfileID, 10)
		}
		p.s.Log.Info("gp newuser rejected", "nick", r.Nick, "uniquenick", r.Uniquenick,
			"reason", err.Error(), "err", int(code))
		return g.fail(p, code, extra+id)
	}
	p.s.Log.Info("gp user registered", "user_id", u.ID, "profile_id", pr.ID, "nick", pr.Nick,
		"uniquenick", pr.Uniquenick, "namespaceid", pr.NamespaceID)
	g.send(p, `\nur\\userid\`+strconv.FormatInt(u.ID, 10)+`\profileid\`+strconv.FormatInt(pr.ID, 10)+id)
	if key != "" && !gameKnown {
		return g.fail(p, gp.ErrGeneral, "Cannot register CD Key - Invalid game supplied")
	}
	return service.Keep, nil
}

// logout ends the auth session and the connection.
func (g *Service) logout(_ context.Context, p *peer, _ kv.Message) (service.Outcome, error) {
	g.leave(p, "logout")
	return service.Close, nil
}

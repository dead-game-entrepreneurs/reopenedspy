// Package search is GameSpy Presence search (TCP 29901): profile search,
// account checks, nick lists, registration, buddy lists of a profile and
// uniquenick suggestions, one request per connection as upstream.
// docs/services/search.md.
package search

import (
	"bufio"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Accounts is what search needs from the account service (*accounts.Service).
type Accounts interface {
	AuthNickEmail(ctx context.Context, l accounts.NickEmail, password string) (storage.User, storage.Profile, error)
	AuthUser(ctx context.Context, l accounts.UserLookup, password string) (storage.User, error)
	Register(ctx context.Context, r accounts.Registration) (storage.User, storage.Profile, error)
	User(ctx context.Context, id int64) (storage.User, error)
	UserByEmail(ctx context.Context, email string, partnerCode int) (storage.User, error)
	Profile(ctx context.Context, id int64) (storage.Profile, error)
	FindProfiles(ctx context.Context, q storage.ProfileQuery) ([]storage.Profile, error)
	ProfilesOfUser(ctx context.Context, userID int64, namespaceID int) ([]storage.Profile, error)
	SuggestUniquenicks(ctx context.Context, preferred string, namespaceID, n int) ([]string, error)
}

// Lists reads buddy lists (storage.Accounts).
type Lists interface {
	Buddies(ctx context.Context, from int64) ([]int64, error)
	BuddiesOf(ctx context.Context, to int64) ([]int64, error)
}

// Deps are search's collaborators.
type Deps struct {
	Accounts Accounts
	Lists    Lists
}

// Options are search's settings.
type Options struct {
	// IdleTimeout closes a silent connection; default 240 s (upstream's
	// SM_PING_TIME * 2).
	IdleTimeout time.Duration
	// MaxResults caps a profile search; default 100.
	MaxResults int
}

// Service is the search service of the presence runtime.
type Service struct {
	rt   *service.Runtime
	deps Deps
	opts Options
}

// New builds the search service.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = 240 * time.Second
	}
	if opts.MaxResults <= 0 {
		opts.MaxResults = 100
	}
	return &Service{rt: rt, deps: deps, opts: opts}
}

var _ service.Protocol = (*Service)(nil)

// suggestions is upstream's MAX_SUGGESTIONS.
const suggestions = 5

// hidden replaces emails the owner keeps private.
const hidden = "[hidden]"

// Name is the listener name.
func (sv *Service) Name() string { return "search" }

// IdleTimeout overrides Runtime.Timeout.
func (sv *Service) IdleTimeout() time.Duration { return sv.opts.IdleTimeout }

// Open sends nothing: the client speaks first.
func (sv *Service) Open(context.Context, *service.Session) {}

// Read reads one \final\-terminated message.
func (sv *Service) Read(_ *service.Session, r *bufio.Reader) (any, error) { return gp.ReadMessage(r) }

// Close has nothing to release.
func (sv *Service) Close(*service.Session) {}

// Handle dispatches by command; unknown ones and pmatch and profilelist get
// no reply, as upstream.
func (sv *Service) Handle(ctx context.Context, s *service.Session, msg any) (service.Outcome, error) {
	m := msg.(kv.Message)
	s.Log.Debug("search message", "command", m.Command())
	switch m.Command() {
	case "search":
		return sv.search(ctx, s, m, false)
	case "searchunique":
		return sv.search(ctx, s, m, true)
	case "valid":
		return sv.valid(ctx, s, m)
	case "nicks":
		return sv.nicks(ctx, s, m)
	case "check":
		return sv.check(ctx, s, m)
	case "newuser":
		return sv.newUser(ctx, s, m)
	case "others":
		return sv.others(ctx, s, m, false)
	case "otherslist":
		return sv.others(ctx, s, m, true)
	case "uniquesearch":
		return sv.uniqueSearch(ctx, s, m)
	}
	return service.Keep, nil
}

func reply(s *service.Session, msg string, close bool) (service.Outcome, error) {
	s.Send(gp.Frame(msg))
	if close {
		return service.Close, nil
	}
	return service.Keep, nil
}

func fail(s *service.Session, code gp.ErrorCode) (service.Outcome, error) {
	return reply(s, gp.ErrorMessage(code, ""), code.Fatal())
}

// password reads passenc, passwordenc, pass or password (search's order).
func password(m kv.Message) (string, bool) {
	for _, k := range []string{"passenc", "passwordenc"} {
		if v, ok := m.Get(k); ok {
			return gp.DecodePassword(v), true
		}
	}
	for _, k := range []string{"pass", "password"} {
		if v, ok := m.Get(k); ok {
			return v, true
		}
	}
	return "", false
}

func partner(m kv.Message, keys ...string) int {
	for _, k := range keys {
		if v, ok := m.Get(k); ok {
			return gp.Int(v)
		}
	}
	return storage.AnyPartner
}

func namespaceList(m kv.Message, keys ...string) []int {
	var out []int
	for _, k := range keys {
		if v, ok := m.Get(k); ok {
			for _, part := range strings.Split(v, ",") {
				out = append(out, gp.Int(part))
			}
		}
	}
	return out
}

// usersOf loads the owners of profiles.
func (sv *Service) usersOf(ctx context.Context, ps []storage.Profile) (map[int64]storage.User, error) {
	users := map[int64]storage.User{}
	for _, p := range ps {
		if _, ok := users[p.UserID]; ok {
			continue
		}
		u, err := sv.deps.Accounts.User(ctx, p.UserID)
		if err != nil && !errors.Is(err, accounts.ErrNoSuchUser) {
			return nil, err
		}
		users[p.UserID] = u
	}
	return users, nil
}

func email(u storage.User, show bool) string {
	if show || u.PublicMask&gp.MaskEmail != 0 {
		return u.Email
	}
	return hidden
}

// search is \search\ and \searchunique\: profiles by email, nick or
// uniquenick in namespaces, as \bsr\ entries and \bsrdone\.
func (sv *Service) search(ctx context.Context, s *service.Session, m kv.Message, unique bool) (service.Outcome, error) {
	q := storage.ProfileQuery{Nick: m.Value("nick"), Uniquenick: m.Value("uniquenick"), PartnerCode: storage.AnyPartner,
		Limit: sv.opts.MaxResults}
	if unique {
		if ns := gp.Value(m, "namespaceid"); ns != 0 {
			q.NamespaceIDs = append(q.NamespaceIDs, ns)
		}
		q.NamespaceIDs = append(q.NamespaceIDs, namespaceList(m, "namespaceids", "namespaces")...)
	} else {
		if m.Has("namespaceid") {
			q.NamespaceIDs = append(q.NamespaceIDs, gp.Value(m, "namespaceid"))
		}
		q.NamespaceIDs = append(q.NamespaceIDs, namespaceList(m, "namespaceids")...)
	}
	mail := m.Value("email")
	pc := partner(m, "partnerid", "partnercode")
	var ps []storage.Profile
	var users map[int64]storage.User
	err := s.Unlocked(ctx, func(ctx context.Context) error {
		if mail != "" {
			u, err := sv.deps.Accounts.UserByEmail(ctx, mail, pc)
			if errors.Is(err, accounts.ErrNoSuchUser) {
				return nil
			}
			if err != nil {
				return err
			}
			q.UserID = u.ID
		}
		var err error
		if ps, err = sv.deps.Accounts.FindProfiles(ctx, q); err != nil {
			return err
		}
		users, err = sv.usersOf(ctx, ps)
		return err
	})
	if err != nil {
		s.Log.Warn("search failed", "err", err)
		ps = nil
	}
	var b strings.Builder
	for _, p := range ps {
		u := users[p.UserID]
		b.WriteString(`\bsr\` + strconv.FormatInt(p.ID, 10) + `\nick\` + p.Nick + `\firstname\` + p.Firstname +
			`\lastname\` + p.Lastname + `\email\` + email(u, mail != "") + `\uniquenick\` + p.Uniquenick +
			`\namespaceid\` + strconv.Itoa(p.NamespaceID))
	}
	b.WriteString(`\bsrdone\`)
	s.Log.Info("search", "unique", unique, "nick", q.Nick, "uniquenick", q.Uniquenick, "email", mail, "results", len(ps))
	return reply(s, b.String(), true)
}

// valid is \valid\: whether a user exists for userid or email (\vr\1 or 0).
func (sv *Service) valid(ctx context.Context, s *service.Session, m kv.Message) (service.Outcome, error) {
	id := int64(gp.Value(m, "userid"))
	mail := m.Value("email")
	pc := partner(m, "partnercode", "partnerid")
	found := false
	s.Unlocked(ctx, func(ctx context.Context) error {
		var err error
		switch {
		case id != 0:
			var u storage.User
			u, err = sv.deps.Accounts.User(ctx, id)
			found = err == nil && (mail == "" || strings.EqualFold(u.Email, mail)) && (pc < 0 || u.PartnerCode == pc)
		case mail != "":
			_, err = sv.deps.Accounts.UserByEmail(ctx, mail, pc)
			found = err == nil
		}
		return nil
	})
	s.Log.Info("search valid", "email", mail, "userid", id, "found", found)
	if found {
		return reply(s, `\vr\1`, true)
	}
	return reply(s, `\vr\0`, true)
}

func loginCode(err error) gp.ErrorCode {
	switch {
	case errors.Is(err, accounts.ErrNoSuchUser):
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

// nicks is \nicks\: a user's profiles after a password check
// (\nr\0\nick\..\uniquenick\..\ndone\); the connection stays open.
func (sv *Service) nicks(ctx context.Context, s *service.Session, m kv.Message) (service.Outcome, error) {
	pw, ok := password(m)
	if !ok {
		return fail(s, gp.ErrParse)
	}
	l := accounts.UserLookup{ID: int64(gp.Value(m, "userid")), Email: m.Value("email"),
		PartnerCode: partner(m, "partnercode", "partnerid")}
	ns := -1
	if m.Has("namespaceid") {
		ns = gp.Value(m, "namespaceid")
	}
	if !s.AllowAuthentication() {
		s.Log.Warn("search nicks throttled")
		return reply(s, `\nr\`+strconv.Itoa(int(gp.ErrLogin))+`\ndone\`, false)
	}
	var ps []storage.Profile
	var aerr error
	err := s.Storage(ctx, func(ctx context.Context) error {
		u, err := sv.deps.Accounts.AuthUser(ctx, l, pw)
		if err != nil {
			aerr = err
			return nil
		}
		ps, err = sv.deps.Accounts.ProfilesOfUser(ctx, u.ID, ns)
		return err
	})
	if err == nil {
		err = aerr
	}
	if err != nil {
		s.Log.Info("search nicks rejected", "email", l.Email, "userid", l.ID, "reason", err.Error())
		return reply(s, `\nr\`+strconv.Itoa(int(loginCode(err)))+`\ndone\`, false)
	}
	var b strings.Builder
	b.WriteString(`\nr\0`)
	for _, p := range ps {
		b.WriteString(`\nick\` + p.Nick + `\uniquenick\` + p.Uniquenick)
	}
	b.WriteString(`\ndone\`)
	s.Log.Info("search nicks", "email", l.Email, "userid", l.ID, "profiles", len(ps))
	return reply(s, b.String(), false)
}

// check is \check\: a password check for nick and email (\cur\0\pid\N or
// \cur\CODE).
func (sv *Service) check(ctx context.Context, s *service.Session, m kv.Message) (service.Outcome, error) {
	if !m.Has("email") || !m.Has("nick") {
		return service.Keep, nil
	}
	pw, ok := password(m)
	if !ok {
		return fail(s, gp.ErrParse)
	}
	l := accounts.NickEmail{Nick: m.Value("nick"), Email: m.Value("email"), PartnerCode: partner(m, "partnerid"),
		NamespaceID: -1}
	if m.Has("namespaceid") {
		l.NamespaceID = gp.Value(m, "namespaceid")
	}
	if !s.AllowAuthentication() {
		s.Log.Warn("search check throttled")
		return reply(s, `\cur\`+strconv.Itoa(int(gp.ErrCheck)), true)
	}
	var p storage.Profile
	var aerr error
	err := s.Storage(ctx, func(ctx context.Context) error {
		_, p, aerr = sv.deps.Accounts.AuthNickEmail(ctx, l, pw)
		return nil
	})
	if err == nil {
		err = aerr
	}
	if err != nil {
		code := gp.ErrCheck
		switch {
		case errors.Is(err, accounts.ErrNoSuchUser):
			code = gp.ErrCheckBadEmail
		case errors.Is(err, accounts.ErrInvalidCredentials):
			code = gp.ErrCheckBadPassword
		case errors.Is(err, accounts.ErrNickInvalid), errors.Is(err, accounts.ErrUniquenickInvalid):
			code = gp.ErrCheckBadNick
		}
		s.Log.Info("search check rejected", "email", l.Email, "nick", l.Nick, "reason", err.Error())
		return reply(s, `\cur\`+strconv.Itoa(int(code)), true)
	}
	s.Log.Info("search check accepted", "email", l.Email, "nick", l.Nick, "profileid", p.ID)
	return reply(s, `\cur\0\pid\`+strconv.FormatInt(p.ID, 10), true)
}

// newUser is \newuser\: registers a user and profile (\nur\CODE\pid\N).
func (sv *Service) newUser(ctx context.Context, s *service.Session, m kv.Message) (service.Outcome, error) {
	if !m.Has("email") || !m.Has("nick") {
		return fail(s, gp.ErrParse)
	}
	pw, ok := password(m)
	if !ok {
		return fail(s, gp.ErrParse)
	}
	r := accounts.Registration{Email: m.Value("email"), Password: pw, Nick: m.Value("nick"),
		Uniquenick: m.Value("uniquenick"), NamespaceID: gp.Value(m, "namespaceid"), PartnerCode: gp.Value(m, "partnerid")}
	if !s.AllowAuthentication() {
		s.Log.Warn("search newuser throttled")
		return reply(s, `\nur\`+strconv.Itoa(int(gp.ErrNewUser))+`\pid\0`, true)
	}
	var p storage.Profile
	var rerr error
	err := s.Storage(ctx, func(ctx context.Context) error {
		_, p, rerr = sv.deps.Accounts.Register(ctx, r)
		return nil
	})
	if err == nil {
		err = rerr
	}
	code := 0
	pid := p.ID
	if err != nil {
		pid = 0
		var inUse *accounts.InUseError
		if errors.As(err, &inUse) {
			pid = inUse.ProfileID
		}
		switch {
		case errors.Is(err, accounts.ErrUniquenickInUse):
			code = int(gp.ErrNewUserUniquenickInUse)
		case errors.Is(err, accounts.ErrInvalidCredentials), errors.Is(err, accounts.ErrUserExists):
			code = int(gp.ErrNewUserBadPassword)
		case errors.Is(err, accounts.ErrNickInvalid):
			code = int(gp.ErrNewUserBadNick)
		case errors.Is(err, accounts.ErrUniquenickInvalid):
			code = int(gp.ErrNewUserUniquenickInvalid)
		default:
			code = int(gp.ErrNewUser)
		}
		s.Log.Info("search newuser rejected", "email", r.Email, "nick", r.Nick, "uniquenick", r.Uniquenick,
			"reason", err.Error())
	} else {
		s.Log.Info("search user registered", "email", r.Email, "nick", p.Nick, "uniquenick", p.Uniquenick,
			"profileid", p.ID, "userid", p.UserID)
	}
	return reply(s, `\nur\`+strconv.Itoa(code)+`\pid\`+strconv.FormatInt(pid, 10), true)
}

// others is \others\ (profileid's buddy list) and \otherslist\ (which of
// opids have profileid on their list).
func (sv *Service) others(ctx context.Context, s *service.Session, m kv.Message, reverse bool) (service.Outcome, error) {
	pid := int64(gp.Value(m, "profileid"))
	var opids []int64
	if reverse {
		for _, part := range strings.Split(m.Value("opids"), "|") {
			if part != "" {
				opids = append(opids, int64(gp.Int(part)))
			}
		}
	}
	var ps []storage.Profile
	var users map[int64]storage.User
	err := s.Unlocked(ctx, func(ctx context.Context) error {
		var ids []int64
		var err error
		if reverse {
			ids, err = sv.deps.Lists.BuddiesOf(ctx, pid)
		} else {
			ids, err = sv.deps.Lists.Buddies(ctx, pid)
		}
		if err != nil {
			return err
		}
		for _, id := range ids {
			if reverse && len(opids) > 0 && !slices.Contains(opids, id) {
				continue
			}
			p, err := sv.deps.Accounts.Profile(ctx, id)
			if errors.Is(err, accounts.ErrNoSuchUser) {
				continue
			}
			if err != nil {
				return err
			}
			ps = append(ps, p)
		}
		users, err = sv.usersOf(ctx, ps)
		return err
	})
	if err != nil {
		s.Log.Warn("search others failed", "profileid", pid, "err", err)
		ps = nil
	}
	head, done := `\others\`, `\odone\`
	if reverse {
		head, done = `\otherslist\`, `\oldone\`
	}
	var b strings.Builder
	b.WriteString(head)
	n := 0
	for _, p := range ps {
		u := users[p.UserID]
		if reverse && u.PublicMask&gp.MaskBuddyList != 0 {
			continue
		}
		n++
		b.WriteString(`\o\` + strconv.FormatInt(p.ID, 10) + `\nick\` + p.Nick + `\first\` + p.Firstname + `\last\` +
			p.Lastname + `\email\` + email(u, false) + `\uniquenick\` + p.Uniquenick + `\namespaceid\` +
			strconv.Itoa(p.NamespaceID))
	}
	b.WriteString(done)
	s.Log.Info("search others", "reverse", reverse, "profileid", pid, "results", n)
	return reply(s, b.String(), true)
}

// uniqueSearch is \uniquesearch\: free uniquenicks like preferrednick
// (\us\N\nick\..\usdone\).
func (sv *Service) uniqueSearch(ctx context.Context, s *service.Session, m kv.Message) (service.Outcome, error) {
	preferred, ok := m.Get("preferrednick")
	if !ok {
		return fail(s, gp.ErrParse)
	}
	ns := gp.Value(m, "namespaceid")
	var names []string
	err := s.Unlocked(ctx, func(ctx context.Context) error {
		var err error
		names, err = sv.deps.Accounts.SuggestUniquenicks(ctx, preferred, ns, suggestions)
		return err
	})
	if err != nil {
		s.Log.Warn("search uniquesearch failed", "err", err)
	}
	var b strings.Builder
	b.WriteString(`\us\` + strconv.Itoa(len(names)))
	for _, n := range names {
		b.WriteString(`\nick\` + n)
	}
	b.WriteString(`\usdone\`)
	s.Log.Info("search uniquesearch", "preferred", preferred, "namespaceid", ns, "results", len(names))
	return reply(s, b.String(), true)
}

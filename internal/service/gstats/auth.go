package gstats

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

var errNoAccounts = errors.New("gstats: accounts service unavailable")

// auth is the game login: \auth\\gamename\..\response\..\port\..\id\..
func (g *Service) auth(s *service.Session, p *peer, m kv.Message) (service.Outcome, error) {
	lid := gstats.Atoi(m.Value("id"))
	if !m.Has("gamename") || !m.Has("response") {
		return g.fail(s, errParse, "auth without gamename or response")
	}
	name := m.Value("gamename")
	game, ok := g.rt.Catalog.ByName(name)
	if !ok || game.SecretKey == "" {
		s.Log.Info("game authentication rejected", "gamename", name, "reason", "unknown game")
		return g.fail(s, errConnectionClosed, "unknown game")
	}
	if m.Value("response") != gstats.Response(p.challenge, game.SecretKey) {
		s.Log.Info("game authentication rejected", "gamename", game.Name, "reason", "bad response")
		return g.fail(s, errConnectionClosed, "bad game response")
	}
	p.game = game
	s.Log.Info("game authenticated", "gamename", game.Name)
	g.send(s, `\lc\2\sesskey\`+strconv.Itoa(int(p.sesskey))+`\proof\0\id\`+strconv.Itoa(lid))
	return service.Keep, nil
}

// authp is profile authentication by profile ID, CD key hash and nick, or
// GP auth token: \authp\\pid\..\resp\..\lid\..
func (g *Service) authp(ctx context.Context, s *service.Session, p *peer, m kv.Message) (service.Outcome, error) {
	pid := gstats.Atoi(m.Value("pid"))
	lid := gstats.Atoi(m.Value("lid"))
	if !m.Has("resp") {
		return g.fail(s, errParse, "authp without resp")
	}
	resp := m.Value("resp")
	p.lastLID = max(p.lastLID, lid)
	challenge := gstats.SessionChallenge(p.sesskey)
	gameID, sesskey := g.gameID(p), p.sesskey
	var method string
	var op func(context.Context) (Profile, error)
	switch {
	case pid != 0:
		method = "profileid"
		op = func(ctx context.Context) (Profile, error) {
			if g.deps.Accounts == nil {
				return Profile{}, errNoAccounts
			}
			return g.deps.Accounts.AuthProfile(ctx, pid, challenge, resp)
		}
	case m.Has("keyhash") && m.Has("nick"):
		method = "cdkey"
		hash, nick := m.Value("keyhash"), m.Value("nick")
		op = func(ctx context.Context) (Profile, error) { return g.cdkeyAuth(ctx, gameID, hash, nick, resp, sesskey) }
	case m.Has("authtoken"):
		method = "authtoken"
		token := m.Value("authtoken")
		op = func(ctx context.Context) (Profile, error) {
			if g.deps.Accounts == nil {
				return Profile{}, errNoAccounts
			}
			return g.deps.Accounts.AuthToken(ctx, token, challenge, resp)
		}
	default:
		return g.fail(s, errParse, "authp without credentials")
	}
	var prof Profile
	var err error
	if !s.AllowAuthentication() {
		err = errRateLimited
	} else {
		err = s.Unlocked(ctx, func(ctx context.Context) error {
			var opErr error
			prof, opErr = op(ctx)
			return opErr
		})
	}
	if s.Closed() || g.peers[s] != p {
		return service.Close, nil
	}
	if err != nil {
		if lid >= p.lastLID {
			p.profile = Profile{}
		}
		s.Log.Info("profile authentication failed", "method", method, "profileid", pid, "reason", reason(err))
		g.send(s, `\pauthr\-1\errmsg\`+errorTable[codeFor(err)]+`\lid\`+strconv.Itoa(lid))
		return service.Keep, nil
	}
	p.authed[prof.ID] = true
	p.profile = prof
	s.Identify(prof.Nick)
	s.Log.Info("profile authenticated", "method", method, "profileid", prof.ID)
	g.send(s, `\pauthr\`+strconv.Itoa(prof.ID)+`\lid\`+strconv.Itoa(lid))
	return service.Keep, nil
}

// cdkeyAuth is web backend CDKeyAuth: the key's owner's profile with nick,
// proved by the hex MD5 of the plaintext key and the session challenge.
func (g *Service) cdkeyAuth(ctx context.Context, gameID int, hash, nick, resp string, sesskey int32) (Profile, error) {
	prof, key, err := g.profileFromCDKey(ctx, gameID, hash, nick)
	if err == nil && gstats.Proof(key.Key, sesskey) != strings.ToLower(resp) {
		err = ErrBadCredentials
	}
	if err == nil || !(errors.Is(err, errUnknownKey) || errors.Is(err, ErrBadCredentials)) {
		return prof, err
	}
	if g.opts.CDKeyFallbackProfile == 0 {
		return Profile{}, ErrBadCredentials
	}
	return g.deps.Accounts.Profile(ctx, g.opts.CDKeyFallbackProfile)
}

// profileFromCDKey is web backend LookupProfileFromCDKey: nick is found or
// created among the profiles of the key's owner (its first registration).
func (g *Service) profileFromCDKey(ctx context.Context, gameID int, hash, nick string) (Profile, storage.CDKey, error) {
	if g.deps.Store == nil || g.deps.Accounts == nil {
		return Profile{}, storage.CDKey{}, errNoAccounts
	}
	key, err := g.deps.Store.CDKeyByHash(ctx, gameID, hash)
	if errors.Is(err, storage.ErrNotFound) {
		return Profile{}, key, errUnknownKey
	}
	if err != nil {
		return Profile{}, key, err
	}
	pids, err := g.deps.Store.CDKeyProfiles(ctx, key.ID)
	if err != nil {
		return Profile{}, key, err
	}
	if len(pids) == 0 {
		return Profile{}, key, ErrNoSuchProfile
	}
	owner, err := g.deps.Accounts.Profile(ctx, pids[0])
	if err != nil {
		return Profile{}, key, err
	}
	prof, err := g.deps.Accounts.UserProfile(ctx, owner.UserID, nick)
	if err != nil {
		return Profile{}, key, err
	}
	if prof.Nick != nick {
		return Profile{}, key, errUnknownKey
	}
	return prof, key, nil
}

// getpid finds a profile by CD key hash and nick: \getpid\\nick\..\keyhash\..\lid\..
func (g *Service) getpid(ctx context.Context, s *service.Session, p *peer, m kv.Message) (service.Outcome, error) {
	if !m.Has("nick") || !m.Has("keyhash") || !m.Has("lid") {
		return g.fail(s, errParse, "getpid without nick, keyhash or lid")
	}
	lid := strconv.Itoa(gstats.Atoi(m.Value("lid")))
	gameID, hash, nick := g.gameID(p), m.Value("keyhash"), m.Value("nick")
	var prof Profile
	err := s.Unlocked(ctx, func(ctx context.Context) error {
		var opErr error
		prof, _, opErr = g.profileFromCDKey(ctx, gameID, hash, nick)
		return opErr
	})
	if s.Closed() || g.peers[s] != p {
		return service.Close, nil
	}
	if err != nil {
		s.Log.Debug("profile lookup by cd key failed", "reason", reason(err))
		g.send(s, `\getpidr\-1\errmsg\`+errorTable[codeFor(err)]+`\lid\`+lid)
		return service.Keep, nil
	}
	// Upstream makes the found profile current without proving it.
	p.profile = prof
	s.Log.Debug("profile found by cd key", "profileid", prof.ID)
	g.send(s, `\getpidr\`+strconv.Itoa(prof.ID)+`\lid\`+lid)
	return service.Keep, nil
}

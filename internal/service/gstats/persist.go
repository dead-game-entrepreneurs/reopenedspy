package gstats

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

var errNoStore = errors.New("gstats: storage unavailable")

// getpd reads persistent data:
// \getpd\\pid\..\ptype\..\dindex\..\keys\..\lid\..\mod\..
func (g *Service) getpd(ctx context.Context, s *service.Session, p *peer, m kv.Message) (service.Outcome, error) {
	lid := gstats.Atoi(m.Value("lid"))
	pid := gstats.Atoi(m.Value("pid"))
	index := gstats.Atoi(m.Value("dindex"))
	mod := gstats.Atoi(m.Value("mod"))
	ptype := gstats.Atoi(m.Value("ptype"))
	switch ptype {
	case storage.PersistPrivateRO, storage.PersistPrivateRW:
		if !p.authed[pid] || pid != p.profile.ID {
			return g.fail(s, errNotLoggedIn, "private getpd for an unproved profile")
		}
	case storage.PersistPublicRO, storage.PersistPublicRW:
	default:
		return service.Keep, nil
	}
	key := storage.PersistKey{ProfileID: pid, GameID: g.gameID(p), Type: ptype, Index: index}
	var since time.Time
	if mod > 0 {
		since = time.Unix(int64(mod), 0)
	}
	// GetPersistData sends an empty \keys\ for blob reads, so only named keys
	// make a keyed read; an empty list falls back to every key when no blob.
	keys := gstats.KeyList(m.Value("keys"))
	keyed, allKeys := len(keys) > 0, m.Has("keys")
	var data []byte
	var modified time.Time
	err := s.Unlocked(ctx, func(ctx context.Context) error {
		if g.deps.Store == nil {
			return errNoStore
		}
		// Upstream fails the lookup for a profile that does not exist.
		if g.deps.Accounts != nil {
			if _, err := g.deps.Accounts.Profile(ctx, pid); err != nil {
				return err
			}
		}
		if keyed {
			values, err := g.deps.Store.PersistValues(ctx, key, keys, since)
			data, modified = keyedData(values, keys)
			return err
		}
		d, err := g.deps.Store.PersistData(ctx, key, since)
		if errors.Is(err, storage.ErrNotFound) {
			if !allKeys {
				return nil
			}
			// A blob older than mod is unchanged, not missing: no keyed fallback.
			if !since.IsZero() {
				if _, err := g.deps.Store.PersistData(ctx, key, time.Time{}); !errors.Is(err, storage.ErrNotFound) {
					return err
				}
			}
			values, err := g.deps.Store.PersistValues(ctx, key, nil, since)
			data, modified = keyedData(values, nil)
			return err
		}
		data, modified = d.Data, d.Modified
		return err
	})
	if s.Closed() || g.peers[s] != p {
		return service.Close, nil
	}
	ok := 1
	if err != nil {
		ok, data, modified = 0, nil, time.Time{}
		s.Log.Debug("getpd failed", "profile_id", pid, "reason", reason(err))
	}
	var b bytes.Buffer
	b.WriteString(`\getpdr\` + strconv.Itoa(ok) + `\lid\` + strconv.Itoa(lid) + `\pid\` + strconv.Itoa(pid))
	if !modified.IsZero() {
		b.WriteString(`\mod\` + strconv.FormatInt(modified.Unix(), 10))
	}
	b.WriteString(`\length\` + strconv.Itoa(len(data)) + `\data\`)
	b.Write(data)
	s.Send(gstats.Encode(b.Bytes()))
	return service.Keep, nil
}

// keyedData is \x01key\x01value for each value, in the requested order when
// keys were named, and the latest modification time.
func keyedData(values []storage.PersistValue, keys []string) ([]byte, time.Time) {
	if len(keys) > 0 {
		byKey := map[string]storage.PersistValue{}
		for _, v := range values {
			byKey[v.Key] = v
		}
		values = values[:0:0]
		seen := map[string]bool{}
		for _, k := range keys {
			if v, ok := byKey[k]; ok && !seen[k] {
				seen[k] = true
				values = append(values, v)
			}
		}
	}
	var b bytes.Buffer
	var latest time.Time
	for _, v := range values {
		b.WriteByte(1)
		b.WriteString(v.Key)
		b.WriteByte(1)
		b.Write(cString(v.Value))
		if v.Modified.After(latest) {
			latest = v.Modified
		}
	}
	return b.Bytes(), latest
}

// cString cuts b at its first NUL, as upstream streams values as C strings.
func cString(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// setpd writes persistent data:
// \setpd\\pid\..\ptype\..\dindex\..\kv\..\lid\..\length\..\data\..
func (g *Service) setpd(ctx context.Context, s *service.Session, p *peer, m kv.Message) (service.Outcome, error) {
	lid := gstats.Atoi(m.Value("lid"))
	pid := gstats.Atoi(m.Value("pid"))
	index := gstats.Atoi(m.Value("dindex"))
	ptype := gstats.Atoi(m.Value("ptype"))
	if !p.authed[pid] || ptype == storage.PersistPublicRO || ptype == storage.PersistPrivateRO {
		return g.fail(s, errNotLoggedIn, "setpd for an unproved profile or read-only type")
	}
	key := storage.PersistKey{ProfileID: pid, GameID: g.gameID(p), Type: ptype, Index: index}
	data := []byte(m.Value("data"))
	var values []storage.PersistValue
	keyed := gstats.Atoi(m.Value("kv")) != 0
	if keyed {
		for _, pair := range gstats.ParseKV(string(data)).Pairs {
			values = append(values, storage.PersistValue{Key: pair.Key, Value: cString([]byte(pair.Value))})
		}
	}
	var modified time.Time
	err := s.Unlocked(ctx, func(ctx context.Context) error {
		if g.deps.Store == nil {
			return errNoStore
		}
		var err error
		if keyed {
			modified, err = g.deps.Store.SetPersistValues(ctx, key, values)
		} else {
			modified, err = g.deps.Store.SetPersistData(ctx, key, data)
		}
		return err
	})
	if s.Closed() || g.peers[s] != p {
		return service.Close, nil
	}
	ok, mod := 1, modified.Unix()
	if err != nil {
		ok, mod = 0, 0
		s.Log.Debug("setpd failed", "profile_id", pid, "reason", reason(err))
	} else {
		s.Log.Debug("persistent data stored", "profile_id", pid, "ptype", ptype, "dindex", index, "keyed", keyed)
	}
	g.send(s, `\setpdr\`+strconv.Itoa(ok)+`\lid\`+strconv.Itoa(lid)+`\pid\`+strconv.Itoa(pid)+
		`\mod\`+strconv.FormatInt(mod, 10))
	return service.Keep, nil
}

// newgame starts a game snapshot for a client session key: \newgame\\sesskey\..
func (g *Service) newgame(ctx context.Context, s *service.Session, p *peer, m kv.Message) (service.Outcome, error) {
	sk := gstats.Atoi(m.Value("sesskey"))
	var id int64
	if p.game != nil {
		// Only a proved profile is recorded: getpid makes one current unproved.
		// The challenge is what the SDK's GetChallenge gives games for proofs.
		gameID, profileID, ip, challenge := p.game.ID, 0, s.PeerAddr.String(), gstats.SessionChallenge(p.sesskey)
		if p.authed[p.profile.ID] {
			profileID = p.profile.ID
		}
		err := s.Unlocked(ctx, func(ctx context.Context) error {
			if g.deps.Store == nil {
				return errNoStore
			}
			var err error
			id, err = g.deps.Store.CreateGameSnapshot(ctx, gameID, profileID, ip, challenge)
			return err
		})
		if s.Closed() || g.peers[s] != p {
			return service.Close, nil
		}
		if err != nil {
			s.Log.Warn("game snapshot not created", "reason", err.Error())
			id = 0
		} else {
			s.Log.Info("game snapshot started", "game", p.game.Name, "snapshot", id, "profile_id", profileID)
		}
	}
	p.games[sk] = id
	waiting := p.waiting[sk]
	delete(p.waiting, sk)
	for _, msg := range waiting {
		if out, err := g.updgame(ctx, s, p, msg); out != service.Keep || err != nil {
			return out, err
		}
	}
	return service.Keep, nil
}

// updgame adds a snapshot update: \updgame\\sesskey\..\done\..\gamedata\..
func (g *Service) updgame(ctx context.Context, s *service.Session, p *peer, m kv.Message) (service.Outcome, error) {
	sk := gstats.Atoi(m.Value("sesskey"))
	id, known := p.games[sk]
	if !known {
		p.waiting[sk] = append(p.waiting[sk], m)
		if len(p.waiting[sk]) > maxWaiting || len(p.waiting) > maxWaiting {
			return g.fail(s, errBadSesskey, "too many updgame messages for unknown session keys")
		}
		return service.Keep, nil
	}
	if id == 0 || p.game == nil {
		return service.Keep, nil
	}
	done := gstats.Atoi(m.Value("done")) != 0
	u := storage.GameSnapshotUpdate{ProfileID: p.profile.ID, GameID: p.game.ID,
		Data: gstats.KeyMap(m.Value("gamedata")), Completed: done}
	err := s.Unlocked(ctx, func(ctx context.Context) error {
		if g.deps.Store == nil {
			return errNoStore
		}
		if err := g.deps.Store.AppendGameSnapshot(ctx, id, u); err != nil || !done || g.deps.Processor == nil {
			return err
		}
		snap, err := g.deps.Store.GameSnapshot(ctx, id)
		if err == nil {
			g.deps.Processor.SnapshotCompleted(ctx, snap)
		}
		return err
	})
	if s.Closed() || g.peers[s] != p {
		return service.Close, nil
	}
	switch {
	case err != nil:
		s.Log.Warn("game snapshot update not stored", "snapshot", id, "reason", err.Error())
	case done:
		s.Log.Info("game snapshot completed", "game", p.game.Name, "snapshot", id)
	default:
		s.Log.Debug("game snapshot updated", "snapshot", id)
	}
	return service.Keep, nil
}

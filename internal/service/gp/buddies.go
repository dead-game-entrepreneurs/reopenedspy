package gp

import (
	"context"
	"errors"
	"strconv"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// unlocked runs a storage operation without Runtime.Mu and reports whether
// p is still logged in as the same profile afterwards.
func (g *Service) unlocked(ctx context.Context, p *peer, op func(ctx context.Context) error) (bool, error) {
	pid := p.profile.ID
	err := p.s.Unlocked(ctx, op)
	return !p.s.Closed() && p.loggedIn && p.profile.ID == pid, err
}

// setStatus is \status\: status, statstring, locstring; buddies are told.
func (g *Service) setStatus(_ context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	if v, ok := m.Get("status"); ok {
		p.status.Status = gp.Int(v)
	}
	if v, ok := m.Get("statstring"); ok {
		p.status.StatusText = v
	}
	if v, ok := m.Get("locstring"); ok {
		p.status.Location = v
	}
	g.broadcast(p.profile.ID, p.status)
	return service.Keep, nil
}

// addBuddy asks newprofileid to authorize p; the request waits for it.
func (g *Service) addBuddy(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	if !m.Has("newprofileid") {
		return g.fail(p, gp.ErrParse, "")
	}
	to := int64(gp.Value(m, "newprofileid"))
	reason := m.Value("reason")
	if _, ok := p.buddies[to]; ok {
		return g.fail(p, gp.ErrAddBuddyAlreadyBuddy, "")
	}
	if p.blocks[to] {
		return g.fail(p, gp.ErrAddBuddyIsOnBlocklist, "")
	}
	if to == p.profile.ID || to <= 0 {
		return g.fail(p, gp.ErrAddBuddyBadNew, "")
	}
	from, blocked := p.profile.ID, p.blockedBy[to]
	ok, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		if _, err := g.deps.Accounts.Profile(ctx, to); err != nil {
			return err
		}
		if blocked {
			return nil
		}
		return g.deps.Lists.AddBuddyRequest(ctx, storage.BuddyRequest{From: from, To: to, Reason: reason,
			CreatedAt: g.rt.Now()})
	})
	if errors.Is(err, accounts.ErrNoSuchUser) || errors.Is(err, storage.ErrNotFound) {
		if ok {
			return g.fail(p, gp.ErrAddBuddyBadNew, "")
		}
		return service.Keep, nil
	}
	if err != nil {
		p.s.Log.Warn("gp buddy request failed", "to", to, "err", err)
		if ok {
			return g.fail(p, gp.ErrAddBuddy, "")
		}
		return service.Keep, nil
	}
	p.s.Log.Info("gp buddy request", "profile_id", from, "to", to)
	if !blocked {
		g.deliver(to, requestMessage(from, reason))
	}
	return service.Keep, nil
}

// authAdd is p authorizing fromprofileid's request: p joins its list.
func (g *Service) authAdd(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	if !m.Has("fromprofileid") {
		return g.fail(p, gp.ErrParse, "")
	}
	requester, me := int64(gp.Value(m, "fromprofileid")), p.profile.ID
	var granted bool
	_, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		var err error
		granted, err = g.deps.Lists.TakeBuddyRequest(ctx, requester, me, g.deps.Accounts.BuddyRequestCutoff())
		if err != nil || !granted {
			return err
		}
		return g.deps.Lists.AddBuddy(ctx, requester, me)
	})
	if err != nil {
		p.s.Log.Warn("gp authorize failed", "from", requester, "err", err)
		return service.Keep, nil
	}
	if !granted {
		p.s.Log.Info("gp authorize without request", "from", requester)
		return service.Keep, nil
	}
	p.s.Log.Info("gp buddy authorized", "profile_id", me, "from", requester)
	st := g.currentStatus(me)
	for _, q := range g.online(requester) {
		q.buddies[me] = gp.OfflineStatus
		g.send(q, gp.BuddyMessage(gp.BMAuth, me, 0,
			"I have authorized your request to add me to your list|signed|"+gp.UnsignedSignature))
		g.inform(q, me, st, true)
	}
	return service.Keep, nil
}

// delBuddy removes delprofileid from p's list.
func (g *Service) delBuddy(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	if !m.Has("delprofileid") {
		return g.fail(p, gp.ErrParse, "")
	}
	other, me := int64(gp.Value(m, "delprofileid")), p.profile.ID
	if _, ok := p.buddies[other]; !ok {
		return g.fail(p, gp.ErrDelBuddyNotBuddy, "")
	}
	delete(p.buddies, other)
	for _, q := range g.online(me) {
		delete(q.buddies, other)
	}
	if _, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		_, err := g.deps.Lists.RemoveBuddy(ctx, me, other)
		return err
	}); err != nil {
		p.s.Log.Warn("gp delete buddy failed", "buddy", other, "err", err)
		return service.Keep, nil
	}
	p.s.Log.Info("gp buddy deleted", "profile_id", me, "buddy", other)
	return service.Keep, nil
}

// revoke takes p off profileid's list and tells profileid; it also drops
// profileid's pending request to p (a denial).
func (g *Service) revoke(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	if !m.Has("profileid") {
		return g.fail(p, gp.ErrParse, "")
	}
	other, me := int64(gp.Value(m, "profileid")), p.profile.ID
	var removed bool
	if _, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		if _, err := g.deps.Lists.TakeBuddyRequest(ctx, other, me, g.deps.Accounts.BuddyRequestCutoff()); err != nil {
			return err
		}
		var err error
		removed, err = g.deps.Lists.RemoveBuddy(ctx, other, me)
		return err
	}); err != nil {
		p.s.Log.Warn("gp revoke failed", "from", other, "err", err)
		return service.Keep, nil
	}
	if !removed {
		return service.Keep, nil
	}
	p.s.Log.Info("gp buddy revoked", "profile_id", me, "from", other)
	for _, q := range g.online(other) {
		delete(q.buddies, me)
		g.send(q, gp.BuddyMessage(gp.BMRevoke, me, 0, "I have revoked you from my list.|signed|"+gp.UnsignedSignature))
	}
	return service.Keep, nil
}

// addBlock blocks profileid: p looks offline to it and it to p.
func (g *Service) addBlock(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	if !m.Has("profileid") {
		return g.fail(p, gp.ErrParse, "")
	}
	other, me := int64(gp.Value(m, "profileid")), p.profile.ID
	if p.blocks[other] {
		return g.fail(p, gp.ErrAddBlockAlreadyBlocked, "")
	}
	for _, q := range g.online(me) {
		q.blocks[other] = true
	}
	if _, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		return g.deps.Lists.AddBlock(ctx, me, other)
	}); err != nil {
		p.s.Log.Info("gp block not stored", "blocked", other, "reason", err.Error())
		return service.Keep, nil
	}
	p.s.Log.Info("gp block added", "profile_id", me, "blocked", other)
	for _, q := range g.online(other) {
		q.blockedBy[me] = true
		if st, ok := q.buddies[me]; ok {
			g.inform(q, me, st, false)
		}
	}
	return service.Keep, nil
}

// removeBlock (also delblock) unblocks profileid.
func (g *Service) removeBlock(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	if !m.Has("profileid") {
		return g.fail(p, gp.ErrParse, "")
	}
	other, me := int64(gp.Value(m, "profileid")), p.profile.ID
	if !p.blocks[other] {
		return g.fail(p, gp.ErrRemoveBlockNotBlocked, "")
	}
	for _, q := range g.online(me) {
		delete(q.blocks, other)
	}
	var removed bool
	if _, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		var err error
		removed, err = g.deps.Lists.RemoveBlock(ctx, me, other)
		return err
	}); err != nil || !removed {
		return service.Keep, nil
	}
	p.s.Log.Info("gp block removed", "profile_id", me, "blocked", other)
	for _, q := range g.online(other) {
		delete(q.blockedBy, me)
		if st, ok := q.buddies[me]; ok {
			g.inform(q, me, st, false)
		}
	}
	return service.Keep, nil
}

// offlineTypes are the buddy messages kept for offline recipients.
func offlineType(t int) bool { return t == gp.BMMessage || t == gp.BMUTM }

// buddyMessage is \bm\: a message (1), UTM (5), ping (102) or pong (103) to
// a buddy t.
func (g *Service) buddyMessage(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	if !m.Has("t") || !m.Has("bm") || !m.Has("msg") {
		return g.fail(p, gp.ErrParse, "")
	}
	to, typ, text := int64(gp.Value(m, "t")), gp.Value(m, "bm"), m.Value("msg")
	if _, ok := p.buddies[to]; !ok {
		return g.fail(p, gp.ErrBMNotBuddy, "")
	}
	online := len(g.online(to)) > 0
	if !online && (!offlineType(typ) || g.opts.OfflineMessages < 0) {
		return g.fail(p, gp.ErrBMBuddyOffline, "")
	}
	switch typ {
	case gp.BMMessage, gp.BMUTM, gp.BMPing, gp.BMPong:
	default:
		return service.Keep, nil
	}
	if p.blockedBy[to] {
		return service.Keep, nil
	}
	if online {
		p.s.Log.Debug("gp buddy message", "to", to, "type", typ)
		g.deliver(to, gp.BuddyMessage(typ, p.profile.ID, 0, text))
		return service.Keep, nil
	}
	msg := storage.OfflineMessage{From: p.profile.ID, To: to, Type: typ, Message: text, CreatedAt: g.rt.Now()}
	var stored bool
	if _, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		var err error
		stored, err = g.deps.Lists.AddOfflineMessage(ctx, msg, g.opts.OfflineMessages)
		return err
	}); err != nil {
		p.s.Log.Warn("gp offline message failed", "to", to, "err", err)
		return service.Keep, nil
	}
	p.s.Log.Debug("gp offline message", "to", to, "type", typ, "stored", stored)
	return service.Keep, nil
}

// profileInvite is \pinvite\: a game invite (bm 101) to profileid.
func (g *Service) profileInvite(_ context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	to := int64(gp.Value(m, "profileid"))
	if p.blockedBy[to] {
		return service.Keep, nil
	}
	msg := "|p|" + strconv.Itoa(gp.Value(m, "productid")) + "|l|" + p.status.Location
	p.s.Log.Debug("gp invite", "to", to)
	g.deliver(to, gp.BuddyMessage(gp.BMInvite, p.profile.ID, 0, msg))
	return service.Keep, nil
}

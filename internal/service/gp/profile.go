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

// getProfile is \getprofile\: \pi\ with the fields the owner's public mask
// shows (all of them to the same user).
func (g *Service) getProfile(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	if !m.Has("profileid") || !m.Has("id") {
		return service.Keep, nil
	}
	target := int64(gp.Value(m, "profileid"))
	var u storage.User
	var pr storage.Profile
	ok, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		var err error
		u, pr, err = g.deps.Accounts.ProfileWithUser(ctx, target)
		return err
	})
	if !ok {
		return service.Keep, nil
	}
	if errors.Is(err, accounts.ErrNoSuchUser) {
		return g.fail(p, gp.ErrGetProfileBadProfile, "")
	}
	if err != nil {
		p.s.Log.Warn("gp getprofile failed", "target", target, "err", err)
		return g.fail(p, gp.ErrGetProfile, "")
	}
	g.send(p, profileInfo(u, pr, p.user.ID == u.ID, gp.Value(m, "id")))
	return service.Keep, nil
}

// profileInfo is upstream's m_getprofile_callback reply.
func profileInfo(u storage.User, p storage.Profile, self bool, id int) string {
	var b strings.Builder
	add := func(k, v string) { b.WriteString(`\` + k + `\` + strings.ReplaceAll(v, `\`, "")) }
	num := func(k string, v int) { add(k, strconv.Itoa(v)) }
	shows := func(mask int) bool { return self || u.PublicMask&mask != 0 }
	b.WriteString(`\pi\`)
	add("profileid", strconv.FormatInt(p.ID, 10))
	add("userid", strconv.FormatInt(u.ID, 10))
	if p.Nick != "" {
		add("nick", p.Nick)
	}
	if p.Uniquenick != "" {
		add("uniquenick", p.Uniquenick)
	}
	if shows(gp.MaskEmail) && u.Email != "" {
		add("email", u.Email)
	}
	if p.Firstname != "" {
		add("firstname", p.Firstname)
	}
	if p.Lastname != "" {
		add("lastname", p.Lastname)
	}
	if shows(gp.MaskHomepage) && p.Homepage != "" {
		add("homepage", p.Homepage)
	}
	if shows(gp.MaskSex) {
		num("sex", p.Sex)
	}
	if p.ICQUIN != 0 {
		num("icquin", p.ICQUIN)
	}
	if shows(gp.MaskZipcode) && p.Zipcode != 0 {
		num("zipcode", p.Zipcode)
	}
	for _, f := range []struct {
		k string
		v int
	}{{"pic", p.Pic}, {"ooc", p.Ooc}, {"ind", p.Ind}, {"mar", p.Mar}} {
		if f.v != 0 {
			num(f.k, f.v)
		}
	}
	if shows(gp.MaskBirthday) {
		num("birthday", gp.GPDate(p.Birthday.Year, p.Birthday.Month, p.Birthday.Day))
	}
	if shows(gp.MaskCountryCode) {
		add("countrycode", p.CountryCode)
	}
	add("aim", p.AIMName)
	add("videocard1string", p.VideoCard1String)
	add("videocard2string", p.VideoCard2String)
	add("osstring", p.OSString)
	num("id", id)
	add("sig", gp.UnsignedSignature)
	return b.String()
}

// updatePro is \updatepro\: profile fields, and the user's publicmask. It has
// no reply; present keys change, absent keys keep their values.
func (g *Service) updatePro(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	pid, uid := p.profile.ID, p.user.ID
	var pr storage.Profile
	var u storage.User
	var perr, uerr error
	ok, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		var err error
		if pr, err = g.deps.Accounts.Profile(ctx, pid); err != nil {
			return err
		}
		applyProfile(&pr, m)
		perr = g.deps.Accounts.UpdateProfile(ctx, pr)
		if v, has := m.Get("publicmask"); has {
			if u, err = g.deps.Accounts.User(ctx, uid); err != nil {
				return err
			}
			u.PublicMask = gp.Int(v)
			uerr = g.deps.Accounts.UpdateUser(ctx, u, "")
		}
		return nil
	})
	if err == nil {
		err = errors.Join(perr, uerr)
	}
	if err != nil {
		p.s.Log.Info("gp updatepro refused", "reason", err.Error())
	}
	if !ok {
		return service.Keep, nil
	}
	if perr == nil && pr.ID != 0 {
		for _, q := range g.online(pid) {
			q.profile = pr
		}
	}
	if m.Has("publicmask") && uerr == nil && u.ID != 0 {
		for _, q := range g.online(pid) {
			q.user = u
		}
	}
	return service.Keep, nil
}

func applyProfile(pr *storage.Profile, m kv.Message) {
	ints := map[string]*int{"zipcode": &pr.Zipcode, "sex": &pr.Sex, "pic": &pr.Pic, "ooc": &pr.Ooc, "ind": &pr.Ind,
		"mar": &pr.Mar, "chc": &pr.Chc, "i1": &pr.I1, "icquin": &pr.ICQUIN}
	strs := map[string]*string{"nick": &pr.Nick, "uniquenick": &pr.Uniquenick, "firstname": &pr.Firstname,
		"lastname": &pr.Lastname, "countrycode": &pr.CountryCode, "videocard1string": &pr.VideoCard1String,
		"videocard2string": &pr.VideoCard2String, "osstring": &pr.OSString, "aim": &pr.AIMName, "homepage": &pr.Homepage}
	for _, kvp := range m.Pairs[1:] {
		if dst, ok := ints[kvp.Key]; ok {
			*dst = gp.Int(kvp.Value)
		} else if dst, ok := strs[kvp.Key]; ok {
			*dst = kvp.Value
		} else if kvp.Key == "birthday" {
			y, mo, d := gp.ParseGPDate(gp.Int(kvp.Value))
			pr.Birthday = storage.Date{Year: y, Month: mo, Day: d}
		}
	}
}

// updateUI is \updateui\: hardware fields, email and password. It has no
// reply but GP_UPDATEUI_BAD_EMAIL when the email is taken.
func (g *Service) updateUI(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	uid := p.user.ID
	var u storage.User
	var uerr error
	pw := ""
	if v, ok := m.Get("passwordenc"); ok {
		pw = gp.DecodePassword(v)
	} else if v, ok := m.Get("password"); ok {
		pw = v
	}
	ok, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		var err error
		if u, err = g.deps.Accounts.User(ctx, uid); err != nil {
			return err
		}
		ints := map[string]*int{"cpubrandid": &u.CPUBrandID, "cpuspeed": &u.CPUSpeed, "vidocard1ram": &u.VideoCard1RAM,
			"videocard1ram": &u.VideoCard1RAM, "vidocard2ram": &u.VideoCard2RAM, "videocard2ram": &u.VideoCard2RAM,
			"connectionid": &u.ConnectionID, "connectionspeed": &u.ConnectionSpeed}
		for _, kvp := range m.Pairs[1:] {
			if dst, ok := ints[kvp.Key]; ok {
				*dst = gp.Int(kvp.Value)
			}
		}
		if v, ok := m.Get("hasnetwork"); ok {
			u.HasNetwork = gp.Int(v) != 0
		}
		if v, ok := m.Get("email"); ok {
			u.Email = v
		}
		uerr = g.deps.Accounts.UpdateUser(ctx, u, pw)
		if uerr == nil {
			u, uerr = g.deps.Accounts.User(ctx, uid)
		}
		return nil
	})
	if err == nil {
		err = uerr
	}
	if !ok {
		return service.Keep, nil
	}
	if errors.Is(err, accounts.ErrUserExists) {
		return g.fail(p, gp.ErrUpdateUIBadEmail, "")
	}
	if err != nil {
		p.s.Log.Info("gp updateui refused", "reason", err.Error())
		return service.Keep, nil
	}
	p.s.Log.Info("gp user updated", "user_id", uid, "password_changed", pw != "")
	for _, q := range g.peers {
		if q.loggedIn && q.user.ID == uid {
			q.user = u
		}
	}
	return service.Keep, nil
}

// newProfile is \newprofile\: a profile for p's user in p's namespace, or,
// with replace, a rename of the profile oldnick.
func (g *Service) newProfile(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	id := gp.ID(gp.Value(m, "id"))
	nick := m.Value("nick")
	old := m.Value("oldnick")
	if old == "" {
		old = nick
	}
	replace := gp.Value(m, "replace") != 0
	uid, ns := p.user.ID, p.namespace
	var pr storage.Profile
	ok, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		if replace {
			ps, err := g.deps.Accounts.ProfilesOfUser(ctx, uid, ns)
			if err != nil {
				return err
			}
			for _, o := range ps {
				if strings.EqualFold(o.Nick, old) {
					o.Nick = nick
					pr = o
					return g.deps.Accounts.UpdateProfile(ctx, o)
				}
			}
		}
		var err error
		pr, err = g.deps.Accounts.NewProfile(ctx, uid, nick, "", ns)
		return err
	})
	if !ok {
		return service.Keep, nil
	}
	if err != nil {
		code := gp.ErrNewProfile
		if errors.Is(err, accounts.ErrNickInUse) {
			code = gp.ErrNewProfileBadNick
		}
		p.s.Log.Info("gp newprofile refused", "nick", nick, "reason", err.Error())
		return g.fail(p, code, id)
	}
	p.s.Log.Info("gp profile created", "profile_id", pr.ID, "nick", pr.Nick, "replace", replace)
	g.send(p, `\npr\1\profileid\`+strconv.FormatInt(pr.ID, 10)+id)
	return service.Keep, nil
}

// delProfile is \delprofile\: deletes p's profile (never the user's last)
// and ends the connection.
func (g *Service) delProfile(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	pid := p.profile.ID
	ok, err := g.unlocked(ctx, p, func(ctx context.Context) error { return g.deps.Accounts.DeleteProfile(ctx, pid) })
	if errors.Is(err, accounts.ErrCannotDeleteLastProfile) {
		return g.fail(p, gp.ErrDelProfileLastProfile, "")
	}
	if err != nil {
		p.s.Log.Info("gp delprofile refused", "reason", err.Error())
		return g.fail(p, gp.ErrDelProfile, "")
	}
	p.s.Log.Info("gp profile deleted", "profile_id", pid)
	if !ok {
		return service.Keep, nil
	}
	g.send(p, `\dpr\1`+gp.ID(gp.Value(m, "id")))
	return service.Close, nil
}

// registerNick is \registernick\: sets p's uniquenick.
func (g *Service) registerNick(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	id := gp.ID(gp.Value(m, "id"))
	nick, has := m.Get("uniquenick")
	if !has {
		return g.fail(p, gp.ErrParse, id)
	}
	if p.profile.NamespaceID == 0 {
		return g.fail(p, gp.ErrRegisterUniquenickBadNamespace, id)
	}
	pid := p.profile.ID
	var pr storage.Profile
	ok, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		var err error
		if pr, err = g.deps.Accounts.Profile(ctx, pid); err != nil {
			return err
		}
		pr.Uniquenick = nick
		return g.deps.Accounts.UpdateProfile(ctx, pr)
	})
	if !ok {
		return service.Keep, nil
	}
	if errors.Is(err, accounts.ErrUniquenickInUse) {
		return g.fail(p, gp.ErrRegisterUniquenickTaken, id)
	}
	if err != nil {
		p.s.Log.Info("gp registernick refused", "uniquenick", nick, "reason", err.Error())
		return g.fail(p, gp.ErrRegisterUniquenick, id)
	}
	for _, q := range g.online(pid) {
		q.profile = pr
	}
	p.s.Log.Info("gp uniquenick registered", "profile_id", pid, "uniquenick", nick)
	g.send(p, `\rn\1`+id)
	return service.Keep, nil
}

// registerCDKey is \registercdkey\: ties a CD key of gameid (or the login's
// game) to p's profile.
func (g *Service) registerCDKey(ctx context.Context, p *peer, m kv.Message) (service.Outcome, error) {
	key := cdkey(m)
	gameID, gameKnown := gp.Value(m, "gameid"), m.Has("gameid")
	if game, ok := g.rt.Catalog.ByName(p.gamename); ok && !gameKnown {
		gameID, gameKnown = game.ID, true
	}
	if g.deps.CDKeys == nil || !gameKnown || key == "" {
		return g.fail(p, gp.ErrRegisterCDKey, "")
	}
	pid := p.profile.ID
	ok, err := g.unlocked(ctx, p, func(ctx context.Context) error {
		return g.deps.CDKeys.AssociateCDKey(ctx, gameID, pid, key)
	})
	if !ok {
		return service.Keep, nil
	}
	switch {
	case err == nil:
	case errors.Is(err, ErrCDKeyAlreadySet):
		return g.fail(p, gp.ErrRegisterCDKeyAlreadySet, "")
	case errors.Is(err, ErrCDKeyTaken):
		return g.fail(p, gp.ErrRegisterCDKeyAlreadyTaken, "")
	case errors.Is(err, ErrCDKeyInvalid):
		return g.fail(p, gp.ErrRegisterCDKeyBadKey, "")
	default:
		p.s.Log.Info("gp registercdkey refused", "game_id", gameID, "reason", err.Error())
		return g.fail(p, gp.ErrRegisterCDKey, "")
	}
	p.s.Log.Info("gp cd key registered", "profile_id", pid, "game_id", gameID)
	g.send(p, `\rc\1`+gp.ID(gp.Value(m, "id")))
	return service.Keep, nil
}

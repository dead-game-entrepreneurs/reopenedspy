package server

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/fesl"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/gstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/natneg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/peerchat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/utmaster"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// The adapters below fit the shared accounts service and storage to each
// consuming service's own interface (docs/architecture.md#services).

// gstatsAccounts is gstats.Accounts over the accounts service.
type gstatsAccounts struct{ a *accounts.Service }

func gstatsProfile(u storage.User, p storage.Profile) gstats.Profile {
	return gstats.Profile{ID: int(p.ID), UserID: int(u.ID), Nick: p.Nick}
}

func gstatsErr(err error) error {
	switch {
	case errors.Is(err, accounts.ErrInvalidCredentials):
		return gstats.ErrBadCredentials
	case errors.Is(err, accounts.ErrNoSuchUser), errors.Is(err, storage.ErrNotFound):
		return gstats.ErrNoSuchProfile
	}
	return err
}

func (g gstatsAccounts) Profile(ctx context.Context, id int) (gstats.Profile, error) {
	u, p, err := g.a.ProfileWithUser(ctx, int64(id))
	if err != nil {
		return gstats.Profile{}, gstatsErr(err)
	}
	return gstatsProfile(u, p), nil
}

func (g gstatsAccounts) AuthProfile(ctx context.Context, id int, challenge, response string) (gstats.Profile, error) {
	u, p, err := g.a.PersistProfileAuthChallenge(ctx, int64(id), challenge, response)
	if err != nil {
		return gstats.Profile{}, gstatsErr(err)
	}
	return gstatsProfile(u, p), nil
}

func (g gstatsAccounts) AuthToken(ctx context.Context, token, challenge, response string) (gstats.Profile, error) {
	u, p, err := g.a.PersistPreAuthChallenge(ctx, token, challenge, response)
	if err != nil {
		return gstats.Profile{}, gstatsErr(err)
	}
	return gstatsProfile(u, p), nil
}

// UserProfile finds the user's profile named nick, creating it in namespace 0
// (upstream CdKeyRepository.LookupProfileFromCDKey).
func (g gstatsAccounts) UserProfile(ctx context.Context, userID int, nick string) (gstats.Profile, error) {
	u, err := g.a.User(ctx, int64(userID))
	if err != nil {
		return gstats.Profile{}, gstatsErr(err)
	}
	profiles, err := g.a.ProfilesOfUser(ctx, u.ID, -1)
	if err != nil {
		return gstats.Profile{}, err
	}
	for _, p := range profiles {
		if p.Nick == nick {
			return gstatsProfile(u, p), nil
		}
	}
	p, err := g.a.NewProfile(ctx, u.ID, nick, "", 0)
	if err != nil {
		return gstats.Profile{}, gstatsErr(err)
	}
	return gstatsProfile(u, p), nil
}

// peerchatAccounts is peerchat.Accounts over the accounts service.
type peerchatAccounts struct{ a *accounts.Service }

func peerchatProfile(u storage.User, p storage.Profile) peerchat.Profile {
	return peerchat.Profile{UserID: int(u.ID), ProfileID: int(p.ID), NamespaceID: p.NamespaceID, Nick: p.Nick,
		Uniquenick: p.Uniquenick}
}

func (c peerchatAccounts) LoginUniquenick(ctx context.Context, uniquenick string, ns, partner int, password string) (peerchat.Profile, error) {
	u, p, err := c.a.AuthUniquenick(ctx, uniquenick, ns, partner, password)
	if err != nil {
		return peerchat.Profile{}, err
	}
	return peerchatProfile(u, p), nil
}

func (c peerchatAccounts) LoginEmail(ctx context.Context, email, nick string, ns int, password string) (peerchat.Profile, error) {
	u, p, err := c.a.AuthNickEmail(ctx, accounts.NickEmail{Nick: nick, Email: email, NamespaceID: ns}, password)
	if err != nil {
		return peerchat.Profile{}, err
	}
	return peerchatProfile(u, p), nil
}

func (c peerchatAccounts) LoginPreAuth(ctx context.Context, token, challenge string) (peerchat.Profile, error) {
	u, p, _, err := c.a.TestPreAuth(ctx, token, challenge, "peerchat")
	if err != nil {
		return peerchat.Profile{}, err
	}
	return peerchatProfile(u, p), nil
}

func (c peerchatAccounts) RegisterUniquenick(ctx context.Context, profileID, ns int, uniquenick string) error {
	p, err := c.a.Profile(ctx, int64(profileID))
	if err != nil {
		return err
	}
	p.Uniquenick, p.NamespaceID = uniquenick, ns
	return c.a.UpdateProfile(ctx, p)
}

// feslAccounts is fesl.Accounts over the accounts service.
type feslAccounts struct{ a *accounts.Service }

func feslErr(err error) error {
	pairs := []struct{ from, to error }{
		{accounts.ErrNoSuchUser, fesl.ErrNoSuchUser},
		{storage.ErrNotFound, fesl.ErrNoSuchUser},
		{accounts.ErrInvalidCredentials, fesl.ErrInvalidCredentials},
		{accounts.ErrUserExists, fesl.ErrUserExists},
		{accounts.ErrNickInvalid, fesl.ErrNickInvalid},
		{accounts.ErrNickInUse, fesl.ErrNickInUse},
		{accounts.ErrUniquenickInvalid, fesl.ErrUniqueNickInvalid},
		{accounts.ErrUniquenickInUse, fesl.ErrUniqueNickInUse},
		{accounts.ErrEmailInvalid, fesl.ErrEmailInvalid},
		{accounts.ErrCannotDeleteLastProfile, fesl.ErrCannotDeleteProfile},
		{storage.ErrConflict, fesl.ErrEmailInUse},
	}
	for _, p := range pairs {
		if errors.Is(err, p.from) {
			return errors.Join(p.to, err)
		}
	}
	return err
}

func feslProfile(p storage.Profile) fesl.Profile {
	out := fesl.Profile{ID: p.ID, UserID: p.UserID, Nick: p.Nick, UniqueNick: p.Uniquenick, NamespaceID: p.NamespaceID,
		CountryCode: p.CountryCode, ZipCode: p.Zipcode, Sex: p.Sex}
	if p.Birthday.Valid() {
		out.BirthDay, out.BirthMonth, out.BirthYear = p.Birthday.Day, p.Birthday.Month, p.Birthday.Year
	}
	return out
}

func (f feslAccounts) Login(ctx context.Context, req fesl.LoginRequest) (fesl.Login, error) {
	var u storage.User
	var p storage.Profile
	var err error
	if req.UniqueNick != "" {
		u, p, err = f.a.AuthUniquenick(ctx, req.UniqueNick, req.NamespaceID, req.PartnerCode, req.Password)
	} else {
		u, err = f.a.AuthUser(ctx, accounts.UserLookup{Email: req.Email, PartnerCode: req.PartnerCode}, req.Password)
		if err == nil {
			var profiles []storage.Profile
			if profiles, err = f.a.ProfilesOfUser(ctx, u.ID, req.NamespaceID); err == nil && len(profiles) > 0 {
				p = profiles[0]
			}
		}
	}
	if err != nil {
		return fesl.Login{}, feslErr(err)
	}
	s := f.a.NewSession(u.ID, p.ID, req.App, 0)
	return fesl.Login{User: fesl.User{ID: u.ID, Email: u.Email}, Profile: feslProfile(p), SessionKey: s.Key}, nil
}

func (f feslAccounts) Register(ctx context.Context, r fesl.Registration) (fesl.User, fesl.Profile, error) {
	u, p, err := f.a.Register(ctx, accounts.Registration{Email: r.Email, Password: r.Password, PartnerCode: r.PartnerCode,
		Nick: r.Profile.Nick, Uniquenick: r.Profile.UniqueNick, NamespaceID: r.Profile.NamespaceID})
	if err != nil {
		return fesl.User{}, fesl.Profile{}, feslErr(err)
	}
	if r.Profile.CountryCode != "" || r.Profile.BirthYear != 0 || r.Profile.ZipCode != 0 {
		p.CountryCode, p.Zipcode, p.Sex = r.Profile.CountryCode, r.Profile.ZipCode, r.Profile.Sex
		if r.Profile.BirthYear != 0 {
			p.Birthday = storage.Date{Day: r.Profile.BirthDay, Month: r.Profile.BirthMonth, Year: r.Profile.BirthYear}
		}
		if err := f.a.UpdateProfile(ctx, p); err != nil {
			return fesl.User{}, fesl.Profile{}, feslErr(err)
		}
	}
	return fesl.User{ID: u.ID, Email: u.Email}, feslProfile(p), nil
}

func (f feslAccounts) Profiles(ctx context.Context, userID int64, partnerCode, ns int) ([]fesl.Profile, error) {
	u, err := f.a.User(ctx, userID)
	if err != nil {
		return nil, feslErr(err)
	}
	if partnerCode != storage.AnyPartner && u.PartnerCode != partnerCode {
		return nil, nil
	}
	profiles, err := f.a.ProfilesOfUser(ctx, userID, ns)
	if err != nil {
		return nil, feslErr(err)
	}
	out := make([]fesl.Profile, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, feslProfile(p))
	}
	return out, nil
}

func (f feslAccounts) CreateProfile(ctx context.Context, userID int64, ns int, nick, uniqueNick string) (fesl.Profile, error) {
	if userID == 0 {
		return fesl.Profile{}, fesl.ErrNoSuchUser
	}
	p, err := f.a.NewProfile(ctx, userID, nick, uniqueNick, ns)
	if err != nil {
		return fesl.Profile{}, feslErr(err)
	}
	return feslProfile(p), nil
}

func (f feslAccounts) DeleteProfile(ctx context.Context, profileID int64) error {
	return feslErr(f.a.DeleteProfile(ctx, profileID))
}

func (f feslAccounts) UpdateEmail(ctx context.Context, userID int64, email string) error {
	u, err := f.a.User(ctx, userID)
	if err != nil {
		return feslErr(err)
	}
	u.Email = email
	return feslErr(f.a.UpdateUser(ctx, u, ""))
}

func (f feslAccounts) UpdateCountry(ctx context.Context, profileID int64, cc string) error {
	p, err := f.a.Profile(ctx, profileID)
	if err != nil {
		return feslErr(err)
	}
	p.CountryCode = cc
	return feslErr(f.a.UpdateProfile(ctx, p))
}

func (f feslAccounts) AuthTicket(ctx context.Context, profileID int64) (string, string, error) {
	t, c, err := f.a.GenAuthTicket(ctx, profileID, 0)
	return t, c, feslErr(err)
}

// gpCDKeys is gp.CDKeys over the cdkeys storage domain.
type gpCDKeys struct{ s storage.CDKeys }

func (g gpCDKeys) AssociateCDKey(ctx context.Context, gameID int, profileID int64, key string) error {
	err := g.s.AssociateCDKey(ctx, gameID, key, int(profileID))
	switch {
	case errors.Is(err, storage.ErrBadCDKey):
		return gp.ErrCDKeyInvalid
	case errors.Is(err, storage.ErrCDKeyAlreadySet):
		return gp.ErrCDKeyAlreadySet
	case errors.Is(err, storage.ErrConflict):
		return gp.ErrCDKeyTaken
	}
	return err
}

// utPublisher mirrors UT master servers into the QR registry so GameSpy
// server browsing lists them, as upstream's shared Redis did. Lock order is
// utmaster then master; the master runtime never calls into utmaster.
type utPublisher struct {
	master *service.Runtime
	reg    *registry.Registry
	cat    *catalog.Catalog
}

func (u utPublisher) key(l utmaster.Listing) string { return "utms:" + l.Key }

func (u utPublisher) ServerUpdated(l utmaster.Listing, created bool) {
	game, ok := u.cat.ByID(l.GameID)
	if !ok {
		return
	}
	u.master.Mu.Lock()
	defer u.master.Mu.Unlock()
	srv := u.reg.Get(u.key(l))
	kind := registry.UpdateServer
	if srv == nil || srv.Deleted {
		kind = registry.NewServer
		id := u.reg.ServerID(l.Addr)
		srv = u.reg.Ensure(u.key(l))
		srv.ID = id
	}
	srv.Game, srv.Addr, srv.From, srv.Deleted = game, l.Addr, l.Addr, false
	srv.Keys = maps.Clone(l.Keys)
	srv.Keys["gamename"] = strings.ToLower(game.Name)
	srv.AllowUnsolicitedUDP = true
	srv.LastHeartbeat = u.master.Now()
	u.reg.SetAddr(l.Addr, srv.Key)
	u.reg.Publish(kind, srv)
}

func (u utPublisher) ServerRemoved(l utmaster.Listing) {
	u.master.Mu.Lock()
	defer u.master.Mu.Unlock()
	if srv := u.reg.Get(u.key(l)); srv != nil && !srv.Deleted {
		srv.Deleted = true
		u.reg.Publish(registry.DeleteServer, srv)
	}
}

// mkProofs checks Mortal Kombat's report proofs (Armageddon aut_0, Deception
// auth_0) with the same check as gstats' \authp\ by profile ID
// (docs/games/mkarmps2/README.md#proofs).
type mkProofs struct{ a *accounts.Service }

func (m mkProofs) CheckProof(ctx context.Context, profileID int64, challenge, proof string) (bool, error) {
	_, _, err := m.a.PersistProfileAuthChallenge(ctx, profileID, challenge, proof)
	if errors.Is(err, accounts.ErrInvalidCredentials) || errors.Is(err, accounts.ErrNoSuchUser) || errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// snapshotProcessors hands each completed snapshot to every processor.
type snapshotProcessors []gstats.SnapshotProcessor

func (ps snapshotProcessors) SnapshotCompleted(ctx context.Context, s storage.GameSnapshot) {
	for _, p := range ps {
		p.SnapshotCompleted(ctx, s)
	}
}

// matchReports tells NAT negotiation that a snapshot's sender played a game,
// so its direct introductions worked (natneg.Service.MatchReported). Stats
// rules may say a snapshot is no match (a profile update sent at sign-in).
type matchReports struct {
	nn      *natneg.Service
	catalog *catalog.Catalog
	stats   *snapstats.Processor // nil: every snapshot counts
}

func (m matchReports) SnapshotCompleted(_ context.Context, s storage.GameSnapshot) {
	g, ok := m.catalog.ByID(s.GameID)
	addr, err := netip.ParseAddrPort(s.IP)
	if !ok || err != nil || (m.stats != nil && !m.stats.IsMatch(s)) {
		return
	}
	m.nn.MatchReported(addr.Addr(), g.Name)
}

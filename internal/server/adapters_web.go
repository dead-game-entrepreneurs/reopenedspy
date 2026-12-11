package server

import (
	"context"
	"errors"
	"strconv"
	"time"

	bfstats "github.com/dead-game-entrepreneurs/reopenedspy/internal/games/bf2142/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/auth"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gsa"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// webAccounts fits the accounts service to the web services' interfaces:
// auth.Accounts, the SAKE/stella/GSA session lookup, gsa.Passwords and
// stats.Profiles.
type webAccounts struct{ a *accounts.Service }

func authErr(err error) error {
	switch {
	case errors.Is(err, accounts.ErrInvalidCredentials):
		return errors.Join(auth.ErrBadPassword, err)
	case errors.Is(err, accounts.ErrNoSuchUser), errors.Is(err, storage.ErrNotFound):
		return errors.Join(auth.ErrNoSuchUser, err)
	}
	return err
}

func (w webAccounts) login(u storage.User, p storage.Profile, expires time.Time) auth.Login {
	return auth.Login{ProfileID: p.ID, UserID: u.ID, PartnerCode: u.PartnerCode, NamespaceID: p.NamespaceID,
		Nick: p.Nick, UniqueNick: p.Uniquenick, ExpiresAt: expires}
}

func (w webAccounts) LoginNick(ctx context.Context, nick, email string, ns, partner int, password string) (auth.Login, error) {
	u, p, err := w.a.AuthNickEmail(ctx, accounts.NickEmail{Nick: nick, Email: email, PartnerCode: partner, NamespaceID: ns}, password)
	if err != nil {
		return auth.Login{}, authErr(err)
	}
	s := w.a.NewSession(u.ID, p.ID, "auth", 0)
	return w.login(u, p, s.ExpiresAt), nil
}

func (w webAccounts) LoginUniqueNick(ctx context.Context, uniquenick string, ns, partner int, password string) (auth.Login, error) {
	u, p, err := w.a.AuthUniquenick(ctx, uniquenick, ns, partner, password)
	if err != nil {
		return auth.Login{}, authErr(err)
	}
	s := w.a.NewSession(u.ID, p.ID, "auth", 0)
	return w.login(u, p, s.ExpiresAt), nil
}

func (w webAccounts) LoginAuthToken(ctx context.Context, token, challenge string) (auth.Login, error) {
	u, p, s, err := w.a.TestPreAuth(ctx, token, challenge, "auth")
	if err != nil {
		return auth.Login{}, authErr(err)
	}
	return w.login(u, p, s.ExpiresAt), nil
}

func (w webAccounts) IssueAuthToken(ctx context.Context, profileID int64, expiresIn time.Duration) (string, string, error) {
	t, c, err := w.a.GenAuthTicket(ctx, profileID, expiresIn)
	return t, c, authErr(err)
}

// SessionProfile resolves a live session key (GP's login ticket).
func (w webAccounts) SessionProfile(_ context.Context, key string) (int64, int64, bool, error) {
	s, ok := w.a.SessionByKey(key)
	if !ok {
		return 0, 0, false, nil
	}
	return s.ProfileID, s.UserID, true, nil
}

func (w webAccounts) CheckProfilePassword(ctx context.Context, profileID int64, password string) (bool, error) {
	_, _, err := w.a.AuthProfile(ctx, profileID, password)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, accounts.ErrInvalidCredentials), errors.Is(err, accounts.ErrNoSuchUser),
		errors.Is(err, storage.ErrNotFound):
		return false, nil
	}
	return false, err
}

func statsProfile(p storage.Profile) bfstats.Profile {
	return bfstats.Profile{ID: p.ID, UserID: p.UserID, UniqueNick: p.Uniquenick, CountryCode: p.CountryCode}
}

func (w webAccounts) ProfileByID(ctx context.Context, id int64) (bfstats.Profile, bool, error) {
	p, err := w.a.Profile(ctx, id)
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, accounts.ErrNoSuchUser) {
		return bfstats.Profile{}, false, nil
	}
	if err != nil {
		return bfstats.Profile{}, false, err
	}
	return statsProfile(p), true, nil
}

func (w webAccounts) SearchProfiles(ctx context.Context, sub string, ns, partner, limit int) ([]bfstats.Profile, error) {
	ps, err := w.a.FindProfiles(ctx, storage.ProfileQuery{SearchUniquenicks: true, UniquenickContains: sub,
		NamespaceIDs: []int{ns}, PartnerCode: partner, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]bfstats.Profile, 0, len(ps))
	for _, p := range ps {
		out = append(out, statsProfile(p))
	}
	return out, nil
}

// chatClubs stores a GameSpy Arcade chat club as peerchat channel settings
// (upstream gsa-motd-web wrote the same chanprops and usermode rows).
type chatClubs struct{ s storage.Peerchat }

func (c chatClubs) SaveChatClub(ctx context.Context, club gsa.ChatClub) error {
	_, err := c.s.SetPeerchatChanprops(ctx, storage.PeerchatChanprops{
		ChannelMask: club.Channel, Password: club.Password, Topic: club.Topic, GroupName: "chatclub",
		Comment: "User created chatclub", ModeFlags: 67, SetByNick: "gsa-motd-web",
	})
	if err != nil {
		return err
	}
	_, err = c.s.CreatePeerchatUsermode(ctx, storage.PeerchatUsermode{
		ChannelMask: club.Channel, ProfileID: int(club.OwnerProfileID), ModeFlags: 16, SetByNick: "gsa-motd-web",
		Comment: "chatclub owner",
	})
	return err
}

// snapshotSource lists completed gstats snapshots for a stats processor.
type snapshotSource struct{ s storage.Persist }

func (s snapshotSource) PendingSnapshots(ctx context.Context, gameID, limit int) ([]bfstats.Snapshot, error) {
	unprocessed := false
	// Read a wider window: incomplete snapshots are skipped, not counted.
	all, err := s.s.GameSnapshots(ctx, storage.GameSnapshotFilter{GameID: &gameID, Processed: &unprocessed, Limit: limit * 4})
	if err != nil {
		return nil, err
	}
	var out []bfstats.Snapshot
	for _, g := range all {
		if len(g.Updates) == 0 || !g.Updates[len(g.Updates)-1].Completed {
			continue
		}
		snap := bfstats.Snapshot{ID: strconv.FormatInt(g.ID, 10), GameID: g.GameID, ProfileID: int64(g.ProfileID)}
		for _, u := range g.Updates {
			snap.Updates = append(snap.Updates, bfstats.SnapshotUpdate{Complete: u.Completed, Data: u.Data})
		}
		out = append(out, snap)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (s snapshotSource) MarkSnapshotProcessed(ctx context.Context, id string) error {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return err
	}
	return s.s.SetGameSnapshotProcessed(ctx, n, true)
}

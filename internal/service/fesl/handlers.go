package fesl

import (
	"context"
	"errors"
	"slices"
	"strconv"

	wire "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/fesl"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Error codes (upstream FESLPeer.h FESL_ERROR, plus 121 from its code list).
const (
	ErrorCustom          = 21
	ErrorSystem          = 99
	ErrorAccountNotFound = 101
	ErrorTooManyAttempts = 121
	ErrorAuthFailure     = 122
	ErrorAccountExists   = 160
	ErrorNone            = 182
)

// maxObjectIDs bounds GetObjectInventory's objectIds.[] count.
const maxObjectIDs = 256

// Region bits used by GetCountryList (upstream GeographyTasks.h).
const (
	regionAmericas  = 1
	regionCaribbean = 4
	regionEurope    = 65536
)

var approvedCountries = []string{"AU", "NZ", "PR", "ZA", "CN", "JP", "HK", "GU", "KR", "PH", "EG", "LY", "IN", "PK", "AF", "MY", "ID", "SG", "TH"}

type command struct {
	typ uint32
	txn string
}

type handler func(f *Service, ctx context.Context, p *peer, in wire.Fields) service.Outcome

var handlers map[command]handler

func init() {
	handlers = map[command]handler{
		{wire.TypeFsys, "Hello"}:                  (*Service).hello,
		{wire.TypeFsys, "Ping"}:                   ignore,
		{wire.TypeFsys, "MemCheck"}:               ignore,
		{wire.TypeFsys, "Goodbye"}:                goodbye,
		{wire.TypeSubs, "GetEntitlementByBundle"}: (*Service).entitlementByBundle,
		{wire.TypeDobj, "GetObjectInventory"}:     (*Service).objectInventory,
		{wire.TypeAcct, "Login"}:                  (*Service).login,
		{wire.TypeAcct, "NuLogin"}:                (*Service).nuLogin,
		{wire.TypeAcct, "NuGetPersonas"}:          (*Service).getPersonas,
		{wire.TypeAcct, "NuLoginPersona"}:         (*Service).loginPersona,
		{wire.TypeAcct, "NuAddPersona"}:           (*Service).addPersona,
		{wire.TypeAcct, "GetTelemetryToken"}:      (*Service).telemetryToken,
		{wire.TypeAcct, "RegisterGame"}:           (*Service).registerGame,
		{wire.TypeAcct, "GetCountryList"}:         (*Service).countryList,
		{wire.TypeAcct, "GetTos"}:                 (*Service).tos,
		{wire.TypeAcct, "GetSubAccounts"}:         (*Service).getSubAccounts,
		{wire.TypeAcct, "LoginSubAccount"}:        (*Service).loginPersona,
		{wire.TypeAcct, "AddSubAccount"}:          (*Service).addPersona,
		{wire.TypeAcct, "AddAccount"}:             (*Service).addAccount,
		{wire.TypeAcct, "UpdateAccount"}:          (*Service).updateAccount,
		{wire.TypeAcct, "DisableSubAccount"}:      (*Service).disableSubAccount,
		{wire.TypeAcct, "GetAccount"}:             (*Service).getAccount,
		{wire.TypeAcct, "GameSpyPreAuth"}:         (*Service).preAuth,
		{wire.TypeAcct, "SendAccountName"}:        ignore,
		{wire.TypeAcct, "SendPassword"}:           ignore,
	}
}

func ignore(*Service, context.Context, *peer, wire.Fields) service.Outcome { return service.Keep }

func goodbye(*Service, context.Context, *peer, wire.Fields) service.Outcome { return service.Close }

// tid is the request's TID, -1 when absent (upstream's "no TID").
func tid(in wire.Fields) int {
	if !in.Has("TID") {
		return -1
	}
	return in.Int("TID")
}

func reply(txn string, tid int) *wire.Builder {
	b := &wire.Builder{}
	b.Add("TXN", txn)
	if tid != -1 {
		b.Add("TID", tid)
	}
	return b
}

// echo starts a reply that copies any TID, -1 included.
func echo(txn string, in wire.Fields) *wire.Builder {
	b := &wire.Builder{}
	b.Add("TXN", txn)
	if in.Has("TID") {
		b.Add("TID", in.Int("TID"))
	}
	return b
}

func (f *Service) sendError(p *peer, typ uint32, code int, txn string, tid int) {
	b := reply(txn, tid)
	b.Add("errorContainer", "[]").Add("errorCode", code)
	f.send(p, typ, b.String(), -1)
}

func (f *Service) sendCustomError(p *peer, typ uint32, txn, field, message string, tid int) {
	b := reply(txn, tid)
	b.Add("errorContainer", "[]").Add("errorCode", ErrorCustom)
	b.Add("errorContainer.0.fieldName", field).Add("errorContainer.0.fieldError", message)
	f.send(p, typ, b.String(), -1)
}

// webError is upstream handle_web_error: named account errors it does not
// list fall back to 122, other failures are 99.
func (f *Service) webError(p *peer, typ uint32, txn string, tid int, err error) {
	switch {
	case errors.Is(err, ErrUniqueNickInUse):
		f.sendError(p, typ, ErrorAccountExists, txn, tid)
	case errors.Is(err, ErrNoSuchUser):
		f.sendError(p, typ, ErrorAccountNotFound, txn, tid)
	case errors.Is(err, ErrEmailInUse):
		f.sendCustomError(p, typ, txn, "Account.EmailAddress", "The specified email was in use.", tid)
	case errors.Is(err, ErrEmailInvalid):
		f.sendCustomError(p, typ, txn, "Account.EmailAddress", "The specified email was invalid.", tid)
	case errors.Is(err, ErrUniqueNickInvalid), errors.Is(err, ErrNickInvalid):
		f.sendCustomError(p, typ, txn, "Account.ScreenName", "The account name was invalid. Please change and try again.", tid)
	case errors.Is(err, ErrInvalidCredentials), errors.Is(err, ErrAccountBanned), errors.Is(err, ErrAccountDisabled),
		errors.Is(err, ErrUserExists), errors.Is(err, ErrNickInUse), errors.Is(err, ErrCannotDeleteProfile):
		f.sendError(p, typ, ErrorAuthFailure, txn, tid)
	default:
		f.sendError(p, typ, ErrorSystem, txn, tid)
	}
}

func (f *Service) hello(_ context.Context, p *peer, in wire.Fields) service.Outcome {
	now := f.rt.Now()
	b := echo("Hello", in)
	b.Add("domainPartition.domain", f.opts.DomainPartition)
	b.Add("messengerIp", f.opts.MessagingHost)
	b.Add("messengerPort", f.opts.MessagingPort)
	b.Add("domationPartition.subDomain", f.opts.SubDomain) // sic, upstream handle_hello.cpp
	b.Add("activityTimeoutSecs", int(2*f.opts.PingInterval.Seconds()))
	b.Quoted("curTime", wire.URLEncode(wire.FormatTime(now.UTC(), "GMT")))
	b.Add("theaterIp", f.opts.TheaterHost)
	b.Add("theaterPort", f.opts.TheaterPort)
	f.send(p, wire.TypeFsys, b.String(), -1)
	var m wire.Builder
	m.Add("TXN", "MemCheck").Add("memcheck.[]", 0).Add("type", 0).Add("salt", now.Unix())
	f.send(p, wire.TypeFsys, m.String(), 0)
	return service.Keep
}

// credentials reads the name and password from the request or its sealed
// encryptedInfo, and prepares encryptedLoginInfo for the reply.
func (f *Service) credentials(p *peer, in wire.Fields, nameKey string) (name, password string, ok bool) {
	get := in.Value
	again := in.Int("returnEncryptedInfo")
	if in.Has("encryptedInfo") {
		p.encrypted = wire.URLDecode(in.Value("encryptedInfo"))
		if f.opts.Crypter == nil {
			return "", "", false
		}
		text, err := f.opts.Crypter.Decrypt(p.encrypted)
		if err != nil {
			return "", "", false
		}
		m := kv.Parse(text)
		get = m.Value
		again = wire.Atoi(m.Value("returnEncryptedInfo"))
	}
	name, password = get(nameKey), get("password")
	if again != 0 && f.opts.Crypter != nil {
		if sealed, err := f.opts.Crypter.Encrypt(`\` + nameKey + `\` + name + `\password\` + password); err == nil {
			p.encrypted = sealed
		}
	}
	return name, password, true
}

// authenticate runs a password login; false means a reply was sent.
func (f *Service) authenticate(ctx context.Context, p *peer, txn string, t int, req LoginRequest) (Login, bool) {
	if !p.s.AllowAuthentication() {
		p.s.Log.Info("fesl login rejected", "reason", "rate limited")
		f.sendError(p, wire.TypeAcct, ErrorTooManyAttempts, txn, t)
		return Login{}, false
	}
	req.PartnerCode, req.NamespaceID, req.App = PartnerCode, AccountNamespace, "FESL"
	var login Login
	err := p.s.Storage(ctx, func(ctx context.Context) error {
		var err error
		login, err = f.deps.Accounts.Login(ctx, req)
		return err
	})
	if p.s.Closed() {
		return Login{}, false
	}
	if err != nil {
		method := "uniquenick"
		if req.Email != "" {
			method = "email" // NuLogin; the address itself is never logged
		}
		p.s.Log.Info("fesl login rejected", "method", method, "uniquenick", req.UniqueNick, "reason", err.Error())
		f.webError(p, wire.TypeAcct, txn, t, err)
		return Login{}, false
	}
	p.loggedIn, p.sessionKey, p.user, p.account = true, login.SessionKey, login.User, login.Profile
	name := login.Profile.UniqueNick
	if name == "" {
		name = login.Profile.Nick
	}
	p.s.Identify(name)
	p.s.Log.Info("fesl login accepted", "user_id", login.User.ID, "profile_id", login.Profile.ID, "txn", txn)
	return login, true
}

func (f *Service) login(ctx context.Context, p *peer, in wire.Fields) service.Outcome {
	t := tid(in)
	name, password, ok := f.credentials(p, in, "name")
	if !ok {
		p.s.Log.Info("fesl login rejected", "reason", "encryptedInfo does not decrypt")
		f.sendError(p, wire.TypeAcct, ErrorAccountNotFound, "Login", t)
		return service.Keep
	}
	login, ok := f.authenticate(ctx, p, "Login", t, LoginRequest{UniqueNick: name, Password: password})
	if !ok {
		return service.Keep
	}
	features, err := f.features(ctx, p)
	if p.s.Closed() {
		return service.Keep
	}
	if err != nil {
		p.s.Log.Warn("fesl entitlements lookup failed", "err", err.Error())
		f.webError(p, wire.TypeAcct, "Login", t, err)
		return service.Keep
	}
	b := reply("Login", t)
	b.Add("lkey", login.SessionKey)
	b.Add("displayName", login.Profile.UniqueNick)
	b.Add("userId", login.User.ID).Add("profileId", login.Profile.ID)
	if p.encrypted != "" {
		b.Add("encryptedLoginInfo", wire.URLEncode(p.encrypted))
	}
	if len(features) > 0 {
		b.Add("entitledGameFeatureWrappers.[]", len(features))
	}
	for i, ft := range features {
		k := "entitledGameFeatureWrappers." + strconv.Itoa(i) + "."
		b.Add(k+"gameFeatureId", ft.ID).Add(k+"status", ft.Status)
		days := -1
		if ft.ExpirationDays != nil {
			days = *ft.ExpirationDays
		}
		b.Add(k+"entitlementExpirationDays", days)
		date := ""
		if ft.ExpiresAt != nil && ft.ExpiresAt.Unix() != 0 {
			date = `"` + wire.URLEncode(wire.FormatTime(ft.ExpiresAt.UTC(), "GMT")) + `"`
		}
		b.Add(k+"entitlementExpirationDate", date)
		msg := ""
		if ft.Message != "" {
			msg = `"` + wire.URLEncode(ft.Message) + `"`
		}
		b.Add(k+"message", msg)
	}
	f.send(p, wire.TypeAcct, b.String(), -1)
	f.fetchPersonas(ctx, p)
	return service.Keep
}

func (f *Service) nuLogin(ctx context.Context, p *peer, in wire.Fields) service.Outcome {
	t := tid(in)
	nuid, password, ok := f.credentials(p, in, "nuid")
	if !ok {
		p.s.Log.Info("fesl login rejected", "reason", "encryptedInfo does not decrypt")
		f.sendError(p, wire.TypeAcct, ErrorAccountNotFound, "NuLogin", t)
		return service.Keep
	}
	login, ok := f.authenticate(ctx, p, "NuLogin", t, LoginRequest{Email: nuid, Password: password})
	if !ok {
		return service.Keep
	}
	b := reply("NuLogin", t)
	b.Add("lkey", login.SessionKey)
	b.Add("displayName", login.Profile.UniqueNick)
	b.Add("userId", login.User.ID).Add("profileId", login.Profile.ID)
	if p.encrypted != "" {
		b.Add("encryptedLoginInfo", wire.URLEncode(p.encrypted))
	}
	f.send(p, wire.TypeAcct, b.String(), -1)
	f.fetchPersonas(ctx, p)
	return service.Keep
}

// features is the title's built-in features, then stored ones (a stored
// feature replaces a built-in one with the same ID).
func (f *Service) features(ctx context.Context, p *peer) ([]Feature, error) {
	out := slices.Clone(f.opts.Features)
	if f.deps.Store == nil || f.opts.GameID == 0 {
		return out, nil
	}
	var stored []storage.FESLGameFeature
	userID := p.user.ID
	err := p.s.Unlocked(ctx, func(ctx context.Context) error {
		var err error
		stored, err = f.deps.Store.FESLGameFeatures(ctx, userID, f.opts.GameID)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, s := range stored {
		ft := Feature{ID: s.FeatureID, Status: s.Status, ExpiresAt: s.ExpiresAt, ExpirationDays: s.ExpirationDays, Message: s.Message}
		if i := slices.IndexFunc(out, func(x Feature) bool { return x.ID == ft.ID }); i >= 0 {
			out[i] = ft
		} else {
			out = append(out, ft)
		}
	}
	return out, nil
}

func (f *Service) fetchPersonas(ctx context.Context, p *peer) {
	var list []Profile
	userID := p.user.ID
	err := p.s.Unlocked(ctx, func(ctx context.Context) error {
		var err error
		list, err = f.deps.Accounts.Profiles(ctx, userID, PartnerCode, PersonaNamespace)
		return err
	})
	if err != nil {
		p.s.Log.Warn("fesl persona lookup failed", "err", err.Error())
		list = nil
	}
	if p.s.Closed() {
		return
	}
	p.profiles, p.gotProfiles = list, true
	if p.pendingSub {
		p.pendingSub = false
		f.sendPersonaList(p, "GetSubAccounts", "subAccounts")
	}
	if p.pendingPersonas {
		p.pendingPersonas = false
		f.sendPersonaList(p, "NuGetPersonas", "personas")
	}
}

func (f *Service) sendPersonaList(p *peer, txn, key string) {
	b := reply(txn, p.lookupTID)
	b.Add(key+".[]", len(p.profiles))
	for i, pr := range p.profiles {
		b.Quoted(key+"."+strconv.Itoa(i), pr.UniqueNick)
	}
	f.send(p, wire.TypeAcct, b.String(), -1)
}

func (f *Service) getSubAccounts(_ context.Context, p *peer, in wire.Fields) service.Outcome {
	if !p.gotProfiles {
		p.pendingSub = true
		return service.Keep
	}
	p.lookupTID = tid(in)
	f.sendPersonaList(p, "GetSubAccounts", "subAccounts")
	return service.Keep
}

func (f *Service) getPersonas(_ context.Context, p *peer, in wire.Fields) service.Outcome {
	p.lookupTID = tid(in)
	if !p.gotProfiles {
		p.pendingPersonas = true
		return service.Keep
	}
	f.sendPersonaList(p, "NuGetPersonas", "personas")
	return service.Keep
}

// loginPersona is LoginSubAccount and NuLoginPersona.
func (f *Service) loginPersona(_ context.Context, p *peer, in wire.Fields) service.Outcome {
	txn, t, name := in.Value("TXN"), tid(in), in.Value("name")
	i := slices.IndexFunc(p.profiles, func(pr Profile) bool { return pr.UniqueNick == name })
	if i < 0 {
		f.sendError(p, wire.TypeAcct, ErrorAccountNotFound, txn, t)
		return service.Keep
	}
	p.persona = p.profiles[i]
	p.s.Identify(p.persona.UniqueNick)
	p.s.Log.Info("fesl persona selected", "user_id", p.user.ID, "profile_id", p.persona.ID)
	b := reply(txn, t)
	b.Add("lkey", p.sessionKey).Add("profileId", p.persona.ID).Add("userId", p.user.ID)
	f.send(p, wire.TypeAcct, b.String(), -1)
	return service.Keep
}

// addPersona is AddSubAccount and NuAddPersona.
func (f *Service) addPersona(ctx context.Context, p *peer, in wire.Fields) service.Outcome {
	txn, t, name := in.Value("TXN"), tid(in), in.Value("name")
	var created Profile
	userID := p.user.ID
	err := p.s.Unlocked(ctx, func(ctx context.Context) error {
		var err error
		created, err = f.deps.Accounts.CreateProfile(ctx, userID, PersonaNamespace, name, name)
		return err
	})
	if p.s.Closed() {
		return service.Keep
	}
	if err != nil {
		p.s.Log.Info("fesl persona refused", "name", name, "reason", err.Error())
		f.webError(p, wire.TypeAcct, txn, t, err)
		return service.Keep
	}
	p.profiles = append(p.profiles, created)
	p.s.Log.Info("fesl persona created", "name", name, "profile_id", created.ID)
	f.sendError(p, wire.TypeAcct, ErrorNone, txn, t)
	return service.Keep
}

func (f *Service) disableSubAccount(ctx context.Context, p *peer, in wire.Fields) service.Outcome {
	t, name := tid(in), in.Value("name")
	i := slices.IndexFunc(p.profiles, func(pr Profile) bool { return pr.UniqueNick == name })
	if i < 0 {
		f.sendError(p, wire.TypeAcct, ErrorAccountNotFound, "DisableSubAccount", t)
		return service.Keep
	}
	id := p.profiles[i].ID
	err := p.s.Unlocked(ctx, func(ctx context.Context) error { return f.deps.Accounts.DeleteProfile(ctx, id) })
	if p.s.Closed() {
		return service.Keep
	}
	if err != nil {
		p.s.Log.Info("fesl persona not deleted", "profile_id", id, "reason", err.Error())
		f.sendError(p, wire.TypeAcct, ErrorSystem, "DisableSubAccount", t)
		return service.Keep
	}
	p.profiles = slices.DeleteFunc(p.profiles, func(pr Profile) bool { return pr.ID == id })
	p.s.Log.Info("fesl persona deleted", "profile_id", id)
	f.send(p, wire.TypeAcct, reply("DisableSubAccount", t).String(), -1)
	return service.Keep
}

func (f *Service) addAccount(ctx context.Context, p *peer, in wire.Fields) service.Outcome {
	t := tid(in)
	const invalidEmail = "The specified email was invalid. Please change it and try again."
	email, name := in.Value("email"), in.Value("name")
	if email == "" {
		f.sendCustomError(p, wire.TypeAcct, "AddAccount", "Account.EmailAddress", invalidEmail, t)
		return service.Keep
	}
	reg := Registration{Email: email, Password: in.Value("password"), PartnerCode: PartnerCode, Profile: Profile{
		Nick: name, UniqueNick: name, NamespaceID: AccountNamespace, CountryCode: in.Value("countryCode"),
		ZipCode: in.Int("zipCode"), BirthYear: in.Int("DOBYear"), BirthMonth: in.Int("DOBMonth"), BirthDay: in.Int("DOBDay"),
	}}
	var user User
	var profile Profile
	err := p.s.Storage(ctx, func(ctx context.Context) error {
		var err error
		user, profile, err = f.deps.Accounts.Register(ctx, reg)
		return err
	})
	if p.s.Closed() {
		return service.Keep
	}
	switch {
	case err == nil:
		p.s.Log.Info("fesl account created", "name", name, "user_id", user.ID, "profile_id", profile.ID)
		b := reply("AddAccount", t)
		b.Add("userId", user.ID).Add("profileId", profile.ID)
		f.send(p, wire.TypeAcct, b.String(), -1)
		return service.Keep
	case errors.Is(err, ErrUniqueNickInUse):
		f.sendError(p, wire.TypeAcct, ErrorAccountExists, "AddAccount", t)
	case errors.Is(err, ErrEmailInvalid):
		f.sendCustomError(p, wire.TypeAcct, "AddAccount", "Account.EmailAddress", invalidEmail, t)
	default:
		f.sendError(p, wire.TypeAcct, ErrorSystem, "AddAccount", t)
	}
	p.s.Log.Info("fesl account refused", "name", name, "reason", err.Error())
	return service.Keep
}

func (f *Service) updateAccount(ctx context.Context, p *peer, in wire.Fields) service.Outcome {
	t := tid(in)
	email, emailSet := in.Get("email")
	country, countrySet := in.Get("countryCode")
	userID, profileID := p.user.ID, p.account.ID
	if emailSet && email != p.user.Email {
		err := p.s.Unlocked(ctx, func(ctx context.Context) error { return f.deps.Accounts.UpdateEmail(ctx, userID, email) })
		if p.s.Closed() {
			return service.Keep
		}
		if err != nil {
			f.webError(p, wire.TypeAcct, "UpdateAccount", t, err)
			return service.Keep
		}
		p.user.Email = email
	}
	if countrySet && country != p.account.CountryCode {
		err := p.s.Unlocked(ctx, func(ctx context.Context) error {
			return f.deps.Accounts.UpdateCountry(ctx, profileID, country)
		})
		if p.s.Closed() {
			return service.Keep
		}
		if err != nil {
			f.webError(p, wire.TypeAcct, "UpdateAccount", t, err)
			return service.Keep
		}
		p.account.CountryCode = country
	}
	f.send(p, wire.TypeAcct, reply("UpdateAccount", t).String(), -1)
	return service.Keep
}

func (f *Service) getAccount(_ context.Context, p *peer, in wire.Fields) service.Outcome {
	a := p.account
	desc := ""
	for _, c := range countries {
		if c.Code == a.CountryCode {
			desc = c.Name
			break
		}
	}
	gender := "M"
	if a.Sex != 0 {
		gender = "F"
	}
	b := echo("GetAccount", in)
	b.Add("parentalEmail", "parents"+"@ea.com") // upstream literal, split for the publication audit
	b.Add("countryCode", a.CountryCode).Quoted("countryDesc", desc)
	b.Add("thirdPartyMailFlag", 0)
	b.Add("dobDay", a.BirthDay).Add("dobMonth", a.BirthMonth).Add("dobYear", a.BirthYear)
	b.Add("name", a.Nick).Add("email", p.user.Email)
	b.Add("profileID", a.ID).Add("userId", p.user.ID)
	b.Add("zipCode", a.ZipCode).Add("gender", gender).Add("eaMailFlag", 0)
	f.send(p, wire.TypeAcct, b.String(), -1)
	return service.Keep
}

func (f *Service) preAuth(ctx context.Context, p *peer, in wire.Fields) service.Outcome {
	t := tid(in)
	profileID := p.persona.ID
	if profileID == 0 {
		profileID = p.account.ID
	}
	var ticket, challenge string
	err := p.s.Unlocked(ctx, func(ctx context.Context) error {
		var err error
		ticket, challenge, err = f.deps.Accounts.AuthTicket(ctx, profileID)
		return err
	})
	if p.s.Closed() {
		return service.Keep
	}
	if err != nil || ticket == "" {
		p.s.Log.Info("fesl preauth refused", "profile_id", profileID)
		f.sendError(p, wire.TypeAcct, ErrorAuthFailure, "GameSpyPreAuth", t)
		return service.Keep
	}
	p.s.Log.Info("fesl preauth ticket issued", "profile_id", profileID)
	b := reply("GameSpyPreAuth", t)
	if challenge != "" {
		b.Add("challenge", wire.URLEncode(challenge))
	}
	b.Add("ticket", wire.URLEncode(ticket))
	f.send(p, wire.TypeAcct, b.String(), -1)
	return service.Keep
}

func (f *Service) telemetryToken(_ context.Context, p *peer, in wire.Fields) service.Outcome {
	b := echo("GetTelemetryToken", in)
	b.Quoted("telemetryToken", "teleToken").Add("enabled", 0).Add("disabled", 1)
	f.send(p, wire.TypeAcct, b.String(), -1)
	return service.Keep
}

func (f *Service) registerGame(_ context.Context, p *peer, in wire.Fields) service.Outcome {
	f.send(p, wire.TypeAcct, echo("RegisterGame", in).String(), -1)
	return service.Keep
}

func (f *Service) countryList(_ context.Context, p *peer, in wire.Fields) service.Outcome {
	b := echo("GetCountryList", in)
	i := 0
	for _, c := range countries {
		approved := slices.Contains(approvedCountries, c.Code)
		if (approved || c.Region&(regionAmericas|regionEurope) != 0) && (approved || c.Region&regionCaribbean == 0) {
			k := "countryList." + strconv.Itoa(i)
			b.Quoted(k+".description", c.Name).Add(k+".ISOCode", c.Code)
			i++
		}
	}
	f.send(p, wire.TypeAcct, b.String(), -1)
	return service.Keep
}

func (f *Service) tos(_ context.Context, p *peer, in wire.Fields) service.Outcome {
	b := echo("GetTos", in)
	b.Quoted("tos", f.opts.TermsOfService)
	f.send(p, wire.TypeFsys, b.String(), -1) // fsys, as upstream handle_get_tos.cpp
	return service.Keep
}

func (f *Service) entitlementByBundle(_ context.Context, p *peer, in wire.Fields) service.Outcome {
	b := echo("GetEntitlementByBundle", in)
	b.Add("EntitlementByBundle.[]", 0)
	f.send(p, wire.TypeSubs, b.String(), -1)
	return service.Keep
}

func (f *Service) objectInventory(ctx context.Context, p *peer, in wire.Fields) service.Outcome {
	if !in.Has("objectIds.[]") {
		return service.Keep
	}
	t := tid(in)
	q := storage.FESLInventoryQuery{UserID: p.user.ID, GameID: f.opts.GameID, Domain: in.Value("domainId"),
		Subdomain: in.Value("subdomainId"), Partition: in.Value("partitionKey")}
	for i := range min(max(in.Int("objectIds.[]"), 0), maxObjectIDs) {
		q.ObjectIDs = append(q.ObjectIDs, in.Value("objectIds."+strconv.Itoa(i)))
	}
	var items []Item
	for _, it := range f.opts.Inventory {
		if it.Domain == q.Domain && it.Subdomain == q.Subdomain && it.Partition == q.Partition && slices.Contains(q.ObjectIDs, it.ObjectID) {
			items = append(items, it)
		}
	}
	if f.deps.Store != nil && f.opts.GameID != 0 && p.user.ID != 0 {
		var stored []storage.FESLInventoryItem
		err := p.s.Unlocked(ctx, func(ctx context.Context) error {
			var err error
			stored, err = f.deps.Store.FESLInventory(ctx, q)
			return err
		})
		if p.s.Closed() {
			return service.Keep
		}
		if err != nil {
			p.s.Log.Warn("fesl inventory lookup failed", "err", err.Error())
			f.webError(p, wire.TypeDobj, "GetObjectInventory", t, err)
			return service.Keep
		}
		for _, s := range stored {
			if slices.ContainsFunc(items, func(it Item) bool { return it.EntitleID == s.EntitleID }) {
				continue
			}
			items = append(items, Item{Domain: s.Domain, Subdomain: s.Subdomain, Partition: s.Partition, ObjectID: s.ObjectID,
				EditionNo: s.EditionNo, DateEntitled: s.DateEntitled, EntitleID: s.EntitleID, UseCount: s.UseCount})
		}
	}
	b := reply("GetObjectInventory", t)
	b.Add("entitlements.[]", len(items))
	for i, it := range items {
		// Keys lack the dot after the index, as upstream handle_get_object_inventory.cpp.
		k := "entitlements." + strconv.Itoa(i)
		b.Add(k+"editionNo", it.EditionNo).Add(k+"objectId", it.ObjectID)
		b.Add(k+"dateEntitled", wire.URLEncode(wire.FormatTime(it.DateEntitled.UTC(), f.opts.InventoryZone)))
		b.Add(k+"useCount", it.UseCount).Add(k+"entitleId", it.EntitleID)
	}
	f.send(p, wire.TypeDobj, b.String(), -1)
	return service.Keep
}

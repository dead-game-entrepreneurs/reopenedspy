package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/app"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/bf2142"
	bfstats "github.com/dead-game-entrepreneurs/reopenedspy/internal/games/bf2142/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/blkhwkdnps2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/kombat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/mkarmps2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/mkdeceptionps2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/srow2pc"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/ut2003"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/games/ut2004"
	feslwire "github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/fesl"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/sslv3"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/accounts"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/cdkey"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/fesl"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/gp"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/gstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/natneg"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/peerchat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/qr"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/relay"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/sb"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/search"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/snapstats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/utmaster"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/auth"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/commerce"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/competition"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gamestats"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gsa"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gscert"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/sake"
)

// wiring holds what one service group hands the next.
type wiring struct {
	set      *settings
	accounts *accounts.Service
	master   *service.Runtime
	registry *registry.Registry
	// snapstats is the snapshot stats processor, nil when no game uses it.
	snapstats *snapstats.Processor
	// natneg is the NAT negotiation service, nil when it does not run here.
	natneg *natneg.Service
}

// wire builds the enabled services' runtimes and binds their listeners, in
// the order of docs/architecture.md#runtimes.
func (p *process) wire(ctx context.Context) error {
	cfg := p.o.Config
	w := &wiring{set: &settings{getenv: cfg.Getenv}}
	if err := p.wireAccounts(w); err != nil {
		return err
	}
	p.wireSnapStats(w)
	steps := []struct {
		service string
		fn      func(*wiring) error
	}{
		{app.ServiceQR, p.wireMaster},
		{app.ServiceNatNeg, p.wireNatNeg},
		{app.ServiceGP, p.wirePresence},
		{app.ServiceGStats, p.wireGStats},
		{app.ServiceCDKey, p.wireCDKey},
		{app.ServicePeerchat, p.wireChat},
		{app.ServiceFESL, p.wireFESL},
		{app.ServiceUTMaster, p.wireUTMaster},
		{app.ServiceWeb, p.wireWeb},
	}
	for _, step := range steps {
		if err := step.fn(w); err != nil {
			return fmt.Errorf("%s: %w", step.service, err)
		}
		if w.set.err != nil {
			return w.set.err
		}
	}
	return nil
}

// task adds a background loop.
func (p *process) task(name string, run func(context.Context) error) {
	p.tasks = append(p.tasks, task{name, run})
}

func (p *process) report(rt *service.Runtime, r stats.Reporter) {
	p.reporters = append(p.reporters, reporter{rt, r})
}

func (p *process) serveUDP(rt *service.Runtime, name string, addr netip.Addr, port int, h service.UDPHandler) (*net.UDPConn, error) {
	conn, err := p.listenUDP(rt.Log, name, addr, port)
	if err != nil {
		return nil, err
	}
	p.task(name, func(ctx context.Context) error { return rt.ServeUDP(ctx, conn, name, p.policy.Allowed, h) })
	return conn, nil
}

// wireAccounts creates the process's one accounts service, shared by every
// runtime that signs players in.
func (p *process) wireAccounts(w *wiring) error {
	opts := accounts.Options{SessionTTL: w.set.duration("REOPENEDSPY_SESSION_TTL", 0)}
	if path, ok := w.set.raw("REOPENEDSPY_PREAUTH_KEY_FILE"); ok {
		signer, err := accounts.LoadSigner(path)
		if err != nil {
			return fmt.Errorf("REOPENEDSPY_PREAUTH_KEY_FILE: %w", err)
		}
		opts.Signer = signer
	} else {
		p.o.Log.Warn("pre-auth key generated for this run; tickets will not survive a restart",
			"setting", "REOPENEDSPY_PREAUTH_KEY_FILE")
	}
	if path, ok := w.set.raw("REOPENEDSPY_PASSWORD_KEY_FILE"); ok {
		vault, err := accounts.LoadPasswordVault(path)
		if err != nil {
			return fmt.Errorf("REOPENEDSPY_PASSWORD_KEY_FILE: %w", err)
		}
		opts.Passwords = vault
	} else {
		p.o.Log.Warn("passwords kept as MD5 only; games that prove the password itself to gstats cannot sign in",
			"setting", "REOPENEDSPY_PASSWORD_KEY_FILE")
	}
	a, err := accounts.New(p.o.Store, p.o.Log.With("runtime", "accounts"), opts)
	if err != nil {
		return err
	}
	w.accounts = a
	p.task("accounts", a.Run)
	return w.set.err
}

// wireMaster runs QR and server browsing on one runtime and registry.
func (p *process) wireMaster(w *wiring) error {
	cfg := p.o.Config
	if !cfg.Enabled[app.ServiceQR] && !cfg.Enabled[app.ServiceSB] && !cfg.Enabled[app.ServiceUTMaster] {
		return nil
	}
	rt := p.newRuntime("master")
	reg := registry.New(rt)
	w.master, w.registry = rt, reg
	q := qr.New(rt, reg, qr.Deps{}, qr.Options{
		ExpireScan: w.set.duration("REOPENEDSPY_QR_EXPIRE_SCAN", 0), ExpireIdle: w.set.duration("REOPENEDSPY_QR_EXPIRE_IDLE", 0),
		TTL: w.set.duration("REOPENEDSPY_QR_TTL", 0),
	})
	p.report(rt, q)
	p.task("qr tick", q.Run)
	if cfg.Enabled[app.ServiceQR] {
		if _, err := p.serveUDP(rt, "qr", cfg.BindIP, cfg.PortOf["REOPENEDSPY_QR_PORT"], q.Handle); err != nil {
			return err
		}
		if port := cfg.PortOf["REOPENEDSPY_QR_PROBER_PORT"]; port != 0 {
			// A probe from the master's own address passes address-restricted NATs,
			// so only a second address tells reachable hosts apart (docs/services/qr.md#prober).
			proberIP := w.set.ip("REOPENEDSPY_NATNEG_SECOND_IP", cfg.BindIP)
			proberIP = w.set.ip("REOPENEDSPY_QR_PROBER_IP", proberIP)
			if proberIP == cfg.BindIP || proberIP == cfg.AdvertiseIP || proberIP.IsUnspecified() {
				rt.Log.Warn("qr prober shares the master's address; hosts behind address-restricted NATs are listed as directly reachable and skip NAT negotiation",
					"address", proberIP.String(), "setting", "REOPENEDSPY_QR_PROBER_IP")
			}
			conn, err := p.listenUDP(rt.Log, "qr prober", proberIP, port)
			if err != nil {
				return err
			}
			p.task("qr prober", func(ctx context.Context) error { return q.ServeProber(ctx, conn, p.policy.Allowed) })
		}
	}
	if cfg.Enabled[app.ServiceSB] {
		// Listing for negotiation needs a negotiator: on by default only with natneg here.
		s := sb.New(rt, reg, sb.Deps{Messages: q}, sb.Options{PushKeys: w.set.boolean("REOPENEDSPY_SB_PUSH_KEYS", false),
			PreferNatNeg: w.set.boolean("REOPENEDSPY_SB_PREFER_NATNEG", cfg.Enabled[app.ServiceNatNeg])})
		if err := p.serveTCP(rt, s.V1(), cfg.PortOf["REOPENEDSPY_SB_V1_PORT"]); err != nil {
			return err
		}
		if err := p.serveTCP(rt, s.V2(), cfg.PortOf["REOPENEDSPY_SB_V2_PORT"]); err != nil {
			return err
		}
	}
	return nil
}

// wireNatNeg runs NAT negotiation and its relay on the natneg runtime.
func (p *process) wireNatNeg(w *wiring) error {
	cfg := p.o.Config
	if !cfg.Enabled[app.ServiceNatNeg] {
		return nil
	}
	rt := p.newRuntime("natneg")
	// Off by default, as OpenSpy: no game is known to accept relay endpoints yet.
	mode, err := relay.ParseMode(w.set.str("REOPENEDSPY_RELAY_MODE", string(relay.ModeDirect)))
	if err != nil {
		return fmt.Errorf("REOPENEDSPY_RELAY_MODE: %w", err)
	}
	opts := natneg.Options{Mode: mode, SkipERT: w.set.boolean("REOPENEDSPY_NATNEG_SKIP_ERT", false)}
	var deps natneg.Deps
	first := w.set.integer("REOPENEDSPY_RELAY_FIRST_PORT", 23000, 1024, 65535)
	last := w.set.integer("REOPENEDSPY_RELAY_LAST_PORT", 23199, 1024, 65535)
	pool := strconv.Itoa(first) + "-" + strconv.Itoa(last)
	if mode == relay.ModeDirect {
		rt.Log.Info("connectivity", "mode", string(mode), "relay", "off")
	} else {
		rcfg := relay.Config{
			Bind: w.set.ip("REOPENEDSPY_RELAY_BIND_IP", cfg.BindIP), Address: w.set.ip("REOPENEDSPY_RELAY_ADVERTISE_IP", cfg.AdvertiseIP),
			First: first, Last: last, IdleTimeout: w.set.duration("REOPENEDSPY_RELAY_IDLE_TIMEOUT", 0),
		}
		if err := rcfg.Validate(); err != nil {
			return fmt.Errorf("relay pool or REOPENEDSPY_RELAY_ADVERTISE_IP: %w", err)
		}
		if err := p.checkPool(first, last); err != nil {
			return err
		}
		r := relay.New(rt, rcfg)
		if err := r.Listen(); err != nil {
			return err
		}
		deps.Relay = r
		p.task("relay", r.Run)
		p.report(rt, r)
		rt.Log.Info("connectivity", "mode", string(mode), "relay_address", rcfg.Address.String(), "relay_ports", pool)
	}
	if port := cfg.PortOf["REOPENEDSPY_NATNEG_PORT_PROBE_PORT"]; port != 0 {
		if opts.PortProbe, err = p.listenUDP(rt.Log, "natneg port probe", cfg.BindIP, port); err != nil {
			return err
		}
	}
	if second := w.set.ip("REOPENEDSPY_NATNEG_SECOND_IP", netip.Addr{}); second.IsValid() {
		if cfg.BindIP.IsUnspecified() || second == cfg.BindIP {
			return errors.New("REOPENEDSPY_NATNEG_SECOND_IP needs REOPENEDSPY_BIND_IP set to the server's other address")
		}
		if opts.IPProbe, err = p.listenUDP(rt.Log, "natneg ip probe", second, cfg.PortOf["REOPENEDSPY_NATNEG_PORT"]); err != nil {
			return err
		}
		if port := cfg.PortOf["REOPENEDSPY_NATNEG_PORT_PROBE_PORT"]; port != 0 {
			if opts.IPPortProbe, err = p.listenUDP(rt.Log, "natneg ip-port probe", second, port); err != nil {
				return err
			}
		}
	}
	nn, err := natneg.New(rt, deps, opts)
	if err != nil {
		return err
	}
	w.natneg = nn
	p.report(rt, nn)
	p.task("natneg tick", nn.Run)
	if _, err := p.serveUDP(rt, "natneg", cfg.BindIP, cfg.PortOf["REOPENEDSPY_NATNEG_PORT"], nn.HandleUDP); err != nil {
		return err
	}
	for _, probe := range []*net.UDPConn{opts.PortProbe, opts.IPProbe, opts.IPPortProbe} {
		if probe != nil {
			p.task("natneg probe", func(ctx context.Context) error {
				return rt.ServeUDP(ctx, probe, "natneg probe", p.policy.Allowed, nn.HandleUDP)
			})
		}
	}
	return nil
}

// checkPool rejects a relay pool overlapping another UDP listener.
func (p *process) checkPool(first, last int) error {
	cfg := p.o.Config
	for _, port := range app.Ports {
		n := cfg.PortOf[port.Env]
		if port.Proto == "udp" && cfg.Enabled[port.Service] && n >= first && n <= last {
			return fmt.Errorf("relay pool %d-%d overlaps %s %d", first, last, port.Env, n)
		}
	}
	return nil
}

// wirePresence runs GP and search on the presence runtime.
func (p *process) wirePresence(w *wiring) error {
	cfg := p.o.Config
	if !cfg.Enabled[app.ServiceGP] && !cfg.Enabled[app.ServiceSearch] {
		return nil
	}
	rt := p.newRuntime("presence")
	if cfg.Enabled[app.ServiceGP] {
		g := gp.New(rt, gp.Deps{Accounts: w.accounts, Lists: p.o.Store, CDKeys: gpCDKeys{p.o.Store}}, gp.Options{
			IdleTimeout:     w.set.duration("REOPENEDSPY_GP_IDLE_TIMEOUT", 0),
			OfflineMessages: w.set.integer("REOPENEDSPY_GP_OFFLINE_MESSAGES", 0, -1, 10000),
		})
		p.report(rt, g)
		p.task("gp tick", g.Run)
		if err := p.serveTCP(rt, g, cfg.PortOf["REOPENEDSPY_GP_PORT"]); err != nil {
			return err
		}
	}
	if cfg.Enabled[app.ServiceSearch] {
		s := search.New(rt, search.Deps{Accounts: w.accounts, Lists: p.o.Store}, search.Options{})
		if err := p.serveTCP(rt, s, cfg.PortOf["REOPENEDSPY_SEARCH_PORT"]); err != nil {
			return err
		}
	}
	return nil
}

func (p *process) wireGStats(w *wiring) error {
	cfg := p.o.Config
	if !cfg.Enabled[app.ServiceGStats] {
		return nil
	}
	rt := p.newRuntime("gstats")
	deps := gstats.Deps{Accounts: gstatsAccounts{w.accounts}, Store: p.o.Store}
	var procs snapshotProcessors
	if w.snapstats != nil {
		procs = append(procs, w.snapstats)
	}
	if w.natneg != nil {
		// A game's report means its players connected (docs/services/natneg.md#adaptive-signals).
		procs = append(procs, matchReports{w.natneg, p.o.Catalog, w.snapstats})
	}
	if len(procs) > 0 {
		deps.Processor = procs
	}
	g := gstats.New(rt, deps, gstats.Options{
		KeepAlive:            w.set.duration("REOPENEDSPY_GSTATS_KEEPALIVE", 0),
		IdleTimeout:          w.set.duration("REOPENEDSPY_GSTATS_IDLE_TIMEOUT", 0),
		CDKeyFallbackProfile: w.set.integer("REOPENEDSPY_GSTATS_CDKEY_FALLBACK_PROFILE", 0, 0, 1<<31-1),
	})
	p.report(rt, g)
	p.task("gstats keepalive", g.Run)
	return p.serveTCP(rt, g, cfg.PortOf["REOPENEDSPY_GSTATS_PORT"])
}

func (p *process) wireCDKey(w *wiring) error {
	cfg := p.o.Config
	if !cfg.Enabled[app.ServiceCDKey] {
		return nil
	}
	rt := p.newRuntime("cdkey")
	c := cdkey.New(rt, cdkey.Deps{Store: p.o.Store}, cdkey.Options{Enforce: w.set.boolean("REOPENEDSPY_CDKEY_ENFORCE", false)})
	_, err := p.serveUDP(rt, "cdkey", cfg.BindIP, cfg.PortOf["REOPENEDSPY_CDKEY_PORT"], c.Handle)
	return err
}

// kombatGames are the Mortal Kombat games whose stats are on.
func (w *wiring) kombatGames() []*kombat.Game {
	var games []*kombat.Game
	if w.set.boolean("REOPENEDSPY_MKA_STATS", true) {
		games = append(games, mkarmps2.Game)
	}
	if w.set.boolean("REOPENEDSPY_MKD_STATS", true) {
		games = append(games, mkdeceptionps2.Game)
	}
	return games
}

func (p *process) wireChat(w *wiring) error {
	cfg := p.o.Config
	if !cfg.Enabled[app.ServicePeerchat] {
		return nil
	}
	rt := p.newRuntime("chat")
	deps := peerchat.Deps{Store: p.o.Store, Accounts: peerchatAccounts{w.accounts}}
	if games := w.kombatGames(); len(games) > 0 {
		// MK publishes lobby stats from its sign-in copy; serve current ones instead.
		lobby := kombat.NewLobbyKeys(rt.Log, p.o.Store, 0, games...)
		deps.KeyOverlay = lobby
		p.task("mortal kombat lobby keys", lobby.Run)
	}
	c := peerchat.New(rt, deps, peerchat.Options{
		ServerName: w.set.str("REOPENEDSPY_PEERCHAT_SERVER_NAME", ""),
	})
	p.report(rt, c)
	p.task("peerchat tick", c.Run)
	return p.serveTCP(rt, c, cfg.PortOf["REOPENEDSPY_PEERCHAT_PORT"])
}

// wireFESL runs one FESL listener per title behind the SSL 3.0 server.
func (p *process) wireFESL(w *wiring) error {
	cfg := p.o.Config
	if !cfg.Enabled[app.ServiceFESL] {
		return nil
	}
	certFile, okCert := w.set.raw("REOPENEDSPY_FESL_SSL_CERT")
	keyFile, okKey := w.set.raw("REOPENEDSPY_FESL_SSL_KEY")
	if !okCert || !okKey {
		return errors.New("REOPENEDSPY_FESL_SSL_CERT and REOPENEDSPY_FESL_SSL_KEY are required (docs/services/fesl.md)")
	}
	sslCfg, err := sslv3.LoadConfig(certFile, keyFile)
	if err != nil {
		return fmt.Errorf("FESL certificate: %w", err)
	}
	if w.set.boolean("REOPENEDSPY_FESL_TLS", false) {
		sslCfg.TLS = &tls.Config{Certificates: []tls.Certificate{sslCfg.TLSCertificate()}, MinVersion: tls.VersionTLS10}
	}
	var crypter *feslwire.StringCrypter
	if path, ok := w.set.raw("REOPENEDSPY_FESL_STRCRYPT_KEY"); ok {
		if crypter, err = feslwire.LoadStringCrypter(path); err != nil {
			return fmt.Errorf("REOPENEDSPY_FESL_STRCRYPT_KEY: %w", err)
		}
	}
	opts := bf2142.FESLOptions()
	opts.Crypter = crypter
	opts.TermsOfService = w.set.file("REOPENEDSPY_FESL_BF2142_TOS_PATH")
	opts.MessagingHost = w.set.str("REOPENEDSPY_FESL_BF2142_MESSAGING_HOST", "")
	opts.MessagingPort = w.set.integer("REOPENEDSPY_FESL_BF2142_MESSAGING_PORT", 0, 0, 65535)
	opts.TheaterHost = w.set.str("REOPENEDSPY_FESL_BF2142_THEATER_HOST", "")
	opts.TheaterPort = w.set.integer("REOPENEDSPY_FESL_BF2142_THEATER_PORT", 0, 0, 65535)
	rt := p.newRuntime(opts.Name)
	f := fesl.New(rt, fesl.Deps{Accounts: feslAccounts{w.accounts}, Store: p.o.Store}, opts)
	ln, err := p.listenTCP(rt.Log, opts.Name, cfg.BindIP, cfg.PortOf["REOPENEDSPY_FESL_BF2142_PORT"])
	if err != nil {
		return err
	}
	admit := p.access.admit(rt.Log, opts.Name)
	p.task(opts.Name, func(ctx context.Context) error { return rt.Serve(ctx, sslv3.NewListener(ln, sslCfg), f, admit) })
	p.task(opts.Name+" ping", f.Run)
	p.report(rt, f)
	return nil
}

func (p *process) wireUTMaster(w *wiring) error {
	cfg := p.o.Config
	if !cfg.Enabled[app.ServiceUTMaster] {
		return nil
	}
	rt := p.newRuntime("utmaster")
	var deps utmaster.Deps
	if w.registry != nil {
		deps.Publisher = utPublisher{master: w.master, reg: w.registry, cat: p.o.Catalog}
	}
	u := utmaster.New(rt, deps, utmaster.Options{
		Clients:       append(ut2004.Clients(), ut2003.Clients()...),
		MOTD:          w.set.str("REOPENEDSPY_UTMASTER_MOTD", ""),
		CommunityMOTD: w.set.str("REOPENEDSPY_UTMASTER_COMMUNITY_MOTD", ""),
	})
	if deps.Publisher == nil {
		p.report(rt, u)
	}
	p.task("utmaster sweep", u.Run)
	return p.serveTCP(rt, u.Protocol(), cfg.PortOf["REOPENEDSPY_UTMASTER_PORT"])
}

// wireSnapStats creates the processor that turns gstats snapshots into
// player stats for every game with a ruleset (docs/services/snapstats.md).
func (p *process) wireSnapStats(w *wiring) {
	rules := map[int]snapstats.Ruleset{}
	if w.set.boolean("REOPENEDSPY_BHD_STATS", true) {
		maps.Copy(rules, blkhwkdnps2.Rulesets())
	}
	if w.set.boolean("REOPENEDSPY_MKA_STATS", true) {
		var proofs kombat.ProofChecker
		if w.set.boolean("REOPENEDSPY_MKA_PROOFS", true) {
			proofs = mkProofs{w.accounts}
		}
		maps.Copy(rules, mkarmps2.Rulesets(proofs))
	}
	if w.set.boolean("REOPENEDSPY_MKD_STATS", true) {
		var proofs kombat.ProofChecker
		if w.set.boolean("REOPENEDSPY_MKD_PROOFS", true) {
			proofs = mkProofs{w.accounts}
		}
		maps.Copy(rules, mkdeceptionps2.Rulesets(proofs))
	}
	if len(rules) == 0 {
		return
	}
	poll := w.set.duration("REOPENEDSPY_SNAPSTATS_POLL", 0)
	if poll == 0 {
		poll = w.set.duration("REOPENEDSPY_BHD_STATS_POLL", 0)
	}
	w.snapstats = snapstats.New(p.o.Log.With("service", "snapstats"),
		snapstats.Deps{Snapshots: p.o.Store, Pages: p.o.Store, Profiles: p.o.Store, Persist: p.o.Store},
		snapstats.Options{Rulesets: rules, PollInterval: poll})
	p.task("snapshot stats", w.snapstats.Run)
}

// wireWeb serves the GameSpy web services on one loopback HTTP listener for
// the reverse proxy, routed by Host header (docs/services/web.md).
func (p *process) wireWeb(w *wiring) error {
	cfg := p.o.Config
	if !cfg.Enabled[app.ServiceWeb] {
		return nil
	}
	rt := p.newRuntime("web")
	signing, generated, err := gscert.LoadOrGenerate(w.set.str("REOPENEDSPY_WEB_AUTH_KEY_FILE", ""))
	if err != nil {
		return fmt.Errorf("REOPENEDSPY_WEB_AUTH_KEY_FILE: %w", err)
	}
	if generated {
		rt.Log.Warn("web services signing key generated for this run; certificates will not survive a restart",
			"setting", "REOPENEDSPY_WEB_AUTH_KEY_FILE")
	}
	peer, _, err := gscert.LoadOrGenerate(w.set.str("REOPENEDSPY_WEB_PEER_KEY_FILE", ""))
	if err != nil {
		return fmt.Errorf("REOPENEDSPY_WEB_PEER_KEY_FILE: %w", err)
	}
	acct := webAccounts{w.accounts}
	statsPages := map[string]http.Handler{}
	var extra []web.Route
	if w.set.boolean("REOPENEDSPY_BHD_NEWS", true) {
		extra = append(extra, web.Route{Name: "blkhwkdnps2-news", Hosts: blkhwkdnps2.NewsHosts,
			Handler: blkhwkdnps2.NewNews(rt.Log, p.o.Store)})
	}
	if w.set.boolean("REOPENEDSPY_BHD_STATS", true) {
		for _, site := range blkhwkdnps2.Sites {
			statsPages[site.Path] = blkhwkdnps2.NewLeaderboard(rt.Log, p.o.Store, site)
		}
	}
	statsOpts := gamestats.Options{Pages: statsPages}
	if games := w.kombatGames(); len(games) > 0 {
		// Mortal Kombat folders move from OpenSpy's stubs to each game's own site.
		statsOpts.THPS = gamestats.UpstreamTHPS
		statsOpts.MK = []gamestats.MKSite{}
		for _, site := range gamestats.UpstreamMK {
			if !slices.ContainsFunc(games, func(g *kombat.Game) bool { _, own := g.Prefixes["/"+site.Prefix+"/"]; return own }) {
				statsOpts.MK = append(statsOpts.MK, site)
			}
		}
		for _, g := range games {
			extra = append(extra, web.Route{Name: g.Name, Hosts: web.GameStatsHosts, Prefixes: g.PrefixList(),
				Handler: kombat.NewSite(g, rt.Log, p.o.Store, nil)})
		}
	}
	authSvc := auth.New(rt, auth.Deps{Accounts: acct}, auth.Options{
		SigningKey: signing, PeerKey: peer,
		AuthTokenExpiry: w.set.duration("REOPENEDSPY_WEB_AUTH_TOKEN_EXPIRY", 0),
		PS3ProfileID:    int64(w.set.integer("REOPENEDSPY_WEB_PS3_PROFILE_ID", 0, 0, 1<<31-1)),
	})
	h := web.Handlers{
		Auth:        authSvc,
		Commerce:    commerce.New(rt, commerce.Options{}),
		Competition: competition.New(rt, competition.Deps{Store: p.o.Store}, competition.Options{CertificateKey: authSvc.PublicKey()}),
		Sake: sake.New(rt, sake.Deps{Sessions: acct, Store: p.o.Store}, sake.Options{
			FileRecords: map[int]sake.FileRecord{srow2pc.GameID: srow2pc.FileRecord},
			MaxFile:     int64(w.set.integer("REOPENEDSPY_WEB_SAKE_MAX_FILE", 16<<20, 1, 1<<30)),
		}),
		GSA: gsa.New(rt, gsa.Deps{Store: p.o.Store, Passwords: acct, ChatClubs: chatClubs{p.o.Store}}, gsa.Options{
			ProductID: w.set.integer("REOPENEDSPY_WEB_GSA_PRODUCT_ID", 0, 0, 1<<31-1),
			StaticDir: w.set.str("REOPENEDSPY_WEB_GSA_STATIC_DIR", ""),
		}),
		GameStats: gamestats.New(rt, p.o.Store, statsOpts),
		Extra:     extra,
	}
	if w.set.boolean("REOPENEDSPY_BF2142_STATS", true) {
		h.Stella = bfstats.NewStella(rt, bfstats.StellaDeps{Profiles: acct, Sessions: acct, Store: p.o.Store},
			bfstats.StellaOptions{})
		proc := bfstats.NewProcessor(rt.Log, bfstats.ProcessorDeps{Snapshots: snapshotSource{p.o.Store}, Pages: p.o.Store},
			bfstats.ProcessorOptions{PollInterval: w.set.duration("REOPENEDSPY_BF2142_STATS_POLL", 0)})
		p.task("bf2142 stats", proc.Run)
	}
	ln, err := p.listenTCP(rt.Log, "web", cfg.WebBind, cfg.WebPort)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: web.NewMux(rt.Log, web.DefaultRoutes(h)...), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: time.Minute, WriteTimeout: time.Minute}
	p.task("web", func(ctx context.Context) error {
		stop := context.AfterFunc(ctx, func() { srv.Close() })
		defer stop()
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return ctx.Err()
	})
	return nil
}

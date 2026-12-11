package sb

import (
	"bufio"
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/catalog"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/enctypex"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kvreader"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/qr2"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/registry"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/sb/filter"
)

// Client request types (upstream V2Peer.h).
const (
	serverListRequest  = 0
	serverInfoRequest  = 1
	sendMessageRequest = 2
	keepaliveReply     = 3
	maploopRequest     = 4
	playerSearchReq    = 5
)

// Server message types.
const (
	pushKeysMessage     = 1
	pushServerMessage   = 2
	keepaliveMessage    = 3
	deleteServerMessage = 4
)

// List request options.
const (
	sendFieldsForAll  = 1
	noServerList      = 2
	pushUpdates       = 4
	alternateSourceIP = 8
	sendGroups        = 32
	noListCache       = 64
	limitResultCount  = 128
)

// Server entry flags.
const (
	unsolicitedUDPFlag      = 1
	privateIPFlag           = 2
	connectNegotiateFlag    = 4
	icmpIPFlag              = 8
	nonstandardPortFlag     = 16
	nonstandardPrivPortFlag = 32
	hasKeysFlag             = 64
	hasFullRulesFlag        = 128
)

// maxIncoming bounds a client message (MAX_INCOMING_BUFFER_SIZE).
const maxIncoming = 1024

var v2Key = service.NewKey[v2State]("sb2")

// listReq is a parsed list request (upstream sServerListReq).
type listReq struct {
	protocolVersion, encodingVersion byte
	gameVersion                      uint32
	forName, fromName                string
	filter                           string
	fields                           []string
	sourceIP                         [4]byte
	maxResults                       int
	options                          uint32
	fromGame, forGame                *catalog.Game
}

func (r *listReq) has(opt uint32) bool { return r.options&opt != 0 }

// v2State is one version 2 connection, guarded by Runtime.Mu.
type v2State struct {
	sess         *service.Session
	cipher       enctypex.Cipher
	sentHeader   bool
	challenge    [enctypex.ClientChallengeLen]byte
	game         *catalog.Game
	gotPair      bool
	sentPushKeys bool
	last         listReq
	lastFilter   filter.Filter
	lastPing     time.Time
}

type v2 struct{ svc *Service }

func (p *v2) Name() string               { return "sb2" }
func (p *v2) IdleTimeout() time.Duration { return p.svc.opts.IdleTimeout }
func (p *v2) Close(s *service.Session)   { delete(p.svc.v2, s) }
func (p *v2) Open(ctx context.Context, s *service.Session) {
	st := service.State(s, v2Key)
	st.sess = s
	st.lastPing = p.svc.rt.Now()
	p.svc.v2[s] = st
	go p.keepalive(ctx, s, st)
}

// keepalive pings an idle client (upstream V2Peer::send_ping); the client
// echoes the payload back.
func (p *v2) keepalive(ctx context.Context, s *service.Session, st *v2State) {
	every := p.svc.opts.Keepalive
	tick := time.NewTicker(min(max(every/4, 10*time.Millisecond), time.Second))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		p.svc.rt.Mu.Lock()
		if s.Closed() {
			p.svc.rt.Mu.Unlock()
			return
		}
		if now := p.svc.rt.Now(); now.Sub(st.lastPing) > every {
			st.lastPing = now
			p.svc.send(st, []byte{keepaliveMessage, keepaliveReply}, true)
		}
		p.svc.rt.Mu.Unlock()
	}
}

var errTooLong = errors.New("sb2: message too long")

// Read reads one length-prefixed message (the length includes itself).
func (p *v2) Read(s *service.Session, r *bufio.Reader) (any, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(hdr[:])) - 2
	if n < 0 {
		return nil, errors.New("sb2: bad length")
	}
	if n > maxIncoming {
		return nil, errTooLong
	}
	msg := make([]byte, n)
	if _, err := io.ReadFull(r, msg); err != nil {
		return nil, err
	}
	return msg, nil
}

func (p *v2) Handle(ctx context.Context, s *service.Session, msg any) (service.Outcome, error) {
	st := service.State(s, v2Key)
	r := qr2.NewReader(msg.([]byte))
	switch typ := r.Byte(); typ {
	case serverListRequest:
		return p.svc.listRequest(s, st, r), nil
	case serverInfoRequest:
		p.svc.infoRequest(s, st, r)
	case sendMessageRequest:
		ip, port := r.Bytes(4), r.Bytes(2)
		to := addrPort(ip, port)
		data := r.Rest()
		s.Log.Debug("sb2 send message", "to", to.String(), "bytes", len(data))
		if p.svc.deps.Messages != nil {
			p.svc.deps.Messages.SendClientMessage(s.PeerAddr, to, data)
		}
	case keepaliveReply:
	case maploopRequest, playerSearchReq:
		s.Log.Debug("sb2 unsupported request", "type", int(typ))
	default:
		s.Log.Debug("sb2 unknown request", "type", int(typ))
	}
	return service.Keep, nil
}

func addrPort(ip, port []byte) netip.AddrPort {
	var a [4]byte
	copy(a[:], ip)
	var pt uint16
	if len(port) == 2 {
		pt = binary.BigEndian.Uint16(port)
	}
	return netip.AddrPortFrom(netip.AddrFrom4(a), pt)
}

func be32(b []byte) uint32 {
	if len(b) < 4 {
		return 0
	}
	return binary.BigEndian.Uint32(b)
}

// sendError sends upstream's plain-text error and closes.
func sendError(s *service.Session, msg string) service.Outcome {
	s.Log.Info("server list refused", "reason", msg)
	s.Send([]byte(msg))
	return service.Close
}

// listRequest is ParseListRequest and ProcessListRequest.
func (svc *Service) listRequest(s *service.Session, st *v2State, r *qr2.Reader) service.Outcome {
	var req listReq
	req.protocolVersion = r.Byte()
	req.encodingVersion = r.Byte()
	if b := r.Bytes(4); b != nil {
		req.gameVersion = binary.LittleEndian.Uint32(b)
	}
	req.forName = r.String()
	req.fromName = r.String()
	if req.fromName == "" {
		return sendError(s, "No from gamename")
	}
	if req.forName == "" {
		return sendError(s, "No for gamename")
	}
	if b := r.Bytes(enctypex.ClientChallengeLen); b != nil {
		copy(st.challenge[:], b)
	}
	req.filter = r.String()
	for _, f := range strings.Split(r.String(), `\`) {
		if f != "" {
			req.fields = append(req.fields, f)
		}
	}
	req.options = be32(r.Bytes(4))
	if req.has(alternateSourceIP) {
		copy(req.sourceIP[:], r.Bytes(4))
	}
	if req.has(limitResultCount) {
		req.maxResults = int(be32(r.Bytes(4)))
	}
	s.Log.Info("server list requested", "for", req.forName, "from", req.fromName, "filter", req.filter,
		"fields", len(req.fields), "options", req.options)

	req.fromGame, req.forGame = st.last.fromGame, st.last.forGame
	st.last = req
	st.lastFilter = filter.Parse(req.filter)
	var from, target *catalog.Game
	if !st.gotPair || req.forGame == nil || req.forGame.Name != req.forName {
		from, _ = svc.rt.Catalog.ByName(req.fromName)
		target, _ = svc.rt.Catalog.ByName(req.forName)
	} else {
		from, target = st.game, req.forGame
	}
	st.game, st.last.fromGame, st.last.forGame = from, from, target
	if from == nil || from.SecretKey == "" {
		return sendError(s, "Invalid source gamename")
	}
	if target == nil || target.SecretKey == "" {
		return sendError(s, "Invalid target gamename")
	}
	st.gotPair = true

	out := svc.listHeader(s, st)
	if st.last.has(noServerList) {
		svc.send(st, out, false)
		return service.Keep
	}
	var entries []entry
	groups := st.last.has(sendGroups)
	if groups {
		entries = svc.groups(target, req.fields, st.lastFilter, false, req.maxResults)
	} else {
		entries = svc.servers(target, req.fields, st.lastFilter, true, req.maxResults)
	}
	out = append(out, byte(len(req.fields)))
	for _, f := range req.fields {
		// Upstream meant to pick byte or short types but always sent strings.
		out = append(append(append(out, 0), f...), 0)
	}
	out = append(out, 0) // no popular values
	for _, e := range entries {
		out = append(out, svc.serverData(st, e, false, false)...)
	}
	out = append(out, 0, 0xff, 0xff, 0xff, 0xff)
	svc.send(st, out, false)
	if !groups && svc.opts.PushKeys && !st.sentPushKeys && len(from.Keys) > 0 {
		st.sentPushKeys = true
		keys := []byte{pushKeysMessage, byte(len(from.Keys))}
		for _, k := range from.Keys {
			keys = append(append(append(keys, byte(k.Type)), k.Name...), 0)
		}
		svc.send(st, keys, true)
	}
	return service.Keep
}

// listHeader is the requester's public IP (or the alternate source IP) and
// the target game's standard query port.
func (svc *Service) listHeader(s *service.Session, st *v2State) []byte {
	ip := st.last.sourceIP
	if ip == [4]byte{} {
		ip = ip4(s.Peer)
	}
	out := append([]byte(nil), ip[:]...)
	return binary.BigEndian.AppendUint16(out, uint16(st.last.forGame.QueryPort))
}

// infoRequest answers with one server's full rules (upstream
// ProcessInfoRequest and GetServerByIP).
func (svc *Service) infoRequest(s *service.Session, st *v2State, r *qr2.Reader) {
	addr := addrPort(r.Bytes(4), r.Bytes(2))
	s.Log.Debug("sb2 info request", "server", addr.String())
	srv := svc.reg.ByAddr(addr)
	if srv == nil || srv.Deleted {
		return
	}
	if out := svc.serverData(st, fullEntry(srv, true), true, true); out != nil {
		svc.send(st, out, true)
	}
}

// serverData encodes one entry (upstream V2Peer::sendServerData).
func (svc *Service) serverData(st *v2State, e entry, push, full bool) []byte {
	var flags byte
	if int(e.port) != e.queryPort {
		flags |= nonstandardPortFlag
	}
	unsolicited := e.unsolicited
	if v, ok := e.kv["natneg"]; ok && kvreader.Atoi(v) == 1 && svc.opts.PreferNatNeg {
		unsolicited = false
	}
	if unsolicited {
		flags |= unsolicitedUDPFlag
	}
	if v, ok := e.kv["natneg"]; ok && kvreader.Atoi(v) == 1 && flags&unsolicitedUDPFlag == 0 {
		flags |= connectNegotiateFlag
	}
	// Games without NAT negotiation (Dead Heat 2005, MOH Pacific Assault)
	// need directly reachable servers listed without keys.
	noKeys := unsolicited && !st.last.has(sendFieldsForAll) && !st.last.has(sendGroups) && !push && !full
	if e.icmp != [4]byte{} {
		flags |= icmpIPFlag
	}
	var privIP [4]byte
	if v, ok := e.kv["localip0"]; ok {
		flags |= privateIPFlag
		privIP = inetAddr(v)
	}
	var privPort uint16
	if v, ok := e.kv["localport"]; ok {
		if lp := kvreader.Atoi(v); lp != e.queryPort {
			flags |= nonstandardPrivPortFlag
			privPort = uint16(lp)
		}
	}
	if !noKeys {
		if full {
			flags |= hasFullRulesFlag
		} else {
			flags |= hasKeysFlag
		}
	}
	var out []byte
	if push {
		out = append(out, pushServerMessage)
	}
	if e.ip == broadcast {
		return nil
	}
	out = append(out, flags)
	out = append(out, e.ip[:]...)
	if flags&nonstandardPortFlag != 0 {
		out = binary.BigEndian.AppendUint16(out, e.port)
	}
	if flags&privateIPFlag != 0 {
		out = append(out, privIP[:]...)
	}
	if flags&nonstandardPrivPortFlag != 0 {
		out = binary.BigEndian.AppendUint16(out, privPort)
	}
	if flags&icmpIPFlag != 0 {
		out = append(out, e.icmp[:]...)
	}
	if flags&hasKeysFlag != 0 {
		for _, f := range st.last.fields {
			if !push {
				out = append(out, 0xff)
			}
			out = append(append(out, e.kv[f]...), 0)
		}
	}
	if flags&hasFullRulesFlag != 0 {
		for _, k := range sortedKeys(e.kv) {
			out = append(append(append(append(out, k...), 0), e.kv[k]...), 0)
		}
		out = appendRows(out, e.players)
		out = appendRows(out, e.teams)
		out = append(out, 0)
	}
	return out
}

// appendRows writes rows as "name<index>" pairs up to the first empty row.
func appendRows(out []byte, rows []map[string]string) []byte {
	for i, row := range rows {
		if len(row) == 0 {
			break
		}
		for _, k := range sortedKeys(row) {
			out = append(append(append(append(out, k+strconv.Itoa(i)...), 0), row[k]...), 0)
		}
	}
	return out
}

// send encrypts and queues a message (upstream V2Peer::SendPacket): the
// first one after the source game is known carries the crypt header.
func (svc *Service) send(st *v2State, payload []byte, prependLength bool) {
	s := st.sess
	if s.Closed() {
		return
	}
	var out []byte
	if !st.sentHeader && st.game != nil && st.game.SecretKey != "" {
		var cc [enctypex.CryptChallengeLen]byte
		var sc [enctypex.ServerChallengeLen]byte
		crand.Read(cc[:])
		crand.Read(sc[:])
		out = enctypex.Header(cc, sc, st.game.BackendFlags&catalog.FlagQueryChallenge != 0)
		key := enctypex.ListKey(st.challenge, st.game.SecretKey, sc[:])
		st.cipher.Init(key[:])
		st.sentHeader = true
	}
	body := make([]byte, 0, len(payload)+2)
	if prependLength {
		body = binary.BigEndian.AppendUint16(body, uint16(len(payload)+2))
	}
	body = append(body, payload...)
	st.cipher.Encrypt(body)
	s.Send(append(out, body...))
}

// push sends registry changes to clients that asked for updates (upstream
// informNewServers, informUpdateServers, informDeleteServers).
func (svc *Service) push(ev registry.Event) {
	srv := ev.Server
	if srv.Game == nil || (ev.Kind != registry.DeleteServer && srv.Deleted) {
		return
	}
	e := fullEntry(srv, false)
	for _, st := range svc.v2 {
		if !st.last.has(pushUpdates) || st.last.forGame == nil || st.last.forGame.ID != srv.Game.ID {
			continue
		}
		if !st.lastFilter.Match(e.kv) {
			continue
		}
		if ev.Kind == registry.DeleteServer {
			out := append([]byte{deleteServerMessage}, e.ip[:]...)
			svc.send(st, binary.BigEndian.AppendUint16(out, e.port), true)
			continue
		}
		if out := svc.serverData(st, e, true, false); out != nil {
			svc.send(st, out, true)
		}
	}
}

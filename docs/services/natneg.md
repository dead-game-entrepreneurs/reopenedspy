# NAT negotiation

Package `internal/service/natneg`, wire format `internal/protocol/natneg`.
Runtime `natneg` (shared with the [relay](relay.md)). No persistent storage.

## Role

GameSpy's NAT negotiation lets two game clients that found each other
(usually a host listed by QR and a joiner from the server browser) open a
UDP path between them. Both clients send INIT packets carrying the same
32-bit cookie and their client index (0 or 1). Once both have arrived the
server sends each a CONNECT naming where to reach the other. The clients
then exchange CONNECT_PING packets with that endpoint and report the result.

ReOpenedSpy merges upstream's two programs: the C++ `natneg` UDP front end and
the Go `natneg-helper` that held the sessions, decided the NAT type and sent
CONNECTs over RabbitMQ. It adds the [relay](relay.md): by default the CONNECT
names a relay endpoint, so a pair connects whatever their NATs are.

## Listeners

| Socket | Default | Role |
| --- | --- | --- |
| Main | UDP 27901 on every natneg address | All packets. natneg1/2/3.gamespy.com may resolve to one address or several; every main socket runs the same handler |
| Port probe | unset | ERT from the same IP, another port (upstream `UNSOLICITED_PORT_PROBE_DRIVER`; upstream's compose used port 30695) |
| IP probe | unset | ERT from another IP, same port (`UNSOLICITED_IP_PROBE_DRIVER`); needs a second IPv4 address |
| IP+port probe | unset | ERT from another IP and port (`UNSOLICITED_IPPORT_PROBE_DRIVER`); needs a second IPv4 address |

The caller binds every socket and serves each with `Service.HandleUDP`; the
probe sockets are also passed in `Options` so natneg can send from them. A
probe socket left unset behaves like upstream's `unset`: its probe is never
sent and the session waits for it until the ERT resends give up (below).

## Packet format

Read from upstream `server/structs.h`, `server/NNDriver.cpp`.

Header (12 bytes): magic `FD FC 1E 66 6A B2`, version (u8), type (u8),
cookie (u32, big-endian). Bodies are packed; addresses and ports are in
network byte order unless noted.

| Body | Layout |
| --- | --- |
| Init (9 bytes; 3 at version 1) | port type u8, client index u8, use game port u8, local IP (4), local port u16 |
| Connect (8) | remote IP (4), remote port u16, got your data u8, finished u8 |
| Report (61) | port type u8, client index u8, result u8, NAT type u32 LE, mapping scheme u32 LE, gamename (50, NUL-padded) |
| Preinit (6) | client index u8, state u8, client ID (4, echoed as raw bytes) |

Port types: 0 game socket, 1 NN1, 2 NN2, 3 NN3. NAT types (SDK order): 0
none, 1 firewall only, 2 full cone, 3 restricted cone, 4 port-restricted
cone, 5 symmetric, 6 unknown. The Report's u32 fields are the SDK's enums as
the x86 client lays them out (little-endian).

## Messages

C = client, S = main socket, P = a probe socket.

| Type | Dir | Body | Behavior |
| --- | --- | --- | --- |
| 0 INIT | C→S | Init, then the gamename NUL-terminated at version 2+ | Answered with INIT_ACK at once (every INIT, duplicates too), then recorded in the cookie's session (below) |
| 1 INIT_ACK | S→C | Init | Port type and use game port (0/1) echoed; **client index and local address 0** (upstream quirk, kept) |
| 2 ERT_TEST | P→C | Init | Reachability probe, all body fields 0 except use game port on natify probes; version = the client's |
| 3 ERT_ACK | C→P | (body ignored) | Records that the probe got through, typed by the socket it reached |
| 4 STATE_UPDATE | | | Ignored (as upstream) |
| 5 CONNECT | S→C | Connect | Where to reach the peer (`finished` 0), or deadbeat (`finished` 1, remote 0.0.0.0:0). `got your data` is 1 when the IP or IP+port probe reached this client. Sent to every INIT source address of the client, from the socket that INIT reached |
| 6 CONNECT_ACK | C→S | Init | Stops CONNECT resends to that client; both acks end the session |
| 7 CONNECT_PING | C↔peer | Connect | Peer to peer (or through the relay); the server ignores it |
| 8, 9 BACKUP_TEST/ACK | | | Ignored (as upstream; the SDK defines them) |
| 10 ADDRESS_CHECK | C→S | (body ignored) | Answered with ADDRESS_REPLY |
| 11 ADDRESS_REPLY | S→C | Init | Version and cookie echoed; port type, client index and use game port 0; local address = the sender's public address. At version 1 the body stops before the address (as upstream) |
| 12 NATIFY_REQUEST | C→S | Init | NAT detection. Only cookie 777 is answered: port type 0/1 → ERT_TEST from the port probe (use game port 1), 2 → IP probe (0), 3 → IP+port probe (1); version 0 |
| 13 REPORT | C→S | Report | Logged; echoed as REPORT_ACK; feeds the adaptive failure memory |
| 14 REPORT_ACK | S→C | Report | The REPORT with its type changed |
| 15 PREINIT | C→S | Preinit | Answered with PREINIT_ACK, state 2 (ready) |
| 16 PREINIT_ACK | S→C | Preinit | Client index and client ID echoed |

Upstream reads no body for ADDRESS_CHECK and ERT_ACK: its
`packetSizeFromType` has no case for them, so `ReadBuffer` refuses the read
and the body stays zero. Packets shorter than the header or than their
type's body are dropped.

## Sessions

Read from upstream `natneg-helper/src/Handlers/NatNegCore.go` and the
handlers beside it. All state is guarded by `Runtime.Mu`.

- **Key.** A session is keyed by cookie only; the client index (0 or 1)
  picks the side. An INIT with a larger index is acknowledged and dropped.
- **Recorded per INIT.** The source address, its port type and the socket
  it reached; a second INIT of the same port type is ignored. The client's
  version, game-port flag (sticky), private address (taken when its port is
  not 0, or when none is known yet) and public IP (the latest source) are
  updated. The gamename of a version 2+ INIT names the session.
- **Complete client.** It has sent its CONNECT, or it has at least
  `2 (3 at version 3+) + 1 if it uses the game port + 3 while ERT is pending`
  addresses (INITs plus ERT acks). In relay mode the ERT term is dropped:
  the NAT type does not change a relayed CONNECT.
- **CONNECT.** When both clients are complete each gets its CONNECT once,
  with the endpoint chosen by the [route](#routes).
- **Tick (every second).** Per session, in order:
  1. Older than 10 s with a client missing: deadbeat CONNECT to the client
     that came, session ended (`partner-missing`).
  2. Older than 10 s and incomplete: ended silently (`incomplete`).
  3. Complete: send any CONNECT not yet sent.
  4. ERT resend for each client, every 2 s, 3 times; then ERT counts as done.
  5. CONNECT resend to each unacknowledged client every 2 s, up to 4 times.
     The session ends when every client has acknowledged or used up its
     resends (`connect-retries`).
- **Limit.** At most 4096 sessions (`MaxSessions`); INITs for new cookies
  beyond that are acknowledged and dropped (warn `natneg session limit reached`).

### ERT (external reachability test)

On a client's first INIT (while ERT is pending), natneg sends an ERT_TEST to
its game-socket INIT source (else its NN1 source) from each probe socket it
has no ack from yet. The client answers each it receives with ERT_ACK to the
probe's source. Upstream quirks kept:

- A client still unseen when the session's ticks run uses up its ERT resends
  without any probe being sent, so a client that arrives more than a few
  seconds after its partner is never probed.
- An ERT_ACK is attributed by source IP only (client 0 first when both share
  an IP), and one arriving on a main socket counts as the port probe.
- With `SkipERT` no probe is sent and nothing waits for one.

### NAT type

`detectNAT` (upstream `NatNegResolver.detectNAT_Version2`, used for every
version):

| Result | When |
| --- | --- |
| No NAT | Public = private address, IP and port probes answered |
| Firewall only | Public = private address, a probe missing |
| Symmetric | The game/NN1 and NN2 INITs came from different **IPs** |
| Port-restricted cone | No port or IP+port probe answered |
| Restricted cone | No IP probe answered |
| Full cone | Otherwise |

Upstream compares the two observed IP addresses, not ports, so it calls a
NAT symmetric only when the client's carrier uses several public addresses.
A NAT that maps each destination to a new port shows up only when NN1 and NN2
reach two different server sockets (natneg1 and natneg2 on different
addresses); see the adaptive signal below.

The mapping scheme is private-as-public, consistent port or mixed by
comparing the observed ports (a missing probe never matches).

## Routes

`Options.Mode` (from `relay.Mode`) decides what each CONNECT names. The
[relay page](relay.md#modes) gives the default and its reasoning.

| Mode | CONNECT names |
| --- | --- |
| `relay` | Relay endpoints for every pair, including pairs on one public address. With no free relay ports both clients get a deadbeat (warn `relay capacity exhausted`), never a direct endpoint |
| `direct` | Upstream's choice: on one public IP, the peer's private address; otherwise the peer's game-socket INIT source when it uses the game port, else its NN1 source, whatever the NAT type. Startup warns `relay disabled; players behind NAT may be unable to host or join` |
| `adaptive` | Direct, unless a signal below names the pair; then relay endpoints (direct when the pool is full) |

Relay endpoints: the relay leases two ports per pair. Port *i* stands for
client *i*, so client 0's CONNECT names port 1 and client 1's names port 0.

### Adaptive signals

A pair is its two public IPs in either order. Signals are checked when the
session first sends CONNECTs; the session's `signal` is logged.

| Signal | Failure evidence | Status |
| --- | --- | --- |
| `report-failure` | A REPORT with result 3 for a cookie that got direct endpoints in the last 10 min | Candidate. The REPORT layout is read from upstream `structs.h`, but upstream only logs the result and never says what it means. Value 3 is `nr_pingtimeout` if the SDK sends its `NegotiateResult` enum (success 0); if it sends 1/0 for success/failure, 3 never occurs and the signal never fires. No false positive under either reading |
| `retry` | The same pair negotiates again within 10 min of an earlier handoff, unless a game report proved it connected (below) | Candidate: a failed join is typically retried by the player. A game that negotiates twice by design gets its second negotiation relayed, which costs bandwidth but still connects |
| `symmetric-nat` | Direct predicted to fail: both clients map each destination to a new port, or one does and the other's filtering is port-restricted or unknown (below) | Mapping: upstream's symmetric verdict, or (candidate) NN1/NN2/NN3 INITs from one client reaching two different server sockets from different source ports; needs natneg1/2 on different addresses. Prediction: candidate, from the client behavior below |

**Prediction.** A client whose NAT maps each destination to a new port
(symmetric mapping) pings its peer from a port natneg never saw. That reaches
the peer only if the peer's NAT admits new ports of an address it contacted.
Filtering is read from the ERT probes, which go to the game-socket INIT
source:

| Filtering | Evidence |
| --- | --- |
| open | No NAT, or the IP+port probe got through, or the IP probe did and the probed mapping never sent to its socket |
| address | Only the port probe (the main address, another port) got through |
| port | ERT finished with a port probe configured and none got through |
| unknown | Otherwise (probes not configured or still pending) |

Direct is predicted to work unless a symmetric client faces a peer whose
filtering is `port` or `unknown`, or both are symmetric. It relies on the
client resolving its peer to the **source of the CONNECT_PING** it receives,
not to the CONNECT's endpoint (read from Black Hawk Down's client, below).
Without a second address, symmetric mapping cannot be told from port-restricted
filtering; the prediction then never fires and the `retry` signal is the
fallback. For a game that does not use its game socket (`use_game_port` 0),
the ERT goes to the socket that also sent NN2 to the second address, which
is the IP probe's socket in production. That probe then comes from an
endpoint the mapping contacted, so its reply is not counted
(`TestAdaptiveSharedIPProbe`). With `REOPENEDSPY_NATNEG_SKIP_ERT` filtering
stays `unknown`.

Two clients behind **one public address** are sent each other's private
addresses, which their public filtering says nothing about, so the old rule
holds for them: either one symmetric means relay. Two consoles on one LAN
behind a NAT that is not symmetric still go direct.

**Black Hawk Down (PS2) client** (online overlay `MISC/ONLINE.ASR`, natneg
code `0x284c8`-`0x295f8`, read from client code):

- INIT from the game socket to `natneg1` (port type 0) and from its own
  socket to `natneg1` (1) and `natneg2` (2), UDP 27901; each name is resolved
  separately (`0x28a28`).
- CONNECT is taken only before pinging starts; a later one is acknowledged and
  ignored (`0x28ec0`). So the relay must be chosen before the first CONNECT.
- CONNECT_PING every 700 ms, 20 times (about 14 s), then failure (`0x28b80`,
  `0x28850`). A ping from **any** source with the cookie makes that source
  the peer endpoint (`0x28f98`).
- No REPORT is sent, so `report-failure` never fires for it; `retry` and the
  prediction are its signals.

**Success signal.** A game report proves a direct introduction worked:
- **What counts:** a completed gstats snapshot from one of the pair's
  addresses, for the same game, within 10 min of that pair's direct
  introduction (`MatchReported`, fed by gstats). Games with stats rules
  count only match reports, finished or not (`snapstats.Matcher`). A
  profile snapshot proves nothing about a pair. **Observed** on 2026-12-12:
  Mortal Kombat: Deception sent one right after sign-in (client: built from
  the signed-in account, `0x40a090`). That it sends one at every sign-in is
  a **candidate**.
- **Effect:** the pair is marked connected for 10 min. Its next
  negotiations are direct, with no `retry` or `symmetric-nat` relay, and an
  earlier failure report is cleared.
- **Why:** players who desync re-match within minutes, and a desync is not
  a failed connection. Relaying it only adds a hop.
  - **Observed** on 2026-12-12: Mortal Kombat: Armageddon between a US
    emulator and a console in Chile connected directly, desynced about a
    minute into the fight, and every re-match was relayed and desynced the
    same way.
- **Otherwise:** the pair's memory expires 10 min after its last handoff
  or failure report (`AdaptiveMemory`).

Tests: a working-direct and a blocked-direct case
(`TestAdaptiveRelaysARetry`, `TestAdaptiveRelaysSymmetricMapping`), and a
reported game keeping a pair direct (`TestAdaptiveDesyncStaysDirect`).

**Observed** on 2026-12-11, Black Hawk Down (PS2, `SLUS_211.24`) in two
PCSX2 instances (Sockets network mode) on one LAN, against a local
ReOpenedSpy with a second address and `adaptive` mode: both clients'
filtering read `address`, neither mapping symmetric, so no signal fired and
the pair joined over `route: direct`. The same game also joined through
relay endpoints in `relay` mode ([relay](relay.md)). No symmetric NAT,
carrier-grade pair, `retry` or `report-failure` case has been seen with a
retail game.

## Interactions

- **Relay.** `Deps.Relay` (`relay.Relay.Lease`), called with `Runtime.Mu`
  held: both services must share the `natneg` runtime.
- **QR / server browser.** None directly: clients obtain the cookie from
  each other (via QR's client message or the game's own channel).
- **Stats.** `Report` counts each client of a session in progress whose INIT
  named a game, keyed `natneg:<cookie>:<index>` (the relay uses the same
  keys, so a relayed pair is counted once). These keys do not match other
  services' player keys, so a player can be counted twice across services.

## Settings

| Option | Default | Meaning |
| --- | --- | --- |
| `PortProbe`, `IPProbe`, `IPPortProbe` | nil (unset) | Probe sockets |
| `SkipERT` | false | Send no ERT and wait for none |
| `Mode` | `relay` | `relay`, `adaptive` or `direct` |
| `DeadbeatTimeout` | 10 s | Partner wait before deadbeat |
| `RetryInterval` | 2 s | ERT and CONNECT resend spacing |
| `TickInterval` | 1 s | `Run` period |
| `MaxSessions` | 4096 | Sessions in progress |
| `AdaptiveMemory` | 10 min | Adaptive signal memory |

The `natneg connect` info line carries each client's `nat_type` (upstream's
verdict), `symmetric_mapping` and `filtering`, which explain the route.

## Logging

- **Info:** `natneg connectivity` (startup: mode, probes), `natneg client`
  (a client's first INIT: ip, port, cookie, index, game, version, private
  address), `natneg connect` (per client: target, route, signal, NAT type),
  `natneg deadbeat`, `natneg session ended` (reason: `acknowledged`,
  `partner-missing`, `incomplete`, `connect-retries`, `relay-capacity`),
  `natneg natify`, `natneg report` (result, NAT type, mapping, game).
- **Warn:** `relay disabled; ...` (direct mode), `natneg session limit reached`.
- **Debug:** `natneg packet received` / `sent`, `natneg init ignored`,
  `natneg ert ack unknown`, `natneg ert skipped` (probe unset),
  `natneg natify ignored`, `natneg connect acknowledged`, and dropped
  datagrams (framework).

## Tests

| Suite | Covers |
| --- | --- |
| `internal/service/natneg/core_test.go`, `resolver_test.go` | Ports of natneg-helper's `NatNegCore_test.go`, `IHandler_test.go` and `NatNegResolver_test.go` (fake clock), the one-sided-ack fix and out-of-range client index |
| `internal/service/natneg/route_test.go` | Adaptive memory and the symmetric-mapping check |
| `tests/protocol/natneg` | Byte layouts, version 1, ignored bodies, report round trip |
| `tests/service/natneg` | Over loopback with simulated NATs (`tests/support/nattest`): forced relay for symmetric and carrier-grade pairs, lease outliving the session, relay capacity refusal, direct working and blocked, adaptive retry and symmetric detection, ERT probes and unset probes, deadbeat, the direct replies and stats |

## Upstream

Ported: `openspy-core/code/natneg` (`main.cpp`, `server/structs.h`,
`server/NNDriver.cpp`, `server/NNServer.cpp`, `server/handlers/*.cpp`,
`tasks/*.cpp`) and `natneg-helper/src` (`Handlers/*.go`, `Messages/*.go`,
`AMQPOutboundHandler.go`, `main.go`).

Kept for compatibility (upstream behavior a client may depend on): INIT_ACK
with client index and local address 0 (the helper writes `clientindex`, the
core reads `client_index`); ADDRESS_REPLY with zeroed port type, index and
game-port fields; natify probes at version 0; ERT bodies all zero (the
helper's `unsolicitedPort` flag is unused); a CONNECT per INIT source; the
10 s deadbeat; private addresses for pairs on one public IP in direct mode;
the ERT quirks and IP-only symmetric test above.

Intentional differences:

- **One process.** The AMQP JSON exchange between the front end and the
  helper is a direct call; probe sockets are recognized by socket instead of
  by matching `driver_address` strings.
- **Relay and modes** are new (the server starts in `direct`, upstream's behavior). In relay mode the
  CONNECT does not wait for ERT results, and pairs on one public address are
  relayed too (carrier-grade NAT).
- **PREINIT is answered.** Upstream's front end never dispatches PREINIT
  (its `handle_preinit_packet` exists but is not called, and a helper
  `preinit_ack` would carry uninitialized bytes). ReOpenedSpy answers READY, as
  both of upstream's unused handlers intend.
- **Malformed input.** Packets shorter than their body are dropped (upstream
  handled them with zeroed or stale fields); non-IPv4 senders are dropped;
  a client index above 1 is dropped after its INIT_ACK (it panicked the
  helper).
- **Session end.** Upstream deleted a session only when both clients used up
  their CONNECT resends, so one ack and one silent client kept it forever;
  ReOpenedSpy ends it when each client has acked or used up its resends.
- **Timing.** The tick runs every second. Upstream's main loop and `Tick`
  both read the ticker, so its effective tick was 2 s; resends and timeouts
  fire up to a second earlier here.
- **Session limit** of 4096 (upstream unbounded).
- **SKIP_ERT.** Upstream's compose sets `SKIP_ERTL`, which the helper does
  not read, so upstream's deployment did run ERT (port probe only).

## Retail tests

- A retail client accepts an INIT_ACK whose client index is 0 when it sent 1
  (upstream behavior, unverified against a client).
- Clients accept a CONNECT that names a relay endpoint and exchange
  CONNECT_PING and game traffic through it; no game compares the remote
  address with its own or with the peer's QR address.
- The meaning of REPORT's result byte (`NegotiateResult` enum vs 1/0).
- A version-0 natify ERT_TEST is accepted by the SDK's NAT detection.
- PREINIT: which games send it and whether READY at once is enough.
- Which games send REPORT at all, and whether they retry a failed
  negotiation with a new cookie (the adaptive `retry` signal).
- **Candidate:** the `symmetric-nat` mapping check (INITs from one client
  reaching natneg1 and natneg2 from different source ports) against a real
  symmetric NAT or carrier-grade NAT.
- **Candidate:** the direct-failure prediction from mapping and filtering:
  a symmetric client and a port-restricted peer fail direct and connect
  through relay; a symmetric client and an address-restricted peer connect
  direct (read from Black Hawk Down's client: pings answered at their source).
- **Candidate:** Mortal Kombat: Deception's match reports, finished or
  not, mark its pair connected, and its sign-in profile snapshots do not
  ([mkdeceptionps2](../games/mkdeceptionps2/README.md#relay)).
- **Candidate:** the filtering classification (`open`, `address`, `port`,
  `unknown`) on real NATs, including the `use_game_port` 0 case where the IP
  probe reply is not counted. `address` was observed in PCSX2's Sockets mode.

# Relay

Package `internal/service/relay`. Runtime `natneg` (it is leased by
[natneg](natneg.md) with `Runtime.Mu` held). Not in upstream OpenSpy.

## Role

Upstream natneg tells each client the other's public endpoint. That works
only when at least one NAT admits the other's packets after the
simultaneous CONNECT_PING exchange: it fails for two symmetric NATs, a
symmetric NAT facing a port-restricted one, and two players behind one
carrier-grade NAT address (upstream then hands out private addresses, which
are on different networks). The operator's policy is that peer-hosted games
work behind any NAT, carrier-grade NAT included.

The relay forwards a negotiated pair's datagrams through a pool of UDP
ports. Natneg puts relay endpoints in the CONNECT packets, so the clients'
pings and game traffic go through the relay, opaquely.

## Design

- **Two ports per pair.** `Lease(pair)` takes the first two free pool ports.
  Port *i* stands for peer *i* and is given to the other peer. A datagram on
  port *i* therefore always comes from peer 1-*i*: the port, not the source
  address, identifies the sender. Two players behind one carrier-grade NAT
  address are told apart even when their NAT maps every destination to a new
  port.
- **Admission.** A datagram on port *i* is accepted only from one of peer
  1-*i*'s public IPs, as natneg observed them (INIT and ERT sources).
  Others are dropped (`unknown-source`).
- **Path learning.** The source of the latest accepted datagram is the
  sender's path: its NAT now admits datagrams from that port. A NAT that
  rebinds is followed.
- **Forwarding.** A datagram from peer *j* on port *i* goes out from port
  *j* (the one peer *i* was given) to peer *i*'s path. Each peer sees the
  other's traffic come from the endpoint in its CONNECT.
- **Holding.** Until peer *i* has sent to the relay its path is unknown and
  its NAT would drop the datagram; up to 8 datagrams wait, for 5 s, and go
  out as soon as peer *i* sends. The CONNECT_PING retries cover the rest.
- **Rate limit.** 1000 datagrams per second per peer (token bucket); at most
  2048 bytes per datagram.
- **Lifetime.** A lease outlives the natneg session (it ends on CONNECT_ACK
  while the game is still being played). It ends after `IdleTimeout` (60 s)
  without an accepted datagram, or `ConfirmTimeout` (30 s) when no datagram
  was ever accepted (a failed or abandoned negotiation). A freed port stays
  unused for 5 s for stray packets.
- **Capacity.** With fewer than two free ports `Lease` fails; natneg then
  refuses the pair in relay mode (deadbeat to both) and goes direct in
  adaptive mode.

| Step | Trigger | Behavior |
| --- | --- | --- |
| Lease | Natneg sends a pair its first CONNECTs | Two ports leased, info `relay lease opened` |
| Learn | A peer's first datagram on its port | Path recorded; info `relay lease confirmed` once both peers have sent |
| Forward | Every accepted datagram | Sent from the sender's port to the recipient's path, or held |
| Sweep | Every second (`Run`) | Drops held datagrams older than 5 s, ends unused and idle leases (info `relay lease released`, with `reason`, `packets`, `dropped`) |

## Modes

`relay.Mode`, set on natneg (`Options.Mode`):

| Mode | Behavior |
| --- | --- |
| `relay` | Every negotiated pair is relayed |
| `adaptive` | Direct first; a pair is relayed when one of natneg's [adaptive signals](natneg.md#adaptive-signals) names it. Opt-in, for operators who accept a failed first attempt to save relay bandwidth |
| `direct` | No relay: upstream's behavior. **The server's default** (`REOPENEDSPY_RELAY_MODE` unset) |

### Why the server starts with the relay off

The relay is implemented and tested over loopback, and one game has now been
played through it (below); OpenSpy itself never relayed. Until a retail test shows a game working
through it, ReOpenedSpy behaves like OpenSpy (`direct`) and the relay pool is not
bound. Set `REOPENEDSPY_RELAY_MODE=relay` to try it. The reasoning below is why
`relay` would be the right default once a game is confirmed. (An empty
`relay.ParseMode` value still means `relay` for callers of the package.)

### Adaptive as a true fallback

The operator's policy (2026-12-11) is direct when it works and the relay
when a pair cannot connect, as in their other revival servers. That is
`adaptive` with:

- `REOPENEDSPY_NATNEG_SECOND_IP` set and `natneg2.gamespy.com` resolving to it,
  so natneg can detect symmetric mapping and test filtering from an address
  the client never contacted; the [prediction](natneg.md#adaptive-signals)
  then relays a pair that cannot connect in its first CONNECT.
- The `retry` signal for everything the prediction cannot see (two players
  behind one carrier-grade address, a NAT type it misread): the next
  negotiation of the pair within 10 min is relayed. That costs the players
  one failed attempt, about 14 s for Black Hawk Down. A pair whose game
  reported a match after a direct introduction is known to connect and is
  not relayed for a retry, so a desync does not move players onto the relay
  ([success signal](natneg.md#adaptive-signals)).
- [`REOPENEDSPY_SB_PREFER_NATNEG`](sb.md#reachability), so games that can
  negotiate always do.

### Why relay rather than adaptive

- **Natneg is shared by every game.** It cannot know per game whether a
  direct path will work, and the operator's rule is that peer-hosted games
  work behind any NAT. Forced relay works for every NAT pair in the tests
  (symmetric on both sides, one carrier-grade address with either mapping).
- **The signals arrive too late or are unconfirmed.** A REPORT or a retry is
  only seen after a direct attempt has failed, so adaptive mode costs the
  players one failed join first, and the REPORT result's meaning is a
  candidate reading. ERT cannot tell a symmetric NAT from a port-restricted
  one on a single-address server (both drop the probes); the port check
  needs natneg1/2 on two addresses.
- **The cost is bounded.** Two ports per pair for the length of the game,
  at the game's own packet rate, ended by idle expiry.

Evidence: the design is covered by loopback tests (`tests/support/nattest`).

**Observed 2026-12-11 (local LAN):** Delta Force: Black Hawk Down (PS2), hosted
in PCSX2 (Sockets mode) and joined from a second emulator on another LAN
address, with `REOPENEDSPY_RELAY_MODE=relay` and the relay on a second host
address. Natneg sent each console the relay port standing for the other;
both paths were learned within 16 ms, the lease was confirmed, both CONNECTs
were acknowledged, and a match was played with no dropped datagrams. The
game accepts a relay endpoint in CONNECT and plays through it.

## Limits

- **IP admission.** Someone behind the same carrier-grade address as a peer
  who guesses the relay port can inject datagrams into that pair. Native
  datagrams carry nothing to authenticate. Natneg's cookie is not checked
  (game traffic does not carry it).
- **One pair at a time.** Each negotiation gets its own lease. A game whose
  host hands other players' addresses to each other inside game traffic
  would hand out relay endpoints of other pairs, which drop the traffic
  (unknown source). Such games need a packet rewriter (not implemented).
- **Relay on a player's address.** The advertised relay address must differ
  from players' public addresses, or a game that compares addresses may
  take the relay for a LAN peer.
- **Pool size.** At most 2048 ports (1024 pairs).

## Settings

| Config | Default | Meaning |
| --- | --- | --- |
| `Bind` | (required) | IPv4 address the pool binds |
| `Address` | (required) | Unicast IPv4 advertised in CONNECT |
| `First`, `Last` | (required) | Pool, 2 to 2048 unprivileged ports |
| `IdleTimeout` | 60 s | Idle lease end |
| `ConfirmTimeout` | 30 s | Unused lease end |

`Listen` binds the pool (fail fast at startup); `Run` forwards and sweeps
until its context ends, then closes the sockets and forgets the leases.

## Logging

- **Info:** `relay listening`, `relay lease opened` (pair, game, ports,
  peers' IPs), `relay lease confirmed` (both paths), `relay lease released`
  (reason `idle` or `unused`, packets, dropped).
- **Warn:** `relay capacity exhausted`.
- **Debug:** `relay packet dropped` (reason `too-large`, `no-lease`,
  `unknown-source`, `rate-limit`), `relay packet held`, `relay path learned`,
  `relay send failed`.

## Tests

| Suite | Covers |
| --- | --- |
| `tests/service/relay` | Configuration and modes; a symmetric pair; holding until the recipient sends; one carrier-grade address with endpoint-independent and symmetric mapping; unknown sources; capacity; unused and idle expiry with port reuse; stats |
| `tests/service/natneg` | The relay behind natneg's CONNECT, end to end |

`tests/support/nattest` (ported from Sol) simulates NATs on loopback: each
NAT owns a 127.0.0.N address with endpoint-independent or symmetric mapping
and open, address-dependent or port-dependent filtering.

## Retail tests

- Games accept relay endpoints in CONNECT and play through them (latency and
  packet rate within the rate limit): **observed** for Black Hawk Down (PS2),
  two players; still open for others and for more than two players (each
  joiner negotiates with the host separately, so each pair gets its own lease).
- No game compares the CONNECT address with its own public address or the
  peer's QR address.
- Games that keep playing after natneg's CONNECT_ACK send traffic at least
  every 60 s (idle expiry).

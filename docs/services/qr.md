# QR (query and reporting)

Package `internal/service/qr`. Index: [services](README.md). State:
[registry](registry.md).

## Role

Game servers register with the master on **UDP 27900** and keep their
listing fresh with heartbeats. A datagram whose first byte is `\` is QR
version 1 (text); anything else is version 2 (binary). The service also runs
upstream `qr.service`'s helpers: expiry, the prober, country codes and
client-message forwarding. QR and [SB](sb.md) share the master runtime and
its [registry](registry.md).

| Listener | Proto | Default | Purpose |
| --- | --- | --- | --- |
| `qr` | UDP | 27900 | Heartbeats (`Service.Handle`) |
| `qrprobe` | UDP | 16500 | Prober socket (`Service.ServeProber`); optional |

## QR version 2

Game to master: `type (1) | instance key (4) | body`. Master to game:
`FE FD | type (1) | instance key (4) | body`, except the availability reply.
The instance key is echoed byte for byte.

| Type | Direction | Body | Reply |
| --- | --- | --- | --- |
| 0x09 available | game -> master | gamename NTS | `FE FD 09` + status u32 BE: catalog availability (0 available, 1 unavailable, 2 temporarily unavailable); 0 for unknown games |
| 0x03 heartbeat | game -> master | server keys (key NTS, value NTS)... `00`; then player section and team section: row count u16 BE, key names NTS... `00`, values NTS row by row | challenge (0x01), error (0x04) or nothing |
| 0x01 challenge | game -> master | response NTS | 0x0A client registered, or error 0x04 |
| 0x08 keepalive | game -> master | none | 0x08 + Unix time u32 LE, only when registered |
| 0x07 client message ack | game -> master | message id u32 LE | none; stops resends |
| 0x01 challenge | master -> game | challenge NTS | |
| 0x04 add error | master -> game | code (1, always 1) + message NTS | |
| 0x0A client registered | master -> game | none | |
| 0x06 client message | master -> game | message id u32 LE + data | game acks with 0x07 |
| 0x00 query, 0x09 prequery IP verify | prober -> game | see [prober](#prober) | any reply of 6 bytes or more |

Heartbeat parsing: the first value of a repeated key wins; keys with empty
values are dropped; team keys end in `_t`, every other row key is a player
key (`player_`, `score_`, ...).

### Registration

`statechanged` (default 1) selects the path; the server is found by instance
key and source address (`IPINSTMAP`).

1. **New, resumed or `statechanged` 3.** The heartbeat needs a `gamename` key
   (`No gamename supplied`) naming a catalog game (`No such gamename`). The
   server gets the key `gamename:id:` (the ID of the server last at that
   address, or the next one), its keys and rows, `Deleted` set, and a fresh
   challenge. Reply: 0x01 challenge.
2. **Challenge response.** The response, cut to the expected length, must
   equal `gsmsalg(challenge, secret key, 0)` (`Invalid challenge response`;
   `Server not registered` when unknown). A deleted (pending) server becomes
   listed, its update count goes to 1 and a **new** event is announced. Reply:
   0x0A (also when it was already listed).
3. **Registered heartbeat.** Keys and rows are replaced; an **update** event
   is announced; no reply.
4. **`statechanged` 2.** The server exits: deleted, **del** event, no reply.

The challenge is 20 characters: 6 random alphanumerics, one hex digit
`8`-`f` when the game has `catalog.FlagQueryChallenge` (backend flag 128,
upstream `QR2_OPTION_USE_QUERY_CHALLENGE`) or `0`-`7` otherwise, one random
hex digit, then the sender's IPv4 address (8 upper-case hex digits) and port
(4). Implemented in `internal/protocol/qr2.NewChallenge`.

## QR version 1

Text in `\key\value` form, parsed with upstream KVReader rules
(`internal/protocol/kvreader`). Errors are never sent: upstream disabled
`\error\` replies because some games answer them with more errors.

| First key | From | Effect | Reply |
| --- | --- | --- | --- |
| `heartbeat` | heartbeat port | The value is the query port (0: the source port). Same paths as version 2, keyed by `QR1MAP`. New registrations get an 8-character challenge (old Unreal-engine games ignore more) and the expected response is cut to 8 | `\secure\<challenge>` when (re)registering, else `\status\`; sent to the query address and, if different, the source (Rogue Spear wants the first, THPS4 PS2 the second) |
| `validate` | query port | Challenge response. A pending server is listed (no event yet) | `\status\` to the query address; nothing when already listed |
| `echo` | either | Keepalive | `\echo\<value>` when registered |
| anything else | query port | A status reply: server keys and `name_N` player keys up to `\final\`; merged into the stored keys | none. The first one after validation announces **new**, later ones **update** |

## Helpers (upstream qr.service)

### Expiry

`Run` checks every 60 s (`Options.ExpireScan`) and marks servers without a
heartbeat or keepalive for 420 s (`ExpireIdle`: the 600 s key TTL minus the
180 s minimum TTL) deleted, announcing **del**. Servers are forgotten 600 s
(`TTL`) after their last heartbeat; until then a heartbeat resumes them under
the same ID.

### Prober

On a **new** event the prober sends, from its own socket, a full query
(`FE FD 00 00000000 FF 00 00 00`) or, for query-challenge games, a prequery
IP verify (`FE FD 09 00000000`), retrying every 5 s up to 3 times. A reply of
6 bytes or more from the server's address sets `AllowUnsolicitedUDP` and
`ICMPAddress` (as `ip:port`, upstream's form). SB then lists the server as
directly reachable (no NAT negotiation). Without `ServeProber` nothing is
probed and every server is listed for NAT negotiation.

**The probe must come from a second address.** A host behind an
address-restricted NAT accepts datagrams from any port of an address it has
sent to, and every host has sent its heartbeats to the master. A probe from
the master's address therefore gets through, and the server is listed as
directly reachable. Clients then query it cold, skip NAT negotiation, and
cannot join. ReOpenedSpy binds the prober to `REOPENEDSPY_QR_PROBER_IP` (default
`REOPENEDSPY_NATNEG_SECOND_IP`, else the bind address), and warns at startup
when that is the master's address. With a single address, games that
negotiate are still listed correctly: server browsing never lists a server
reporting `natneg` = 1 as directly reachable
([`REOPENEDSPY_SB_PREFER_NATNEG`](sb.md#reachability), default on with
natneg), so its clients negotiate and connect directly without a relay. Keep
the prober on for games without NAT negotiation (Dead Heat 2005, MOH Pacific
Assault): a probed reply is the only way their servers are listed as
joinable. `REOPENEDSPY_QR_PROBER_PORT=0` turns it off for every game.

Observed in a local test on 2026-12-11: Black Hawk Down (PS2) hosted in
PCSX2's Sockets network mode, which puts the PS2 behind PCSX2's own
address-restricted NAT, on the same PC as ReOpenedSpy. The probe from the
master's address was answered, so a second console's direct queries were
dropped. The joiner read 0 of 0 players ("THE SERVER IS FULL") and Find
Games listed nothing. With the prober off, the game negotiated through natneg
(`route: direct`) and joined. Upstream OpenSpy's qr.service probed from its
own host as well.

### Country codes

`Deps.Country` (`qr.CountryResolver`, optional) is asked for the country of
each new server's IP and fills the basic `country` field SB lists. Upstream
used a MaxMind GeoIP database; ReOpenedSpy adds no dependency, so the lead or an
operator can plug one in. It runs with `Runtime.Mu` held and must answer
from memory.

### Client messages

`SendClientMessage(from, to, data)` (caller holds the master `Runtime.Mu`;
`ClientMessage` takes it itself) finds the server last registered at `to`
and sends 0x06 with a random 32-bit id from the socket the server reports
to. Unacknowledged messages are resent every 2 s (`MessageResend`) up to 3
times (`MessageRetries`). SB's send-message request uses it; server browsers
send NAT negotiation init packets (`FD FC 1E 66 6A B2 ...`) this way.

## Logging

`info`: `server registered` (listed), `server exited` (statechanged 2),
`server expired`, `heartbeat refused` and `challenge refused` with the reason.
`debug`: every packet, probes and client messages (sizes only, never
contents). Challenges and responses are never logged.

## Registration

A QR2 server registers with a heartbeat; the master answers with a
challenge, and the server is listed once its answer matches. While that
challenge is unanswered, a repeated heartbeat is sent the same challenge
again rather than a new one: Black Hawk Down (PS2) was observed in production
sending a second heartbeat just before its answer, and a fresh challenge made
the answer fail with "Invalid challenge response", which ends hosting.
Upstream regenerates the challenge (`qr/tasks/Heartbeat.cpp`); this is a
deliberate difference.

## Upstream

Ported: `openspy-core/code/qr/server/*` (driver, v1 and v2 handlers),
`qr/tasks/*` (Heartbeat, ValidateServer, Keepalive, ClientMessageAck,
GetGameInfo, Handle_QRMessage, shared), `core/OS/gamespy/gsmsalg.cpp`, and
`qr.service/src` (ServerExpirationHandler, ServerProber, ServerGroupUpdater,
CountryCodeAssigner, ClientMessageForwarder, managers). Intentional
differences:

- **Availability** answers the catalog's `disabledservices`. Upstream looked
  the game up but never copied it into the reply, so it always answered 0.
- **Version 2 heartbeats replace** the stored keys and rows. Upstream merged
  (`HMSET`), so cleared keys and departed players lingered up to 10 minutes;
  its unused `Heartbeat_ClearExistingKeys` request shows the intent. Version 1
  status replies still merge, as they may span several datagrams.
- **Events after replies**: a task's event is published once the reply is
  sent (upstream's AMQP delivery was asynchronous too).
- The heartbeat throttle (`CheckServerKey_HasRecentHeartbeat`) is disabled
  upstream (`#if 1 return false`) and was not ported.
- Multi-instance fields (`driver_hostname`, `driver_address` as text) are gone:
  the server record keeps its QR socket.
- `numservers` for groups is computed by SB from the registry instead of
  qr.service's `ServerGroupUpdater` counters (see [registry](registry.md)).
- The country assigner runs synchronously through a hook instead of a GeoIP
  goroutine.

## Retail tests

- QR2 registration, keepalive and exit with a retail QR2 game (any
  GameSpy SDK title), including a query-challenge game (bf2142).
- QR1 registration end to end (`\secure\` to both ports, `\validate\`,
  `\status\` reply) with a QR1 game such as Rogue Spear or THPS4 PS2.
- A game reacting to the availability reply for an unavailable title (upstream
  always answered available).
- Client message delivery and ack with a game behind NAT (NAT negotiation
  started from a server browser).
- Whether the prober's reply detection lists servers correctly for games that
  need direct connections (Dead Heat 2005, MOH Pacific Assault).

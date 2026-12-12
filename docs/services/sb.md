# SB (server browsing)

Package `internal/service/sb` (filter language in `internal/service/sb/filter`).
Index: [services](README.md). State: [registry](registry.md).

## Role

Game clients fetch server and lobby-group lists here. SB reads the servers
[QR](qr.md) registered, in the shared master runtime, and pushes changes to
version 2 clients that ask for them.

| Listener | Proto | Default | Protocol |
| --- | --- | --- | --- |
| `sb1` | TCP | 28900 | Version 1, text (`Service.V1()`) |
| `sb2` | TCP | 28910 | Version 2, binary (`Service.V2()`) |

Both close a connection idle for 30 s (`Options.IdleTimeout`).

## Version 1

1. On connect the server sends `\basic\\secure\<6 alphanumerics>`.
2. The client sends `\gamename\<name>\...\enctype\<n>\validate\<v>\final\`.
   `v` must equal `gsmsalg(challenge, secret key, enctype)` (enctype 1 and 2
   are gsmsalg variants). Errors: `Invalid source gamename`, `Validation
   error`.
3. The client sends `\list\<mode>\gamename\<target>\where\<filter>\final\`
   (`gamename` defaults to the source game). Without a validated game:
   `No source gamename registered`.
4. The server answers and closes.

Input is split on `\final\` across reads, as upstream's `on_stream_read`
did (including its quirks: a leading `\queryid\x\` and a CRLF are skipped, a
stray `\basic\` before validation is dropped for James Bond Nightfire, and
text without `\final\` is handled at once and also kept for the next read).
More than 5,000 buffered bytes close the connection.

| Mode | Response |
| --- | --- |
| `cmp` | 6 bytes per server (IPv4, port BE), then `\final\` |
| other or empty | `\ip\a.b.c.d:port` per server, then `\final\` |
| `info2` | `\fieldcount\N\ip\k1\k2...` (every key any listed server has, `ip` first), then each server's values `\v...` (backslashes in values become `.`), then `\final\` |
| `groups` | `\fieldcount\8\groupid\hostname\numplayers\maxwaiting\numwaiting\numservers\password\other`, then per group the eight values, `other` carrying every other key as `\x01key\x01value`, then `\final\` |

Errors are plain text, `\fatal\1\error\<message>`, and close.

Encryption (`enctype`):

| Enctype | Behavior |
| --- | --- |
| 0 | Plain |
| 1 | The whole response is held and sent at the end, encrypted: `internal/protocol/enctype1` (58-byte header: u32 BE total length, 42, 218, 13 random, 16 key bytes as indexes into the enctype 1 table, 1 random, 4-byte encshare seed, 18 random; then data) |
| 2 | After validation the first packet starts with `13 ^ 0xEC` and 13 random key bytes XOR the secret key; everything after is `internal/protocol/enctype2` (GameSpy C Engine SDK cipher) |

## Version 2

Client messages: `length u16 BE (including itself) | type | body`, at most
1,024 bytes of body. Server messages are encrypted (below); pushed messages
carry the same length prefix, list responses do not.

| Type | Request | Body |
| --- | --- | --- |
| 0 | Server list | protocol version (1), encoding version (1), game version (u32), target gamename NTS, source gamename NTS, client challenge (8), filter NTS, fields NTS (`\k1\k2`), options u32 BE, [alternate source IP (4) if option 8], [max results u32 BE if option 128] |
| 1 | Server info | IPv4 (4), port u16 BE |
| 2 | Send message | IPv4 (4), port u16 BE, data (forwarded to the game server through QR) |
| 3 | Keepalive reply | ignored (resets the idle timer) |
| 4, 5 | Map loop, player search | logged, unsupported (as upstream) |

List options: 1 send fields for all, 2 no server list, 4 push updates, 8
alternate source IP, 32 send groups, 64 no list cache, 128 limit results.

Errors are plain text and close: `No from gamename`, `No for gamename`,
`Invalid source gamename`, `Invalid target gamename`.

### Encryption

The first message after the source game is known starts with a plaintext
header: `10 ^ 0xEC`, 10 random bytes (bit 0x80 of the second byte set when
the source game has `catalog.FlagQueryChallenge`, cleared otherwise),
`25 ^ 0xEA`, 25 random bytes (server challenge). The key is the client's
8-byte challenge mixed with the secret key and server challenge
(`enctypex.ListKey`); everything after the header is GOACrypt
(`internal/protocol/enctypex`). Before the game is known (an info request
first) upstream encrypted with a zeroed state, which leaves bytes unchanged;
ReOpenedSpy does the same.

### List response

`requester IPv4 (or the alternate source IP) | target query port u16 BE`.
With option 2 that is all. Otherwise:
`field count (1) | per field: type 0, name NTS | popular values (0) | entries | 00 FF FF FF FF`.

Each entry (upstream `sendServerData`):

| Field | When |
| --- | --- |
| flags (1) | always: 1 unsolicited UDP (the prober got a reply, unless [preferring NAT negotiation](#reachability)), 2 private IP (`localip0` key), 4 connect negotiate (`natneg` = 1 and not 1), 8 ICMP IP (prober address), 16 non-standard port, 32 non-standard private port (`localport` differs), 64 keys, 128 full rules |
| IPv4 (4) | always (a group's is its group ID, BE) |
| port u16 BE | flag 16 (port differs from the game's query port) |
| private IPv4 (4) | flag 2 |
| private port u16 BE | flag 32 |
| ICMP IPv4 (4) | flag 8 |
| per requested field: `FF`, value NTS | flag 64 (in pushes the `FF` is omitted) |
| key NTS, value NTS ... players `name<N>`, teams `name<N>`, `00` | flag 128 |

Servers marked unsolicited UDP are listed without keys unless the request
had option 1 or 32 (games without NAT negotiation, Dead Heat 2005 and MOH
Pacific Assault, need this). Servers come in ID order, groups in the byte
order of `gamename:groupid:`.

Keys a list sees: the requested fields, the filter's variables, `localport`,
`localip0`, `natneg`, the assigned `country` (a server's own `country` key
wins when requested) and `backend_id` (the registry key). Info requests and
pushes see every key.

### Reachability

Flag 1 tells the client it may query and join the server directly; without
it, a server reporting `natneg` = 1 gets flag 4 and the client negotiates
through [natneg](natneg.md). Upstream set flag 1 whenever the [QR
prober](qr.md#prober) got a reply. **ReOpenedSpy deviates**: with
`Options.PreferNatNeg` (`REOPENEDSPY_SB_PREFER_NATNEG`, default on when the
natneg service runs in the same process, since a listing for negotiation
needs a negotiator; set it for a natneg instance elsewhere) a server
reporting `natneg` = 1 never gets flag 1, so every pair of a game that can
negotiate does, and natneg chooses the direct path or the
[relay](relay.md) for them. Servers without `natneg` keep upstream's
behavior, since flag 1 is the only way their clients connect.

Why: a reply to the prober shows only that the host admits the prober's
address. A host behind an address-restricted NAT (PCSX2's Sockets mode, some
routers) admits the master's address, so the probe says "reachable" while
other players are dropped. Observed 2026-12-11 with Black Hawk Down (PS2):
the joiner queried the host directly, got no answer, read 0 of 0 players
("THE SERVER IS FULL") and Find Games listed nothing. Listed for negotiation,
the same pair joined directly (natneg `route: direct`). Negotiating with a
host that is in fact open still connects directly and costs about a second.

### Push updates

After a list request with option 4, new and updated servers of the target
game that match the filter are pushed as `02 | entry` (requested fields,
no `FF`), and deleted ones as `04 | IPv4 | port u16 BE`. Pushes and info
replies always carry the port: upstream loaded those servers without the
game's query port.

Server info replies are `02 | entry` with full rules (all keys, players,
teams) for a listed server; nothing for an unknown one.

Every 15 s (`Options.Keepalive`) the server sends `03 03` (length-prefixed);
the client echoes it.

## Filter language

`internal/service/sb/filter` ports `serverbrowsing/filter/CToken.cpp`:
variables (`[A-Za-z0-9._]`), integers, quoted strings, `= == != <> < <= >
>= and && or || not ! like is null + - * / ( )`, precedence `or` < `and` <
comparisons < `not`, `+`, `-` < `*`, `/`, evaluated on a stack. A key the
server lacks reads as 0; an all-digit value is an integer, any other a
string. Upstream quirks kept for compatibility:

- Keywords match case-insensitively at any token start, so a variable
  starting with `is`, `or`, `and`, `not`, `null` or `like` splits (`isdedicated`
  reads as `= dedicated`).
- `like` uses `%` for any run and `?` for one byte, ignores case, and `_` in
  the pattern matches a space.
- With a string operand, `>=` and `<=` compare lengths (right operand first),
  `<` and `>` are always true, and `and`/`or` with non-integers are true.
- A float literal repeats the previous token; arithmetic is 32-bit and wraps;
  dividing by zero yields a value every comparison treats as true.
- An unclosed `(` stays in the expression and the filter matches nothing.

## Logging

`info`: `server list requested` (target, source, filter, mode or options) and
`server list refused`. `debug`: other requests, validation, send-message
sizes (never contents).

## Upstream

Ported: `openspy-core/code/serverbrowsing/server/*` (V1Peer, V2Peer, SBPeer,
SBDriver, sb_crypt, gutil, enctype1_*, enctype_shared), `tasks/*`
(GetServers, GetGroups, GetServerByIP, GetServerByKey, SubmitData,
GetGameInfo*, HandleServerEventMsg) and `filter/*`. Intentional differences:

- **Max results** are read big-endian (the SDK sends `htonl`). Upstream read
  them little-endian, which turned any small limit into "no limit".
- **`info2` ip field** has the real port; upstream printed it byte-swapped.
- **Responses are built in one pass**; upstream streamed Redis scans of 50
  servers, which also made `info2` field lists and limits per chunk.
- **Unknown gamename case**: games are looked up case-insensitively by
  catalog ID (see [registry](registry.md)).
- **Push keys**: upstream's key table was commented out, so no `PUSH_KEYS`
  message was ever sent; `Options.PushKeys` sends the catalog's default keys,
  off by default.
- **numwaiting** was never filled upstream; the optional `Deps.Waiting` hook
  can provide it (for example from peerchat group channels).
- The ICMP address keeps upstream's encoding: the prober stored `ip:port`,
  `inet_addr` rejected it, so flag 8 carries 255.255.255.255.
- Hacker patches compiled out upstream (`HACKER_PATCH_*`) were not ported.
- Version 1 game lookups are synchronous; packets after `\list\` in the same
  read are ignored, as upstream queued them behind a lookup that never ran.

## Retail tests

- With `PreferNatNeg`, games other than Black Hawk Down negotiate with hosts
  that are directly reachable (a behavior upstream never asked of them).

- Version 2 list, push, info and send-message with a retail SDK game,
  including decryption of the header and stream.
- A game using the result limit (option 128), now honored.
- Version 1 `cmp`, `info2` and `groups` with enctype 0, 1 and 2 against a
  retail GameSpy Arcade-era client.
- Group lists (send groups) for a lobby game such as THPS (PS2).
- Whether any client relies on the ICMP flag carrying a real address.

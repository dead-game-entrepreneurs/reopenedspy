# UT master server (utmaster)

Packages `internal/service/utmaster` (service) and `internal/protocol/unreal`
(wire format). Per-game data: `internal/games/ut2004`, `internal/games/ut2003`
([game notes](../games/ut2004/README.md)).

## Role

Unreal Tournament 2003 and 2004 do not use GameSpy for their own server
browser; they speak Epic's Unreal master-server protocol over TCP. One
listener serves two kinds of connection, chosen by the client name the game
sends in its challenge reply:

- **Game servers** (`UT2K4SERVER`, `SERVER`) register with heartbeats and
  receive the package-version list and a stats/match ID.
- **Game clients** (`UT2K4CLIENT`, `CLIENT`) fetch the server list, the MOTD
  or community news, then the master closes the connection.

The service runs in its own runtime (`utmaster`) with in-memory state only.

| Listener | Port | Proto |
| --- | --- | --- |
| master | 28902 (`utmaster.DefaultPort`) | TCP |

There is no UDP side: upstream has no UDP listener, and the master-to-server
heartbeat request (message 0, which would make the server send UDP
heartbeats for port detection) is commented out upstream.

## Wire format

All integers are little-endian. Read from upstream `UTPeer.cpp` and
`code/core/OS/Buffer.cpp`.

- **Frame.** u32 body length, then the body. Every message in both directions
  is one frame. Inbound frames over 64 KiB close the connection; a zero-length
  frame is skipped.
- **Compact index.** Byte 0: bit 7 sign, bit 6 "more", bits 0-5 value; each
  following byte: bit 7 "more", bits 0-6 value; the fifth byte is taken
  whole. `930` is `62 0e`.
- **FString.** Compact length counting the trailing NUL, then the bytes and
  the NUL. The master always writes ANSI strings. Reading drops a final NUL;
  a negative length means that many UTF-16LE code units (see
  [differences](#intentional-differences)); a length past the end of the
  frame reads as "" and consumes only the length.
- **Colour codes.** Heartbeat strings are read with colour codes removed:
  0x1B followed by three colour bytes.
- **Short reads.** As upstream's buffer, reading past the end of a frame
  yields zero values instead of an error.

## Connection flow

`version` is the build the client reports; builds of 3000 and later are
UT2004 ("modern"), older ones UT2003.

1. **S→C challenge.** On connect: FString `"111111111"` (fixed upstream;
   `Options.Challenge`).
2. **C→S challenge reply.**
   - FString CD key hash, FString CD key response (hex MD5 of the CD key,
     and of the CD key followed by the challenge, per os-serverlist-sync's
     `UTMSServerListEngine.go`), FString client name, u32 version.
   - If modern or a client mapping: u8 OS (+3). Otherwise (UT2003 server):
     u32 and u8, both ignored.
   - FString language.
   - Modern server: u32 stats ID, u8 "UTAN bans disabled". Modern client:
     u32 GPU device ID, u32 GPU vendor ID, u32 CPU cycles, u8 CPU.
   - **The CD key fields are not checked**, as upstream. They are never
     logged.
3. **S→C result.**
   - Unknown client name: FString `"DENIED"`, then close.
   - Otherwise FString `"APPROVED"`, followed by u32 3 for a modern game
     client (meaning unknown upstream).
   - Modern clients and all servers move to step 4; UT2003 game clients go
     straight to requests.
4. **C→S approval reply** (one frame, contents depend on the mode):
   - Game client: ignored (os-serverlist-sync sends 34 bytes); the master
     answers FString `"VERIFIED"`.
   - Game server (uplink info): u32 behind NAT, u32 GameSpy uplink enabled
     (logged at debug). The master first sends **detected ports**: u8 1, then
     for modern builds u32 120, u32 7778, u32 7777, u32 7787, for UT2003 u8 0,
     u32 7777. These are hard-coded upstream ("TODO: make this actually
     work"); `Options.GamePort` moves the base.
5. **Requests.** Each frame starts with a u8 request ID. An unknown ID closes
   the connection (upstream logs "unhandled request type").

### Game-server requests

| ID | Name | Body | Reply |
| --- | --- | --- | --- |
| 1 | Heartbeat | below | none |
| 2 | Stats update | FString stats data | none (logged at debug by size only) |
| 4 | Packages version | u32 version | match ID, then package data |

**Heartbeat** (`handle_heartbeat.cpp`): compact count of FString client IPs;
u32 unknown; FString address (ignored); u32 game port; u32 unknown; FString
hostname, level, game group; u32 players, u32 max players, u32 unknown; for
modern builds u32 unknown and FString bot level; compact count of
(FString key, FString value) rules, where key `mutator` adds to the mutator
list; compact count of players, each u32 ID (build 2226 adds a u32), FString
name, u32 ping, u32 score, u32 stats ID. The server's address is the TCP
peer's IP with the heartbeat's game port. Players are parsed and discarded,
as upstream (it never stored them).

**Match ID** (message 3): u8 3, u32 stats ID. The stats ID is 1234 unless a
modern server sent a non-zero one; a server that sent 0xFFFFFFFF gets no
match-ID message.

**Package data** (message 4), only if some package's version is greater than
the server's: u8 4, compact count, then per package FString GUID, FString
MD5, u32 version. UT2004's list has 930 packages (versions 29, 38, 48).

### Game-client requests

| ID | Name | Body | Reply, then close |
| --- | --- | --- | --- |
| 0 | Server list | filters | list header and one frame per server |
| 1 | MOTD | none | FString MOTD, plus u32 0 for modern builds ("non-zero = update button clickable" upstream) |
| 3 | Community data | u32 version | community MOTD, newer entries, end |

**Server list request**: u8 filter count (signed upstream: 128 and more mean
none), then per filter FString key, FString value, u8 query type (0 `==`,
1 `!=`, 2 `<`, 3 `<=`, 4 `>`, 5 `>=`, 6 disabled; `MasterServerClient.uc`
via upstream `tasks.h`).

**Server list reply** (`handle_serverlist.cpp`):

- Header frame: u32 server count, u8 1.
- One frame per server: 4 IP bytes in address order, u16 game port, u16 query
  port (game port + 1), FString hostname, level, game group, u8 players, u8
  max players, then:
  - modern builds: u32 flags, FString bot level;
  - build 2226: nothing more;
  - older builds: u8 flags.

Only servers of the client mapping's game are listed, ordered by
registration. IPv6-registered servers are not listed (the format has 4 IP
bytes).

**Flags.** Builds above 3000:

| Bit | Meaning |
| --- | --- |
| 0 | rule `GamePassword` = `True` |
| 1 | rule `GameStats` = `True` |
| 2 | server build = the client mapping's latest version |
| 3 | rule `ServerMode` = `non-dedicated` |
| 4 | mutator `MutInstaGib` |
| 5 | standard server (always set; upstream's check is disabled) |
| 6 | mutator `MutUTClassic` |

Builds up to and including 3000: bit 6 password, 5 stats, 4 latest build,
3 non-dedicated, 2 InstaGib.

**Community data** (`handle_community_data.cpp`): frame u8 0, FString
community MOTD; per community entry whose version is greater than the
client's (signed compare), one frame of three records u8 1, u32 index
(0 name, 1 description, 2 URL), u32 entry version, FString text; then
frame u8 2.

### Filters

Each registered server carries upstream's custkeys hash
(`PerformHeartbeat.cpp`): `gamename`, `hostname`, `mapname`, `gametype`,
`botlevel`, `numplayers`, `maxplayers`, every heartbeat rule (including
`ServerVersion`, set to the server's build), then the filter keys
`currentplayers`, `category` (bot level), `freespace` (`1`/`0`),
`nomutators` (`true`/`false`), `standard` (`true`), `nobots` (`true` unless
rule `MinPlayers` is non-zero), `transloc`, `weaponstay`, `stats`,
`password` (from rules `Translocator`, `WeaponStay`, `GameStats`,
`GamePassword`, default `False`).

A filter is evaluated as upstream `filterPropertyMatches`
(`PerformListServers.cpp`), quirks included:

- A key the server does not have (exact case) **matches**.
- `==` and `!=` compare case-insensitively as strings; the other operators
  compare C `atoi` values.
- Key `mutator` is never present (mutators are not stored as a key), so
  mutator filters match every server.
- Key `nomutators` compares as "equal" only when the server **has**
  mutators, so `nomutators == true` lists servers with mutators. Kept for
  compatibility; listed under [retail tests](#retail-tests).
- Query type 6 (or any unknown type) on a present key excludes the server.

## State

- **Servers** by address (peer IP, game port): ID (process-wide sequence
  from 1, like upstream's `QRID`), key `<gamename>:<id>:`, fields above,
  first and last heartbeat time. A heartbeat for a known address updates
  it.
- A server is removed when the connection that last registered it closes,
  when that connection heartbeats a different port, or 500 s after its last
  heartbeat (`Options.Expiry`, upstream's Redis `EXPIRE`; `Run` sweeps every
  30 s).
- Connections idle for 120 s are closed (upstream `UTMASTER_PING_TIME`).

## Interactions

- **Catalog.** Each client mapping's game ID resolves to a catalog gamename
  (837 `ut2004`, 634 `ut2`); mappings with unknown IDs are dropped at start.
- **GameSpy server browsing.** Upstream wrote UT servers into the QR Redis
  database (`<gamename>:<id>:` hash and `custkeys`, `IPMAP_` entry, `ZADD
  <gamename>`) and sent `\new\`, `\update\`, `\del\` events on the
  `openspy.master` exchange, so SB clients asking for `ut2004` saw them, and
  utmaster's list read the same zset, so QR-registered `ut2004` servers also
  appeared in UT clients' lists. Here utmaster keeps its own list. The
  optional `Deps.Publisher` hook (`ServerUpdated(Listing, created)`,
  `ServerRemoved(Listing)`) carries exactly what upstream wrote (key, ID,
  gamename, game ID, address with game port, custkeys, mutators) so the lead
  can mirror UT servers into the QR registry. It is called with utmaster's
  `Runtime.Mu` held, so the implementation may take the QR runtime's lock
  but must never call back into utmaster (lock order utmaster → QR). The
  reverse direction (QR servers in UT lists) is not implemented.
- **Stats.** `Report` lists each server as a lobby of its game: state
  `playing` with players, else `waiting`; players, max players, game type
  (game group), map; attributes `bot_level`, `password`, `game_stats`,
  `dedicated`, `server_version`, `mutators` (count). No hostnames or
  addresses.

## Logging

- `info`: `utmaster client identified` (client name, game, build, OS,
  language, server mode), `utmaster server registered`, `utmaster server
  removed` (reason: disconnected, port changed, game changed, expired),
  `utmaster server list` (filters, count).
- `debug`: heartbeats, uplink info, packages version, stats update size.
- Never logged: CD key hash and response (upstream logged both), stats
  update contents, player names.

## Upstream

Ported from `openspy-core/code/utmaster`: `main.cpp` (configuration
loading), `server/UTPeer.cpp` (framing, compact index, FString, dispatch),
`server/UTDriver.cpp` (client mapping lookup), `server/UTServer.cpp`,
`server/commands/handle_challenge.cpp`, `handle_uplink_info.cpp`,
`handle_heartbeat.cpp`, `handle_stats_update.cpp`,
`handle_packages_version.cpp`, `handle_motd.cpp`,
`handle_community_data.cpp`, `handle_serverlist.cpp`, `tasks/tasks.cpp`,
`tasks/PerformHeartbeat.cpp`, `tasks/PerformListServers.cpp`,
`tasks/PerformDeleteServer.cpp`, `tasks/PerformInternalLoadGameData.cpp`;
configuration `docker-support/utmaster.xml` (now Go data, see the game
notes). The CD key hash formula comes from
`os-serverlist-sync/src/Engines/UT2K/UTMSServerListEngine.go`.

Upstream persisted nothing beyond the Redis QR records (500 s expiry).
Stats updates were only logged; no match IDs were generated (always the
server's own ID or 1234).

### Intentional differences

- **Stream framing.** Upstream parsed only the first frame of each TCP read
  and dropped the rest ("XXX: handle stream"); every frame is handled here.
- **Server list fields.** Upstream's `LoadServerCustomKeys` incremented its
  index twice per loop, so map name, bot level, max players (left
  uninitialised), `GameStats` and `ServerMode` were never loaded for the
  list. The real values are sent here.
- **Removal.** Upstream marked a disconnected server `deleted` but left it
  in the zset, so UT clients kept seeing it until the 500 s expiry, and a
  re-registration got a new ID alongside the stale one. Here it is removed at
  once. A port change by the same connection also removes the old entry, and
  each heartbeat rebuilds the custkeys instead of merging into the old hash.
- **Port 0.** A heartbeat with game port 0 is ignored; upstream stored it and
  dropped it at the next list request without listing it.
- **Compact index sign.** Upstream doubled a negative compact index instead
  of negating it, which read a UTF-16 FString as raw bytes with embedded
  NULs. Negative lengths are decoded as UTF-16LE here and kept as Latin-1,
  with other characters replaced by `?`.
- **Malformed colour codes** cannot read past the string's end.
- **Counts.** Negative or oversized element counts in a heartbeat stop at the
  end of the frame instead of looping.
- **Logging.** No CD key material, stats data or player names.
- **MOTD source.** Texts come from Go defaults overridable by settings
  instead of files named in the XML.

### Not ported

- `os-serverlist-sync`'s UT2K engines (`UTMSServerListEngine.go`,
  `UT2KQueryEngine.go`). The list engine logs into another UT master as a
  game client (CD key, client name, build, OS, language, hardware IDs from
  its JSON settings), sends a list request with no filters and reads each
  server's IP and query port (it skips the game port). The query engine then
  sends each server a UDP query: u32 big-endian version (128 UT2004, 121
  UT2003) and u8 0 (basic info), and parses the little-endian reply: u32
  version, u8 type, u32 server ID, FString address, u32 game port, u32 query
  port, FString hostname, map, game type, u32 players, u32 max players, u32
  unknown, and for UT2004 u32 unknown and FString bot level. It adds
  `freespace`, `currentplayers`, `standard=true`, `nomutators=false` and
  hands the keys to the sync tool's output (the QR registry), addressed at
  the reply's source port minus one. Porting it would mean a background
  importer that writes into whichever registry the lead chooses; it is a
  separate tool upstream and not needed to run the master.

## Retail tests

All behavior here is read from upstream code; none has been checked against
a retail game in ReOpenedSpy.

- UT2004 (build 3369) client: login, `VERIFIED`, server list with and
  without filters, MOTD, community news.
- UT2004 dedicated server: registration, detected-ports reply accepted,
  package list accepted (930 entries in one frame of about 70 KB).
- UT2003 (2225) client and server, including the UT2003 flag layout.
- Meaning of the u32 3 after `APPROVED`, the detected-ports values and the
  34-byte client verification frame.
- Which filters the UT2004 browser sends for "no mutators" and "no bots", and
  whether upstream's `nomutators` and `mutator` quirks hide the expected
  servers.
- Whether servers stay connected past the 120 s idle limit between
  heartbeats.
- Non-Latin-1 hostnames (negative FString lengths).

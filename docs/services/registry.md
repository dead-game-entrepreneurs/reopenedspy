# Server registry

Package `internal/service/registry`. Index: [services](README.md).

## Role

Upstream's QR, SB and qr.service shared game-server state through Redis
(database `ERedisDB_QR` for servers, `ERedisDB_SBGroups` for groups) and
announced changes over RabbitMQ (`openspy.master` exchange, routing key
`server.event`). ReOpenedSpy keeps that state in memory in one `Registry`, shared
by the [QR](qr.md) and [SB](sb.md) services in the **master** runtime and
guarded by its `Runtime.Mu`. Nothing is persisted: servers re-register within
a heartbeat interval after a restart.

## State

| Upstream Redis | Registry |
| --- | --- |
| Hash `gamename:id:` (`gameid`, `id`, `wan_ip`, `wan_port`, `qr_port`, `instance_key`, `deleted`, `num_updates`, `challenge`, `country`, `allow_unsolicited_udp`, `icmp_address`, `driver_address`) | `Server` fields (`Game`, `ID`, `Addr`, `From`, `InstanceKey`, `Deleted`, `Updates`, `Challenge`, `Country`, `AllowUnsolicitedUDP`, `ICMPAddress`, `Conn`) |
| Hash `gamename:id:custkeys` | `Server.Keys` |
| Hashes `gamename:id:custkeys_player_N`, `..._team_N` | `Server.Players`, `Server.Teams` (rows; a row with no non-empty value ends the list, as upstream's `EXISTS` scan did) |
| `IPMAP_ip-port` | `ByAddr` / `SetAddr` |
| `IPINSTMAP_instancekey-ip-port` | `ByInstance` / `SetInstance` |
| `QR1MAP_ip-port` | `ByQR1` / `SetQR1` |
| Counter `QRID` | `ServerID` (reuses the ID of the server last at that address, as `TryFindServerID` did) |
| Sorted set per gamename (score = ID) | `Servers(gameID)`, ordered by ID |
| Key TTL (600 s, refreshed by heartbeats and keepalives) | `Server.LastHeartbeat` and `Purge(now, ttl)` |
| Group hashes `gamename:groupid:` and their `numservers` counters | The catalog's groups plus `GroupServers(gameID, groupID)` |

The server key keeps upstream's form, `gamename:id:` with the gamename as the
heartbeat spelled it; SB sends it as the `backend_id` key.

## Events

`Publish(kind, server)` replaces the `server.event` messages `\new\key`,
`\update\key` and `\del\key`. Annotators (`Annotate`) run first, then
listeners (`Subscribe`):

| Subscriber | Kind | Effect |
| --- | --- | --- |
| QR country assigner (annotator) | new | Sets `Country` through the optional `qr.CountryResolver` |
| QR prober | new | Queries the server ([QR](qr.md#prober)) |
| SB version 2 push | new, update, del | Push messages to listening clients ([SB](sb.md#push-updates)) |

Upstream's subscribers read the server from Redis when the message arrived;
here they read the record at publish time, after the reply to the game.

## Stats

`Report` (also `qr.Service.Report`) lists every server that is not deleted
as a hosted game of its catalog game: ID `server-<id>`, players from
`numplayers`, maximum from `maxplayers`, game type from `gametype`, map from
`mapname`, state `playing` when `gamemode` contains "playing" (such as
`closedplaying`), otherwise `waiting` (such as `openstaging`), attribute
`version` from `gamever` and `password` (false for an empty value, `0`,
`false` or `no`, in any case; true otherwise) from `password` or `haspass`. A server whose `gamemode` is `exiting` is
left out. Its players count as in a game. Hostnames, player rows, other keys
and addresses are never reported. Games that send their map or mode as
numbered keys (Midnight Club 3: `city`, `type`) report neither until the
numbers are matched to names in a retail test ([retail tests](../retail-tests.md)).

## Upstream

Ported from `openspy-core/code/qr/tasks/*.cpp` (the Redis layout),
`serverbrowsing/tasks/GetServers.cpp`, `GetGroups.cpp`,
`qr.service/src/Server/*.go` and `openspy-web-backend/.../GroupRepository.cs`
(group hashes). Differences:

- Servers are grouped by catalog game ID. Upstream added servers to a sorted
  set named after the catalog gamename but SB scanned the lower-cased
  requested name, so the 223 catalog games with capitals in their gamename
  could never be listed.
- Index entries live as long as their server; upstream expired each Redis
  key separately (all with the same 600 s TTL).
- `numservers` is counted live from listed servers with a matching `groupid`
  key; upstream kept counters (`groupid_set`) updated by events and resynced
  every 300 s.

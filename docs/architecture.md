# Architecture

ReOpenedSpy revives GameSpy's online services (and EA's FESL and the Unreal
Tournament master server, which OpenSpy also ran) for unmodified game
clients. It is a Go port of [OpenSpy](https://github.com/openspy)
([what was ported](upstream.md)), laid out like the operator's other revival
servers (Tubisoft, Sol, Quetzal, AngelWare, Rei Nation): one process, shared
services that depend on each other through small interfaces, and per-game
code only where a game needs it.

## Why it differs from Tubisoft and Sol

Those servers run one runtime per title, each on its own block of ports.
GameSpy games share well-known ports (27900, 28910, 29900, ...) and name
themselves inside the protocol with their *gamename*. So ReOpenedSpy runs one set
of listeners for every game, groups services into runtimes by the state they
share, and keeps the games themselves as data: the embedded
[catalog](../internal/catalog) of 2,816 games and 1,766 lobby groups,
converted from OpenSpy's Gamemaster database ([list by platform](games.md)). Code under
`internal/games/<slug>` exists only for games with their own listeners or
quirks: Battlefield 2142 (FESL), UT2003/UT2004 (master server clients), and
the stats and news of Black Hawk Down and Mortal Kombat: Armageddon (PS2).

## Process

`cmd/reopenedspy` loads the configuration (`internal/app`, `REOPENEDSPY_*` variables),
the catalog and PostgreSQL (`internal/storage`, migrations applied at start)
and runs `internal/server`, which:

1. creates the one **accounts** service (`internal/service/accounts`) that
   every sign-in path shares: users, profiles, password checks, GP proofs,
   pre-auth tickets and sessions;
2. builds each enabled runtime (below), its services and their adapters
   (`internal/server/adapters.go` fits accounts and storage to each
   service's own interface);
3. binds every listener, then serves them all, plus a loopback HTTP listener
   for `GET /healthz` and `GET /api/v1/stats` ([stats API](stats-api.md)).

## Runtimes

A runtime (`service.Runtime`) is one group of services sharing one state
lock, `Runtime.Mu`.

| Runtime | Services | Shared state |
| --- | --- | --- |
| `master` | [QR](services/qr.md), [server browsing](services/sb.md) | the [registry](services/registry.md) of game servers |
| `natneg` | [NAT negotiation](services/natneg.md), [relay](services/relay.md) | sessions and relay leases |
| `presence` | [GP](services/gp.md), [search](services/search.md) | online profiles, status, buddy notifications |
| `gstats` | [gstats](services/gstats.md) | sessions (data is in PostgreSQL) |
| `cdkey` | [CD key](services/cdkey.md) | none |
| `chat` | [peerchat](services/peerchat.md) | users, channels, keys |
| `fesl-bf2142` | [FESL](services/fesl.md) | sessions |
| `utmaster` | [UT master](services/utmaster.md) | UT servers, mirrored into the registry |
| (HTTP) | [web services](services/web.md) | none (storage only) |
| (goroutine) | [snapshot stats](services/snapstats.md) | a queue of completed snapshot IDs (pushed by gstats without its lock) |

- **When the lock is held.** Handlers, UDP handlers, background loops and
  close hooks run with their runtime's lock held.
- **When it is released.** Only around storage calls (`Session.Storage`,
  `Session.Unlocked`) and socket writes. Handlers re-check state after one.
- **Across runtimes.** The accounts service has its own mutex and never
  takes a runtime lock. The UT master publishes into the master registry
  (lock order utmaster then master; master never calls back).
- **Bounded output.** Each TCP connection has a bounded outbox (256 KiB,
  8 MiB for server browsing), so a handler never blocks on a slow client.

## Framework

`internal/service` gives each TCP service a `Protocol` (`Open`, `Read`
without the lock, `Handle` with it, `Close`), sessions with typed per-service
state (`service.State`), the outbox, and `ServeUDP` for datagram services.
`internal/protocol/<name>` holds wire formats and GameSpy's crypto
(`gsmsalg`, `enctype1`, `enctype2`, `enctypex`, `qr2`, `natneg`, `gp`,
`gstats`, `gsxor`, `peerchat`, `fesl`, `sslv3`, `unreal`, `kv`).

**A shared service never checks a gamename.** Game differences are catalog
data (secret keys, backend flags, availability, default keys, groups),
options, or hooks implemented under `internal/games/<slug>`.

## Storage

One PostgreSQL database, one domain per area, each with its interface, its
PostgreSQL and memory implementations and one migration:

| Domain | Migration | Tables |
| --- | --- | --- |
| accounts | `0001_accounts.sql` | users, profiles, buddies, blocks, buddy requests, offline messages |
| persist | `0002_persist.sql`, `0009_snapshot_challenge.sql` | gstats persistent data, keyed data, game snapshots (with their session challenge) |
| cdkeys | `0003_cdkeys.sql` | CD keys, their profiles, per-game rules |
| peerchat | `0004_peerchat.sql` | usermodes, chanprops, operators |
| fesl | `0005_fesl.sql` | entitlements, object inventory |
| sake | `0006_sake.sql` | web services: SAKE records, competition, stats sites |
| news | `0008_news.sql` | operator messages games fetch (announcements, MOTDs), managed with `reopenedspy-news` |

Profile and user IDs can be set on insert so an import of OpenSpy's
database keeps the IDs games stored. Passwords are kept as their hex MD5,
which GP's login proof requires ([accounts](services/accounts.md)).

## Adding a game

Most GameSpy games need only a catalog row: add it to
`internal/catalog/games.tsv` (gamename, secret key, query port, backend
flags) and, if it lists lobbies, its groups to `groups.tsv`. A game that
needs its own listener or behavior gets `internal/games/<slug>` with its
options or hook implementations, wired in `internal/server/wire.go`, with
notes in `docs/games/<slug>/`. Peer-to-peer games that connect through NAT
negotiation connect directly, as with OpenSpy; the optional
[relay](services/relay.md) stays off until a game is confirmed to work through it.

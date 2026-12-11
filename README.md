# ReOpenedSpy

A revival of GameSpy's online services, so unmodified games can find
servers, sign in, chat and play online again. The name says what it is:
[OpenSpy](https://github.com/openspy), the long-running GameSpy replacement,
reopened as a Go server laid out like the operator's other revivals.

One server runs every supported game. Players create one account and use it
in all of them. Each game gets the GameSpy features it shipped with: server
lists and reporting, NAT negotiation, accounts and buddy lists, persistent
storage and stats, CD key checks, lobby chat and the HTTP web services.
ReOpenedSpy also runs what OpenSpy added around GameSpy: EA's FESL for
Battlefield 2142 and the Unreal Tournament 2003/2004 master server.

## How it works

GameSpy was a set of cooperating services on well-known ports that every game
shares, each game naming itself with its gamename. ReOpenedSpy keeps that
shape: QR and server browsing (the master server), NAT negotiation, GP
(presence) and search, gstats, CD key, peerchat, FESL, the UT master and the
web services. Games are data in an embedded catalog, so most need no code:
only games with their own listeners or quirks have a package.

- [Architecture](docs/architecture.md): runtimes, services, storage, adding a game
- [Service reference](docs/services/README.md): what each service does and which messages it owns
- [Ports and packet identification](docs/ports.md), [DNS](docs/dns.md), [configuration](docs/configuration.md)
- [Logging](docs/logging.md)
- [What was ported from OpenSpy](docs/upstream.md), and what [still needs a retail test](docs/retail-tests.md)

## Supported games

All 2,816 games of OpenSpy's catalog, PC and console (PlayStation 2 and 3,
PSP, Wii, DS, Xbox 360 and more): see the [list by platform](docs/games.md).

Games with their own code:

| Game | Platform | Gamename | Extra service |
| --- | --- | --- | --- |
| Battlefield 2142 | PC | `stella`, `bf2142` | FESL sign-in, stats site ([docs](docs/games/bf2142/fesl.md)) |
| Unreal Tournament 2004 | PC | `ut2004` | UT master server ([docs](docs/games/ut2004/README.md)) |
| Unreal Tournament 2003 | PC | `ut2` | UT master server |
| Saints Row 2 | PC | `srow2pc` | SAKE upload hook |

[Adding a game](docs/architecture.md#adding-a-game) is usually one catalog row.

## Running a server

Requires Docker with Compose on a Linux host.

```sh
cp .env.example .env
chmod 600 .env
# Set REOPENEDSPY_ADVERTISE_IP (the IPv4 players reach) and POSTGRES_PASSWORD.
docker compose up -d --build
curl --noproxy '*' 'http://127.0.0.1:18120/healthz'
```

Compose starts PostgreSQL and the game service. The game service uses host
networking so it sees players' real addresses; on a host with several IPv4
addresses, set `REOPENEDSPY_BIND_IP` to the one ReOpenedSpy should use.
[Deployment](docs/deployment.md) covers configuration, keys, backups,
upgrades and [importing OpenSpy's database](docs/import.md).

### DNS

Point GameSpy's names at the server: the simplest rule is `gamespy.com`,
`*.gamespy.com`, `gamespy.net` and `*.gamespy.net`. Battlefield 2142 also needs
`bf2142-pc.fesl.ea.com`, and the UT games `ut2004master1.epicgames.com`,
`ut2004master2.epicgames.com` and `ut2003master1.epicgames.com`.
[DNS](docs/dns.md) lists every name and the service behind it. Platform checks
that come before GameSpy, such as the PS2's DNAS, are not part of this
repository.

The web services listen on `127.0.0.1:18121` so an existing web server can own
port 80: add [docs/services/web-nginx.conf](docs/services/web-nginx.conf) to it.

### Ports to open

| Service | TCP | UDP |
| --- | --- | --- |
| QR (server reporting) | | 27900 |
| Server browsing | 28900, 28910 | |
| NAT negotiation | | 27901, 27902 |
| GP and search | 29900, 29901 | |
| gstats | 29920 | |
| CD key | | 29910 |
| Peerchat | 6667 | |
| UT master | 28902 | |
| FESL (BF2142, when enabled) | 18300 | |

Plus TCP 80 on your web server for the web services. PostgreSQL and the
health and web listeners stay on loopback. [Ports](docs/ports.md) has the
settings that move each one.

### Relay

NAT negotiation introduces players to each other directly, as OpenSpy did.
A relay for players behind carrier-grade NAT is built in but off
(`REOPENEDSPY_RELAY_MODE=direct`) until a game is confirmed to work through
it; see the [relay service](docs/services/relay.md).

## Accounts, data and logs

Accounts, buddy lists, persistent game data, CD keys, chat settings and web
service records live in PostgreSQL (the `reopenedspy-postgres` volume). GameSpy's
login proof is computed from the MD5 of the password, and some games' stats
sign-in from the password itself, so ReOpenedSpy stores that unsalted hash and
the password encrypted with a server key; players should use a password unique
to these games.
Back up with `pg_dump` ([details](docs/deployment.md#backup-and-restore)).

Logs contain client IP addresses and account names, so keep them as private as
the database; passwords, hashes, e-mail addresses, message text, CD keys, keys
and tickets are never logged. `REOPENEDSPY_LOG_LEVEL=debug` adds packet flows.

## Development

`scripts/go` runs the pinned Go toolchain in Docker; no local Go install is needed.

```sh
scripts/go fmt ./...
scripts/go vet ./...
scripts/go mod tidy -diff
scripts/go test ./...
scripts/test-postgres -race ./...   # adds the PostgreSQL-backed tests
python3 tools/publication_audit.py --git
python3 -m unittest discover -s tools -p 'test_*.py'
```

The race detector needs cgo, which the default image lacks: use
`scripts/test-postgres` as above. The audit's `--git` mode checks tracked and
staged files, so `git add` new files before running it.

Tests use testify. Suites that test a package through its public API live in
`tests/`; unit tests of internals sit next to the code. CI runs formatting,
vet, the race-detector suite against PostgreSQL, the publication audit, and a
Compose start-up check with a wire-level smoke test, with the bundled
PostgreSQL and with an external one. A push to `main` that
passes it is deployed automatically, which restarts the game service
([automatic deployment](docs/deployment.md#automatic-deployment)).

No game assets, captures, credentials or deployment secrets are distributed.

## License

Original project code is licensed under **GPLv3**. Ported code and the Go
modules shipped in the image keep their [third-party notices](THIRD_PARTY_NOTICES.md).

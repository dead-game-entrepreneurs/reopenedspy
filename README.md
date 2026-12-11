# ReOpenedSpy

A revival of GameSpy's online services, so unmodified games can find
servers, sign in, chat and play online again. ReOpenedSpy is a Go port of
[OpenSpy](https://github.com/openspy), the long-running GameSpy
replacement, laid out like the operator's other revival servers.

One server runs every game in its catalog: 2,816 GameSpy titles across PC
and consoles, converted from OpenSpy's game database. Players create one
account and use it in all of them. Games get the GameSpy features they
shipped with: server lists and reporting, NAT negotiation (with an optional relay,
off by default), accounts and buddy lists, persistent
storage and stats, CD key checks, lobby chat, and the HTTP web services.
ReOpenedSpy also runs what OpenSpy added around GameSpy: EA's FESL for
Battlefield 2142 and the Unreal Tournament 2003/2004 master server.

## How it works

GameSpy was a set of services on well-known ports that every game shares,
each game naming itself with its *gamename*. ReOpenedSpy keeps those services
and groups them into runtimes by the state they share.

- [Architecture](docs/architecture.md): runtimes, services, storage, adding a game
- [Service reference](docs/services/README.md): what each service does and every message it handles
- [Ports](docs/ports.md), [DNS](docs/dns.md), [configuration](docs/configuration.md)
- [Logging](docs/logging.md), [stats API](docs/stats-api.md)
- [What was ported](docs/upstream.md) and what [still needs a retail test](docs/retail-tests.md)

## Running a server

Requires Docker with Compose on a Linux host.

```sh
cp .env.example .env
chmod 600 .env
# Set REOPENEDSPY_ADVERTISE_IP (the IPv4 players reach) and POSTGRES_PASSWORD.
docker compose up -d --build
curl --noproxy '*' 'http://127.0.0.1:18110/healthz'
```

Compose starts PostgreSQL and the game service, which uses host networking
so it sees players' real addresses. Open the [ports](docs/ports.md), point
the games' [DNS names](docs/dns.md) at the server, and route port 80 for
the [web services](docs/services/web.md). [Deployment](docs/deployment.md)
covers keys, backups, upgrades and an external PostgreSQL;
[importing OpenSpy's database](docs/import.md) keeps players' accounts,
profile IDs, buddies, saved data, CD keys and chat settings.

## Accounts, data and logs

Accounts, buddy lists, persistent game data, CD keys, chat settings and
web-service records live in PostgreSQL. GameSpy's login proof is computed
from the MD5 of the password, so ReOpenedSpy stores that unsalted hash; players
should use a password unique to these games. Logs contain client IP
addresses and account names, so keep them as private as the database;
passwords, hashes, tickets, CD keys and message text are never logged.

## Development

`scripts/go` runs the pinned Go toolchain in Docker; no local Go install is needed.

```sh
scripts/go fmt ./...
scripts/go vet ./...
scripts/go test ./...
scripts/test-postgres -race ./...   # adds the PostgreSQL-backed tests
python3 tools/publication_audit.py --git
python3 -m unittest discover -s tools -p 'test_*.py'
```

Tests use testify; suites that test a package through its public API live
in `tests/`. Read [AGENTS.md](AGENTS.md) before changing wire behavior.

## License

GPLv3 ([LICENSE](LICENSE)); see [third-party notices](THIRD_PARTY_NOTICES.md).

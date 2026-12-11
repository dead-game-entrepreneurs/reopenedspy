# Working on ReOpenedSpy

ReOpenedSpy revives GameSpy's online services for unmodified game clients. It is a
Go port of [OpenSpy](https://github.com/openspy) (openspy-core, its web
backend and helper services), laid out like the operator's other revival
servers (Tubisoft, Sol): one process, shared services, small per-game hooks.
Unlike those servers, GameSpy games share well-known ports and name
themselves in the protocol (the gamename), so one set of listeners serves
every game in the catalog.

Read the [README](README.md) and [architecture](docs/architecture.md) first,
then the [service page](docs/services/README.md), and
[what was ported](docs/upstream.md) before changing wire behavior.

## Where code goes

| Path | Owns |
| --- | --- |
| `cmd/reopenedspy` | Process entry point |
| `internal/app` | `REOPENEDSPY_*` configuration, connection admission, JSON logging |
| `internal/catalog` | The embedded game catalog (`games.tsv`, `groups.tsv`) |
| `internal/server` | Runtimes for the enabled services, listeners, health and stats |
| `internal/service` | Framework: `Runtime` and `Runtime.Mu`, `Session`, `Protocol`, UDP serving, the bounded outbox |
| `internal/service/<name>` | One service's behavior and its options or hooks |
| `internal/games/<slug>` | A game that needs its own code (FESL titles, UT master clients, stats sites) |
| `internal/protocol/<name>` | Wire formats and GameSpy crypto (`kv`, `enctypex`, `gsmsalg`, `peerchat`, ...) |
| `internal/storage` | Store interfaces per domain, PostgreSQL and memory stores, embedded migrations |
| `tests/` | Public-API suites mirroring the source path; harnesses in `tests/support` |
| `tools/` | Catalog conversion and the publication audit |

Rules for placing code:

- **Shared vs game.** Shared behavior belongs in `internal/service/<name>`;
  a game's quirks belong in `internal/games/<slug>` or in catalog data. A
  shared service never checks a gamename: add an option or a hook instead.
- **Dependencies.** Services depend on each other and on storage through
  small consumer-side interfaces declared in the consuming package.
- **Locking.** A runtime's state is guarded by `Runtime.Mu`, released only
  around storage calls (`Session.Storage`, `Session.Unlocked`) and socket
  writes. Handlers re-check what they depend on after a storage call.
- **Storage domains.** Each domain owns `internal/storage/<domain>.go`
  (interface and types), `postgres_<domain>.go`, `memory_<domain>.go` and
  one migration. Migrations are numbered without gaps.

## Work from evidence

Label each protocol claim as read from upstream code (cite the upstream file),
read from client code, observed in a retail run, or still a candidate. Add
anything unconfirmed to [docs/retail-tests.md](docs/retail-tests.md).
Reproduce a problem over the wire with `tests/support/servicetest` and add a
focused regression case. Use synthetic accounts and frames.

## Verify

`scripts/go` runs the Go version pinned in [go.mod](go.mod) in Docker:

```sh
scripts/go fmt ./...
scripts/go vet ./...
scripts/go mod tidy -diff
scripts/go test ./...
scripts/test-postgres -race ./...   # disposable PostgreSQL
python3 tools/publication_audit.py --git
python3 -m unittest discover -s tools -p 'test_*.py'
```

## Docs, logs and publication

Keep handwritten code comments to two lines; put protocol rationale in
`docs/services/<name>.md` or `docs/games/<slug>/` and link to it.

Logging follows [docs/logging.md](docs/logging.md): client IPs and account
names are logged on purpose; passwords, password hashes, message text, keys,
CD keys, cipher material and tickets never are. One `info` line per
meaningful event; packet flows at `debug`.

Docs, tests and fixtures use only documentation addresses (192.0.2.0/24,
198.51.100.0/24, 203.0.113.0/24) and loopback; the audit rejects other IPv4
addresses, email addresses, home-directory paths and key material. Never
commit `.env` files, credentials, private keys, database dumps, captures,
logs or game files.

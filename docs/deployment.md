# Deployment

## First start

Requires Docker with Compose on a Linux host with a public IPv4 address.

```sh
cp .env.example .env
chmod 600 .env
# Set REOPENEDSPY_ADVERTISE_IP (the IPv4 players reach) and POSTGRES_PASSWORD.
docker compose up -d --build
curl --noproxy '*' 'http://127.0.0.1:18110/healthz'
python3 tools/smoke.py 127.0.0.1
```

Then open the [ports](ports.md) in the firewall, point the games' [DNS
names](dns.md) at the server, and put the [web services](services/web.md)
behind the host's reverse proxy on port 80.

Keys and certificates go in `REOPENEDSPY_SECRETS_DIR` (default `./secrets`,
mounted read-only at `/secrets`), readable by the container's user (UID
10001): the pre-auth signing key (`REOPENEDSPY_PREAUTH_KEY_FILE`; without it,
tickets are signed with a key generated at each start), the FESL certificate
and key, and the web services' signing key. Generate the pre-auth key with
`openssl genrsa -traditional -out secrets/preauth_key.pem 512` (512 bits:
Battlefield 2142 cannot carry longer tickets).

## Configuration

[configuration.md](configuration.md) lists every setting. Change `.env` and
run `docker compose up -d` to apply it.

## Backup and restore

Everything persistent is in PostgreSQL (the `reopenedspy-postgres` volume, or the
external database). Back up with:

```sh
docker compose exec -T postgres pg_dump -U reopenedspy -d reopenedspy -Fc > reopenedspy.dump
```

`deploy/reopenedspy-backup` does this daily when installed as `bin/backup` next to
`deploy/reopenedspy` as `bin/reopenedspy` (it keeps the 14 newest dumps and handles an
external database through the `pg-client` service). Restore into a stopped
game service:

```sh
docker compose stop game-service
docker compose exec -T postgres sh -c 'pg_restore --no-owner -f /tmp/r.sql && psql -1 -q -v ON_ERROR_STOP=1 -U reopenedspy -d reopenedspy -c "DROP OWNED BY CURRENT_USER" -f /tmp/r.sql' < reopenedspy.dump
docker compose up -d
```

Dumps contain accounts and their password hashes: keep them private.

## Upgrades

`git pull && docker compose up -d --build`. Migrations run at start under an
advisory lock; a binary refuses a database migrated by a newer one, so roll
back by restoring the pre-upgrade dump with the older release.

## Using an external PostgreSQL

1. Create a role and database for ReOpenedSpy on the server:

   ```sql
   CREATE ROLE reopenedspy LOGIN PASSWORD '...';
   CREATE DATABASE reopenedspy OWNER reopenedspy;
   REVOKE CONNECT ON DATABASE reopenedspy FROM PUBLIC;
   ```

2. In `.env`, turn off the bundled database and point ReOpenedSpy at the server,
   keeping the password out of the URL:

   ```sh
   COMPOSE_PROFILES=
   REOPENEDSPY_DATABASE_URL=postgres://reopenedspy@127.0.0.1:55430/reopenedspy?sslmode=disable
   POSTGRES_PASSWORD=<the reopenedspy role's password>
   ```

3. To move existing data, dump the bundled database first, then restore it
   with the `pg-client` service:
   `docker compose run --rm -T pg-client sh -c 'pg_restore --no-owner -d "$REOPENEDSPY_DATABASE_URL"' < reopenedspy.dump`.

## Publication boundary

The repository is public. Never commit `.env` files, credentials or keys,
database dumps, logs, packet captures, or game files. Docs, tests and
fixtures use only documentation addresses (192.0.2.0/24, 198.51.100.0/24,
203.0.113.0/24) and loopback. `python3 tools/publication_audit.py --git`
checks tracked and staged files, and CI runs it on every push. The catalog's
game secret keys are public identifiers every client ships with.

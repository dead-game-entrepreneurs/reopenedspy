# Deployment

## First start

Requires Docker with Compose on a Linux host with a public IPv4 address.

```sh
cp .env.example .env
chmod 600 .env
# Set RESPY_ADVERTISE_IP (the IPv4 players reach) and POSTGRES_PASSWORD.
docker compose up -d --build
curl --noproxy '*' 'http://127.0.0.1:18110/healthz'
python3 tools/smoke.py 127.0.0.1
```

Then open the [ports](ports.md) in the firewall, point the games' [DNS
names](dns.md) at the server, and put the [web services](services/web.md)
behind the host's reverse proxy on port 80.

Keys and certificates go in `RESPY_SECRETS_DIR` (default `./secrets`,
mounted read-only at `/secrets`), readable by the container's user (UID
10001): the pre-auth signing key (`RESPY_PREAUTH_KEY_FILE`; without it,
tickets are signed with a key generated at each start), the FESL certificate
and key, and the web services' signing key. Generate the pre-auth key with
`openssl genrsa -traditional -out secrets/preauth_key.pem 512` (512 bits:
Battlefield 2142 cannot carry longer tickets).

## Configuration

[configuration.md](configuration.md) lists every setting. Change `.env` and
run `docker compose up -d` to apply it.

## Backup and restore

Everything persistent is in PostgreSQL (the `respy-postgres` volume, or the
external database). Back up with:

```sh
docker compose exec -T postgres pg_dump -U respy -d respy -Fc > respy.dump
```

`deploy/respy-backup` does this daily when installed as `bin/backup` next to
`deploy/respy` as `bin/respy` (it keeps the 14 newest dumps and handles an
external database through the `pg-client` service). Restore into a stopped
game service:

```sh
docker compose stop game-service
docker compose exec -T postgres sh -c 'pg_restore --no-owner -f /tmp/r.sql && psql -1 -q -v ON_ERROR_STOP=1 -U respy -d respy -c "DROP OWNED BY CURRENT_USER" -f /tmp/r.sql' < respy.dump
docker compose up -d
```

Dumps contain accounts and their password hashes: keep them private.

## Upgrades

`git pull && docker compose up -d --build`. Migrations run at start under an
advisory lock; a binary refuses a database migrated by a newer one, so roll
back by restoring the pre-upgrade dump with the older release.

## Using an external PostgreSQL

1. Create a role and database for re-spy on the server:

   ```sql
   CREATE ROLE respy LOGIN PASSWORD '...';
   CREATE DATABASE respy OWNER respy;
   REVOKE CONNECT ON DATABASE respy FROM PUBLIC;
   ```

2. In `.env`, turn off the bundled database and point re-spy at the server,
   keeping the password out of the URL:

   ```sh
   COMPOSE_PROFILES=
   RESPY_DATABASE_URL=postgres://respy@127.0.0.1:55430/respy?sslmode=disable
   POSTGRES_PASSWORD=<the respy role's password>
   ```

3. To move existing data, dump the bundled database first, then restore it
   with the `pg-client` service:
   `docker compose run --rm -T pg-client sh -c 'pg_restore --no-owner -d "$RESPY_DATABASE_URL"' < respy.dump`.

## Publication boundary

The repository is public. Never commit `.env` files, credentials or keys,
database dumps, logs, packet captures, or game files. Docs, tests and
fixtures use only documentation addresses (192.0.2.0/24, 198.51.100.0/24,
203.0.113.0/24) and loopback. `python3 tools/publication_audit.py --git`
checks tracked and staged files, and CI runs it on every push. The catalog's
game secret keys are public identifiers every client ships with.

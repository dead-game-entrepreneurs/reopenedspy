# Deployment

## First start

Requires Docker with Compose on a Linux host with a public IPv4 address.

```sh
cp .env.example .env
chmod 600 .env
# Set REOPENEDSPY_ADVERTISE_IP (the IPv4 players reach) and POSTGRES_PASSWORD.
docker compose up -d --build
curl --noproxy '*' 'http://127.0.0.1:18120/healthz'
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
Battlefield 2142 cannot carry longer tickets), and the password key
(`REOPENEDSPY_PASSWORD_KEY_FILE`, needed by games such as Black Hawk Down:
Team Sabre to save stats) with `openssl rand -hex 32 > secrets/password_key`.
Keep the password key out of database backups: together they reveal every
password.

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

## Automatic deployment

[`.github/workflows/deploy.yml`](../.github/workflows/deploy.yml) runs when
"Test and audit" succeeds on a push to `main`. In the `production` environment
(restricted to `main`) it streams `git archive` of that revision over SSH with a
key that may run only [`deploy/reopenedspy-deploy`](../deploy/reopenedspy-deploy), installed
root-owned as `/usr/local/sbin/reopenedspy-deploy`. The script:

1. accepts only `deploy <40-hex revision>`, under `shared/deployment.lock`;
2. refuses archive paths that are absolute or contain `..`, and unpacks the
   revision into `releases/<revision>`;
3. validates the Compose configuration and builds `reopenedspy-game-service:<revision>`;
4. starts the bundled PostgreSQL if it is stopped and takes a `pg_dump` into
   `backups/pre-deploy-<timestamp>-<revision>/reopenedspy.dump`, using the deployed
   release's Compose file (migrations cannot be undone by an older image);
   only a host's first deployment skips it. With an
   [external database](#using-an-external-postgresql) it dumps through
   `pg-client` instead, on every deployment. A revision that would switch
   between the bundled and an external database is refused: switch with
   `bin/reopenedspy` as described there;
5. tags the running image `:rollback`, makes the new one `:local`, and runs
   `docker compose up -d --no-build --wait`;
6. if the service is not healthy within 120 s, brings the previous release
   back up. If that also fails, or there is no previous image, it writes
   `shared/recovery-required` naming the dump, and refuses every deployment
   until an operator restores it and removes the file. On success it points `current` at the release and keeps
   the ten newest pre-deploy dumps.

A deploy that changes the image restarts the game service: GP, peerchat and
server-browsing connections drop and reconnect, and listed servers re-register
with their next heartbeat. Games already connected peer to peer keep playing.
After changing `deploy/reopenedspy-deploy`, copy it to `/usr/local/sbin/reopenedspy-deploy`
by hand.

To restore after a failed migration, stop the game service, restore the
pre-deploy dump the failed deployment printed (not the newest daily backup,
which may postdate the migration), start it again and remove the marker:

```sh
cd ~/reopenedspy-service && exec 9>shared/deployment.lock && flock 9
bin/reopenedspy stop game-service
bin/reopenedspy exec -T postgres dropdb -U reopenedspy --if-exists reopenedspy < /dev/null
bin/reopenedspy exec -T postgres createdb -U reopenedspy reopenedspy < /dev/null
bin/reopenedspy exec -T postgres pg_restore -U reopenedspy -d reopenedspy --no-owner --exit-on-error \
  --single-transaction < backups/pre-deploy-<timestamp>-<revision>/reopenedspy.dump
bin/reopenedspy up -d --no-build --wait --wait-timeout 120 game-service
rm -f shared/recovery-required
```

With an external database, replace the `dropdb`, `createdb` and `pg_restore`
lines with:

```sh
bin/reopenedspy run --rm --no-deps -T pg-client sh -c 'pg_restore --no-owner -f /tmp/restore.sql && psql -1 -q -v ON_ERROR_STOP=1 -d "$REOPENEDSPY_DATABASE_URL" -c "DROP OWNED BY CURRENT_USER" -f /tmp/restore.sql' \
  < backups/pre-deploy-<timestamp>-<revision>/reopenedspy.dump
```

with `current` and the `:local` image pointing at the release the dump belongs
to (the previous image is `reopenedspy-game-service:rollback`).

### Host layout

`~/reopenedspy-service/{releases/<revision>, current, shared/.env,
shared/compose.local.yaml, bin/reopenedspy, bin/backup, backups/}`:

- [`bin/reopenedspy`](../deploy/reopenedspy) runs `docker compose --project-name reopenedspy
  --env-file shared/.env -f current/compose.yaml -f shared/compose.local.yaml`,
  with `COMPOSE_PROFILES=postgres` when `shared/.env` does not set it.
  Use it instead of bare `docker compose`.
- [`bin/backup`](../deploy/reopenedspy-backup) takes a verified `pg_dump` into
  `backups/<timestamp>/reopenedspy.dump` and keeps the fourteen newest, from the
  bundled database or through `pg-client` from an external one. It skips its
  run while `shared/recovery-required` exists. A daily cron
  entry runs it, logging to `shared/backup.log`.
- `shared/compose.local.yaml` holds host-only Compose overrides. Production
  logs at `debug` (`REOPENEDSPY_LOG_LEVEL=debug`), so it raises the game service's
  log rotation to 10 files of 50 MB.

To set up a new host, as the deploy user (in the `docker` group):

1. `mkdir -m 700 -p ~/reopenedspy-service/{releases,shared,bin,backups}`.
2. Write `shared/.env` (mode 0600, as under [Configuration](#configuration))
   and `shared/compose.local.yaml`.
3. Install `deploy/reopenedspy` as `bin/reopenedspy` and `deploy/reopenedspy-backup` as `bin/backup`,
   and a cron entry such as
   `57 3 * * * <user> ~/reopenedspy-service/bin/backup >> ~/reopenedspy-service/shared/backup.log 2>&1`
   in `/etc/cron.d/reopenedspy-backup`.
4. Install `deploy/reopenedspy-deploy` as root-owned `/usr/local/sbin/reopenedspy-deploy`,
   and add the deploy key to `~/.ssh/authorized_keys` as
   `restrict,command="/usr/local/sbin/reopenedspy-deploy" ssh-ed25519 ...`.
5. Open the firewall for the [ports](ports.md) of the enabled services (all
   sit below Linux's ephemeral range, so none needs reserving).
6. Add the `production` environment's secrets: `REOPENEDSPY_DEPLOY_KEY` (the private
   key), `REOPENEDSPY_KNOWN_HOSTS` (the host's pinned key), `REOPENEDSPY_RACK_HOST` and
   `REOPENEDSPY_RACK_USER`.

The first push to `main` after that deploys.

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

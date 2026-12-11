# Importing an OpenSpy database

`reopenedspy-import-openspy` copies OpenSpy's MySQL data into ReOpenedSpy's PostgreSQL
once, when players move from OpenSpy to ReOpenedSpy. It reads **mysqldump SQL
files** (no MySQL server or driver is involved), keeps upstream IDs (games
store profile IDs, and CD key ownership depends on registration order), and
writes through the same storage code the server uses.

```
reopenedspy-import-openspy [-dry-run] [-allow-nonempty]
    [-gametracker GameTracker.sql] [-keymaster KeyMaster.sql] [-peerchat Peerchat.sql]
```

| Flag | Meaning |
| --- | --- |
| `-gametracker` | Dump of the `GameTracker` database: accounts, buddy lists, persistent storage |
| `-keymaster` | Dump of the `KeyMaster` database: CD keys |
| `-peerchat` | Dump of the `Peerchat` database: usermodes, channel properties, operators |
| `-dry-run` | Parse and check everything, write nothing; needs no database |
| `-allow-nonempty` | Import into a database that already has users (resume an interrupted import) |

Any dump flag may be left out. One file holding several databases
(`mysqldump --databases ...`) may be given to several flags; each takes its
own tables. The database comes from `REOPENEDSPY_DATABASE_URL` with the password in
`PGPASSWORD`, as for the server; the importer applies pending migrations.

## What it prints

One line per table with the rows read and how many were imported, already
present (a resumed import) or skipped, then the skip reasons and notes
(imported rows that were adjusted), the dump columns it does not read, and
tables in a dump that have no place in ReOpenedSpy. It never prints emails,
passwords, CD keys, hashes or any other row content; errors name a dump, a
table and a line number only.

```
gametracker.users                rows 52113, imported 52101, present 0, skipped 12
    skipped, email already used in the partner code: 12
    note, deleted (kept deleted): 840
    note, no password (account locked): 3
    columns not read: lastip
gametracker: tables not imported (no place in ReOpenedSpy): sessions
```

## What is imported

Column names come from upstream `sql/*.sql` and `Database/*DBContext.cs`
(they differ: the C# models are what ran). Columns are matched by name, so
column order does not matter and columns a live database added are listed as
"not read" instead of failing the import. Tables are imported in reference
order (users, profiles, buddies, blocks, persistent data, CD keys,
registrations, rules, peerchat), whatever their order in the dump.

| Upstream table | ReOpenedSpy | Notes |
| --- | --- | --- |
| `users` | `users` | `password` (plaintext upstream) becomes its hex MD5 in `password_md5`, and its encrypted copy in `password_enc` when `REOPENEDSPY_PASSWORD_KEY_FILE` is set (set it, or Black Hawk Down and similar games cannot save stats); emails are lowercased; `created_at` is the import time unless the dump has the column |
| `profiles` | `profiles` | All GP fields, `admin`, `deleted`; also `videocard1string`, `videocard2string`, `osstring` if the dump has them |
| `buddies`, `blocks` | `buddies`, `blocks` | Upstream row IDs are not kept (ReOpenedSpy keys them by the profile pair) |
| `persist_data` | `persist_data` | `base64Data` is the raw blob (the name comes from its JSON form); `modified` kept |
| `persist_keyed_data` | `persist_keyed_data` | `modified` kept |
| `cdkeys` | `cdkeys` | ID, `cdkeyMD5Hash` (lowercased; computed when empty) and `inserted_by_user` kept |
| `profile_cdkeys` | `profile_cdkeys` | ID kept, so the first registration stays the key's owner |
| `cdkey_rules` | `cdkey_rules` | |
| `usermodes` | `peerchat_usermodes` | ID and `setAt` kept; `ircNick` is the setter's nick |
| `chanprops` | `peerchat_chanprops` | ID and `setAt` kept; masks are lowercased |
| `globalopers` | `peerchat_opers` | `setAt` is not kept: nothing in ReOpenedSpy reads it |

Decisions:

- **Deleted users are kept, deleted**, with their profiles deleted too (as
  `DeleteUser` does). Their IDs stay taken, so a new profile can never
  inherit an old profile's persistent data, CD key registrations or operator
  flags, which are keyed by profile ID. Deleted users do not hold their email
  or uniquenicks.
- **Uniqueness rules.** A live user whose lowercase email is already used in
  its partner code, and a live profile whose uniquenick is already used in
  its namespace and partner code, are skipped and counted, never aborting
  the import. The first row in the dump wins: mysqldump writes rows in ID
  order, and upstream's lookups returned the lowest ID. Rows that depend on a
  skipped row (a skipped user's profiles, a skipped profile's buddies or
  persistent data, a skipped key's registrations) are skipped as "not
  imported".
- **Namespace 0 has no uniquenicks** in ReOpenedSpy ([accounts](services/accounts.md)):
  one given there is dropped and counted.
- **No password.** A user with a NULL or empty password gets a random hash
  no password matches: the account stays locked until an operator sets a
  password (ReOpenedSpy has no password reset).
- **Persistent data.** An empty blob is skipped (ReOpenedSpy deletes a slot set
  to empty). A NULL `modified` becomes 1970-01-01, so "modified since"
  queries leave it out as upstream's NULL did. Rows with a NULL profile or a
  profile that was not imported are skipped; duplicate slots or keys keep
  the first.
- **Peerchat.** Usermodes and chanprops that have expired are skipped. A
  second chanprops row for the same mask (ignoring case), or a second
  operator row for a profile, is skipped.
- **Text** must be valid UTF-8 without NUL bytes (PostgreSQL's rule); a row
  with other text is skipped. Dump with `--default-character-set=utf8mb4`.
- **Validity rules are not re-applied.** Nicks, emails and uniquenicks that
  upstream accepted (31 and 51 byte columns) are kept even where ReOpenedSpy's
  stricter limits would refuse them for a new registration.
- Times in the dump are read as UTC (upstream wrote `DateTime.UtcNow`).

Not imported:

- **Game snapshots.** Upstream kept gstats snapshots in MongoDB, which is not
  part of a SQL dump; ReOpenedSpy starts with none.
- **Redis state**: sessions, presence, pending buddy requests, temporary
  usermodes. Players log in again after the move.
- **The `Gamemaster` database.** ReOpenedSpy's game catalog is embedded and was
  converted from the Gamemaster dumps (`tools/convert_catalog.py`).
- Any other table in the given dumps is listed as "not imported".

New rows created after the import get IDs above the imported ones.

## Running it with Compose

The binary is in the game service image as `/reopenedspy-import-openspy`. The
dumps hold plaintext passwords, emails and CD keys: keep them in a private
directory outside the checkout, and delete them once the move is confirmed.
`--user` lets the container read files only you can read.

Dry run (no database is touched; `--no-deps` keeps PostgreSQL stopped if it
is not running):

```sh
docker compose run --rm --no-deps --user "$(id -u):$(id -g)" \
  -v "$PWD/../openspy-dumps:/dumps:ro" --entrypoint /reopenedspy-import-openspy game-service \
  -dry-run -gametracker /dumps/GameTracker.sql -keymaster /dumps/KeyMaster.sql -peerchat /dumps/Peerchat.sql
```

Import (PostgreSQL running, game service stopped):

```sh
docker compose up -d postgres
docker compose run --rm --no-deps --user "$(id -u):$(id -g)" \
  -v "$PWD/../openspy-dumps:/dumps:ro" --entrypoint /reopenedspy-import-openspy game-service \
  -gametracker /dumps/GameTracker.sql -keymaster /dumps/KeyMaster.sql -peerchat /dumps/Peerchat.sql
```

The `game-service` definition supplies `REOPENEDSPY_DATABASE_URL`, `PGPASSWORD`
and host networking, so this works for the bundled and for an external
PostgreSQL. Without Compose, run the image directly:
`docker run --rm --network host --user "$(id -u):$(id -g)" -e REOPENEDSPY_DATABASE_URL -e PGPASSWORD -v ...:/dumps:ro --entrypoint /reopenedspy-import-openspy reopenedspy-game-service:local ...`.

The import refuses a database that already has users. It is not one
transaction: every dump is parsed before anything is written, but a storage
failure midway (the database going away) leaves the rows written so far.
Run the same command again with `-allow-nonempty`: rows whose IDs exist are
counted as present and left unchanged, and the rest are imported. Each row
is one round trip to PostgreSQL; expect minutes for hundreds of thousands
of accounts.

## Cutover from OpenSpy

1. **Rehearse.** Get a dump early, run the dry run, and read the skip
   counts with the OpenSpy maintainer. Optionally import it into a scratch
   database (`REOPENEDSPY_DATABASE_URL` pointing at it) and test logins against a
   ReOpenedSpy instance that players do not reach.
2. **Prepare ReOpenedSpy** on its host with an empty database (`docker compose
   up -d`, then `docker compose stop game-service`), firewall open, DNS not
   yet switched ([deployment](deployment.md), [DNS](dns.md)).
3. **Freeze OpenSpy.** Stop its services and web backend, or make MySQL
   read-only, so nothing written after the dump is lost.
4. **Dump** each database with
   `mysqldump --single-transaction --hex-blob --default-character-set=utf8mb4 GameTracker > GameTracker.sql`
   (and `KeyMaster`, `Peerchat`), and copy the files privately to the
   ReOpenedSpy host. Keep the CREATE TABLE statements (no `--no-create-info`), or
   add `--complete-insert` so every INSERT names its columns.
5. **Dry run** on the final dumps and compare the counts with the rehearsal.
6. **Import**, then back up PostgreSQL right away
   ([backup](deployment.md#backup-and-restore)).
7. **Start the game service** (`docker compose up -d`) and check: a GP login
   with an existing account (proves the MD5 conversion), its buddy list, a
   game with persistent storage, a CD key game, and a peerchat channel with
   chanprops.
8. **Switch DNS** to ReOpenedSpy. Keep OpenSpy frozen (not deleted) and the dumps
   private until players confirm their accounts, then delete the dumps.

# gstats

Package `internal/service/gstats` (wire format: `internal/protocol/gstats`,
storage: `storage.Persist`, `storage.CDKeys`). Index: [services](README.md).

## Role

GameSpy's persistent storage and stats server ("gpersist"/"gstats" SDK). A
game authenticates with its secret key, then proves one or more profiles and
reads and writes per-profile data slots; game hosts also report game results
as snapshots for later stats processing.

- **Listener:** TCP 29920 (`gstats.Port`), one `service.Protocol`.
- **Runtime:** its own. gstats shares no in-memory state with other services;
  everything it shares (profiles, CD keys, persist data) goes through
  storage or the accounts service.

## Framing and encoding

Read from upstream `gamestats/server/GSPeer.cpp`:

- Every message in both directions is `\key\value...` text XORed with the
  repeating key `GameSpy3D`, followed by a **plain** `\final\`. The key
  restarts at each message (upstream's `gamespy3dxor` skips a plain
  `\final\` and resets the key). The server reads up to the first plain
  `\final\` in the raw stream and decodes what precedes it.
- A message without `\final\` longer than 500000 bytes closes the connection
  (upstream `MAX_UNPROCESSED_DATA`).
- Parsing follows upstream's `KVReader` with the data map `{data: length}`:
  `\data\` takes exactly `\length\` bytes, backslashes and NULs included (so
  `\length\` must come first), then one separator byte is skipped. A repeated
  key keeps its first value; a trailing key gets an empty value. Integer
  fields are C `atoi` (garbage reads as 0).
- Errors are `\error\\err\<code>\errmsg\<text>\fatal\1` and always close the
  connection; every error gstats sends is fatal in upstream's table. Texts,
  trailing spaces included, are upstream `GPShared.cpp`'s.

## Messages

Client to server unless noted. `lid` is the client's operation ID, echoed.

| Message | Fields | Behavior and reply |
| --- | --- | --- |
| (server, on connect) | | `\lc\1\challenge\<10 alphanumerics>\id\1` |
| `\auth\` | `gamename`, `response`, `port`, `id` | `response` must be the hex MD5 of `gs_chresp_num(challenge)` in decimal followed by the game's secret key. Reply `\lc\2\sesskey\<n>\proof\0\id\<id>`. Missing `gamename`/`response`: error 1. Unknown game or wrong response: error 7 ("The server has closed the connection.") |
| `\authp\` by profile ID | `pid`, `resp`, `lid` | `Accounts.AuthProfile(pid, challenge, resp)` |
| `\authp\` by CD key | `nick`, `keyhash`, `resp`, `lid` (no `pid`) | See [CD key login](#cd-key-login) |
| `\authp\` by token | `authtoken`, `resp`, `lid` (no `pid`, `keyhash`) | `Accounts.AuthToken(token, challenge, resp)` |
| `\authp\` reply | | Success `\pauthr\<pid>\lid\<lid>`; failure `\pauthr\-1\errmsg\<text>\lid\<lid>`. No `resp`, or none of the three forms: error 1 |
| `\getpid\` | `nick`, `keyhash`, `lid` | Profile of a CD key hash and nick (below). `\getpidr\<pid>\lid\<lid>` or `\getpidr\-1\errmsg\<text>\lid\<lid>`. The found profile becomes current (not proved). Any field missing: error 1 |
| `\getpd\` | `pid`, `ptype`, `dindex`, `lid`, optional `mod`, optional `keys` | Reads a slot. Private types need `pid` proved on this connection and current, else error 2. Types other than 0-3 are ignored (no reply). Reply `\getpdr\<1/0>\lid\<lid>\pid\<pid>[\mod\<unix>]\length\<n>\data\<n bytes>` |
| `\setpd\` | `pid`, `ptype`, `dindex`, `kv`, `lid`, `length`, `data` | Writes a slot. Ignored (no reply) until a profile is current. `pid` must be proved and `ptype` writable (1 or 3), else error 2. Reply `\setpdr\<1/0>\lid\<lid>\pid\<pid>\mod\<unix>` |
| `\newgame\` | `sesskey` | Starts a snapshot for the client's session key. No reply |
| `\updgame\` | `sesskey`, `done`, `gamedata` | Appends an update; `done` non-zero completes it. No reply. More than 10 updates waiting for one unknown key, or more than 10 unknown keys waiting: error 3 |
| `\ka\` | | Keep-alive; no reply |
| (server) `\ka\` | | Sent every 600 s (`Options.KeepAlive`) |

Other commands are ignored.

### Persist types and slots

A slot is (profile, game, `ptype`, `dindex`); the game is the one this
connection authenticated (ID 0 before `\auth\`, as upstream's empty game).

| `ptype` | Name | Read | Write |
| --- | --- | --- | --- |
| 0 | private read-only | proved current profile | never (server-side only) |
| 1 | private read-write | proved current profile | proved profile |
| 2 | public read-only | anyone | never |
| 3 | public read-write | anyone | proved profile |

A slot holds either one binary blob (`kv` 0) or keyed values (`kv` 1):

- **Blob write:** `data` is stored as given; empty data deletes the slot.
- **Keyed write:** `data` is `\key\value...` text (the SDK appends a NUL,
  counted in `length`); each value is cut at its first NUL and each key is
  created or replaced. A write with no pairs fails (`\setpdr\0`, `\mod\0`).
- **Blob read:** the data, or `\length\0\data\` with success 1 when none.
- **Keyed read (`keys` present):** `keys` is `\x01`-separated names; empty
  means every key. Reply data is `\x01key\x01value` per key found, in the
  requested order (key order when all), and `\mod\` is the latest key's time.
- **`mod`:** when positive, only data modified at or after that Unix time is
  returned; otherwise the slot reads as empty.
- A read for a profile the accounts service does not know answers `\getpdr\0`.

Modification times are stored in whole seconds.

### Profile authentication

`challenge` for `authp` proofs is `gs_sesskey(sesskey)` from the web backend:
the session key XOR `0x38f371e6`, formatted as lowercase hex (at least four
digits), each character increased by 17, 18, 19, ... A proof is the hex MD5
of a secret followed by that challenge (`gstats.Proof`). Session keys are
random in 1..0x0FFFFFFF, so the hex is always eight digits whether a client
formats it with `%x`, `%04x` or `%08x`.

Each success adds the profile to the connection's proved set and makes it
current. A failure whose `lid` is the highest seen clears the current
profile (upstream). Proofs are subject to the access policy's per-IP
authentication limit; a refused attempt fails with "There was an unknown
error. ".

`\errmsg\` by error: no such profile (`ErrNoSuchProfile`, `storage.ErrNotFound`)
"The profile provided was incorrect."; `ErrBadCredentials` "The password
provided was incorrect."; `ErrBadUniqueNick` "The uniquenick provided was
incorrect."; unknown CD key (getpid) "The cdkey is invalid. "; anything else
"There was a database error.".

### CD key login

Web backend `LookupProfileFromCDKey`, `CDKeyAuth` and `ProfileFromCDKey`:

1. Find the key by `keyhash` (hex MD5) for this connection's game.
   Unknown: *bad key*.
2. Its first registered profile is the owner; no registration or a missing
   owner profile: no such profile.
3. `Accounts.UserProfile(owner's user, nick)` finds or creates the nick's
   profile; a different nick back: *bad key*.
4. `authp` only: `resp` must be `Proof(plaintext key, sesskey)`, compared
   without case; otherwise *bad key*.

For `getpid`, *bad key* answers "The cdkey is invalid. ". For `authp`, *bad
key* signs in as `Options.CDKeyFallbackProfile` when set (upstream
`PersistCdKeyAuthFallbackProfile`), else fails as bad credentials.

### Game snapshots

`\newgame\` creates a snapshot (game, current profile or 0, client
`ip:port`) when the game is authenticated, and maps the client's `sesskey`
to it. `\updgame\` `gamedata` is `\x01`-separated text read by upstream's
`KeyStringToMap` (positions alternate key/value; empty tokens count); each
update stores the data, the current profile, the game and `done`. Updates
for a session key not yet seen wait for its `\newgame\` (upstream did this
because `\newgame\` was asynchronous). When `done` is set the full snapshot
is handed to `Deps.Processor` (upstream published it to RabbitMQ
`openspy.gamestats`/`snapshots` for processors such as the BF2142 one).
Snapshots are stored in PostgreSQL table `game_snapshots` with updates as a
JSON array; `storage.Persist` also lists them and marks them processed for
processors.

## State

Per connection, under `Runtime.Mu`: challenge, session key, authenticated
game, current profile, proved profiles, highest `authp` `lid`, session key to
snapshot map, waiting `\updgame\` messages, last keep-alive time.

`Report` counts every game-authenticated connection for its game, keyed
`pid:<id>` when its current profile is proved, else per connection.

## Collaborators

- **Needs** (`Deps`): `Accounts` (profiles and proofs, see the interface
  comments), `Store` (persist and CD key lookups), optional `Processor`.
- **Provides:** `New`, the `service.Protocol`, `Run` (keep-alives),
  `Report`.

## Options

| Option | Default | Meaning |
| --- | --- | --- |
| `KeepAlive` | 600 s | Interval of server `\ka\` |
| `IdleTimeout` | 1 h | Closes a silent connection |
| `CDKeyFallbackProfile` | 0 (off) | Profile a failed CD key `authp` signs in as |

## Logging

Info: `game authenticated` / `game authentication rejected` (gamename,
reason), `profile authenticated` / `profile authentication failed` (method,
profileid, reason), `fatal error sent` (code), `game snapshot started` /
`game snapshot completed`. Debug: each command name, getpid results,
persist reads and writes (profile, type, index). Responses, proofs, tokens,
CD key hashes, challenges and persist data are never logged.

## Upstream

Ported from openspy-core `code/gamestats` (`main.cpp`, `server/GSPeer.*`,
`server/GSDriver.*`, `server/commands/handle_*.cpp`, `server/tasks/*.cpp`),
`code/core/OS/KVReader.cpp` (parsing), `code/core/OS/OpenSpy.cpp`
(`KeyStringToMap`, `KeyStringToVector`), `code/SharedTasks/src/OS/GPShared.*`
(error codes and texts), and openspy-web-backend
`Controllers/Persist/StorageController.cs`, `Controllers/Persist/AuthController.cs`,
`Repository/PersistDataRepository.cs`, `Repository/PersistKeyedDataRepository.cs`,
`Repository/SnapShotRepository.cs`, `Repository/CdKeyRepository.cs`.

Intentional differences:

- Requests are handled in order on the connection, so replies are in request
  order without upstream's wait buffers.
- Receive and send XOR state are separate; upstream shared one index, which
  could garble a reply sent while a partial message was buffered.
- `\getpdr\` for a blob includes `\mod\` when the slot exists; upstream read
  `modified` from the JSON array and so never sent it for blobs.
- Session keys are random in 1..0x0FFFFFFF (upstream: monotonic clock
  seconds), keeping `gs_sesskey` at eight hex digits.
- Keyed values are cut at their first NUL when stored; upstream stored the
  SDK's trailing NUL and cut it when replying, which reads the same.
- Keyed reads return keys in request order (key order when all); upstream
  returned database order.
- A keyed write with an empty value stores the empty value; upstream deleted
  and then re-created it, which ends the same.
- A failed proof no longer adds profile 0 to the proved set.
- A failed CD key `authp` without a fallback profile answers bad credentials;
  upstream failed on the missing profile (database error text).
- `\newgame\` before `\auth\` creates no snapshot (upstream looked up game 0).
- Snapshot updates store `completed` and read it back; upstream wrote
  `completed` but read `complete`.
- Completed snapshots go to `Deps.Processor` instead of RabbitMQ; the
  BF2142 and Black Hawk Down processors poll stored snapshots instead.
- Connections idle for `IdleTimeout` are closed; upstream kept them forever.
- Authentication proofs are rate limited per IP (access policy).

## Retail tests

- The client sends `\final\` unencoded and restarts the key per message
  (inferred from upstream's decoder; not checked against the SDK).
- `\mod\` in blob `\getpdr\` replies is accepted, and `\mod\`-filtered reads
  returning `\length\0` are handled as "not modified".
- Clients format `gs_sesskey` with eight hex digits for keys below
  0x10000000 (so any padding agrees).
- Keyed reads in request order are accepted by clients.
- The one-hour idle timeout does not cut off long game sessions.
- CD key `authp` proof: hex MD5 of the plaintext key and `gs_sesskey`.

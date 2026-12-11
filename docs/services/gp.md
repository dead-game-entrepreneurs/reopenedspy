# GP (Presence)

Package `internal/service/gp`, wire helpers in `internal/protocol/gp`.
Listener: TCP 29900 (`REOPENEDSPY_GP_PORT`), runtime `presence` (shared with
[search](search.md)). Accounts come from the [account service](accounts.md).

## Role

GameSpy Presence: login, account and profile commands, buddy and block
lists, buddy messages and buddy status. Upstream ran several GP processes
that talked over AMQP (`presence.core`/`presence.buddies`) and stored
status in Redis; ReOpenedSpy keeps every GP connection in one runtime and tells
buddies directly (the "hub": `broadcast`, `deliver`, `online` in `gp.go`).

## Wire format

Messages are `\key\value` pairs ended by `\final\` in both directions
(upstream `KVProcessor`). The first key names the command; values are read
as upstream's `KVReader`: the first occurrence of a key wins, so a value
sent as the command's own value (`\status\1\...`, `\bm\1\...`) is read
from there. Numbers are parsed like `atoi`. A message longer than 16 KiB
without `\final\` closes the connection.

Errors are `\error\\err\CODE[\fatal\]\errmsg\TEXT[extra]`; fatal ones close
the connection after sending. Codes and texts are upstream's
(`GPShared.cpp`, verbatim with its trailing spaces and swapped newprofile
texts); `internal/protocol/gp/errors.go` has the table.

## Messages

Read from upstream `GP/server/*.cpp` and `GP/server/commands/*`. S: server,
C: client. "Login" marks commands ignored before a login.

| Direction | Message | Behavior |
| --- | --- | --- |
| S | `\lc\1\challenge\C\id\1` | on connect; C is 10 characters `[0-9A-Za-z]` |
| C | `\login\\challenge\CC\(user\NICK@EMAIL \| authtoken\T \| uniquenick\U \| lt\TICKET)\response\R\partnerid\P\namespaceid\N\id\I[\gamename\G]` | first key present wins in that order; no challenge or response: error 1; none of the four: 263. The response is cut to 32 characters (UT3). `user` splits at the first `@`. Reply `\lc\2\sesskey\1\userid\U\profileid\P[\uniquenick\X]\lt\TICKET\proof\PROOF\id\I`, then lists. Errors (with `\id\I`, all fatal): 259 no such email (265 for uniquenick logins), 260 bad proof, 261 nick not in that user and namespace, 265 bad uniquenick, 256 otherwise |
| S | `\bdy\N\list\A,B,...` | after login when the buddy list is not empty |
| S | `\blk\N\list\A,B,...` | after login when the block list is not empty |
| S | `\bm\100\f\P\msg\\|s\|N[\|ss\|TEXT][\|ls\|LOC][\|ip\|IP\|p\|PORT][\|qm\|Q]` | buddy status: after login (blocks, then buddies) and on each change. Blocked profiles, both ways, and offline ones show `\|s\|0\|ss\|Offline`. IP is the address as a big-endian number, PORT the buddy's GP TCP port |
| S | `\bm\2\f\P\msg\REASON\|signed\|d41d8cd98f00b204e9800998ecf8427e` | buddy request; also re-sent at each login while pending (7 days) |
| S | `\bm\1\f\P\date\UNIX\msg\TEXT` | offline messages, after login |
| S | `\lt\TICKET` | ticket renewal 5 minutes before the 6-hour session ends |
| S | `\ka\` | every 60 s |
| C | `\ka\`, `\statusinfo\...`, `\inviteto\...` | ignored |
| C | `\logout\` | ends the session and the connection |
| C | `\newuser\\email\E\nick\N\(passenc\|passwordenc\|password\|pass)\..\[uniquenick\U\namespaceid\N\partnerid\P\gamename\G\cdkey\K\|cdkeyenc\K]\id\I` | registers, does not log in. `\nur\\userid\U\profileid\P\id\I`. Errors with `[\pid\P]\id\I`: 516 uniquenick taken (with the holder when the password matched), 514 email in use with another password, 513 bad nick, 515 bad uniquenick, 512 bad email (fatal), 4 otherwise (fatal); no email or password: 1. With a CD key and a known gamename the key is registered (errors ignored); with an unknown gamename the reply is followed by fatal error 0 with `Cannot register CD Key - Invalid game supplied` appended |
| C | `\status\N\sesskey\..\statstring\S\locstring\L` (login) | sets status; buddies are told |
| C | `\addbuddy\\newprofileid\P\reason\R` (login) | 1539 already a buddy, 1540 on the block list, 1538 no such profile or self. Stores the request; P's connections get `\bm\2`. Silently dropped when P blocks the sender |
| C | `\authadd\\fromprofileid\P` (login) | with P's pending request: P's list gets the sender; P gets `\bm\4\f\ME\msg\I have authorized your request to add me to your list\|signed\|d41d8...` then a `\bm\100` |
| C | `\delbuddy\\delprofileid\P` (login) | 2817 not a buddy; removes P from the list |
| C | `\revoke\\profileid\P` (login) | removes the sender from P's list and P's pending request; P gets `\bm\6\f\ME\msg\I have revoked you from my list.\|signed\|d41d8...` |
| C | `\addblock\\profileid\P` (login) | 4609 already blocked; P's connections see the sender offline |
| C | `\removeblock\` or `\delblock\` `\profileid\P` (login) | 4865 not blocked |
| C | `\bm\T\sesskey\..\t\P\msg\M` (login) | T: 1 message, 5 UTM, 102 ping, 103 pong (others ignored). 2305 not a buddy. P offline: types 1 and 5 are kept (`\date\` on delivery), others 2307. Dropped when P blocks the sender |
| C | `\pinvite\\profileid\P\productid\N` (login) | P gets `\bm\101\f\ME\msg\\|p\|N\|l\|LOCATION` |
| C | `\getprofile\\profileid\P\id\I` (login) | `\pi\\profileid\..\userid\..[\nick][\uniquenick][\email][\firstname][\lastname][\homepage][\sex][\icquin][\zipcode][\pic][\ooc][\ind][\mar][\birthday][\countrycode]\aim\..\videocard1string\..\videocard2string\..\osstring\..\id\I\sig\d41d8...`; email, homepage, sex, zipcode, birthday, countrycode follow the owner's public mask (all shown to the same user). 2561 no such profile. Without profileid or id: no reply |
| C | `\updatepro\\...` (login) | zipcode, sex, pic, ooc, ind, mar, chc, i1, icquin, birthday, nick, uniquenick, firstname, lastname, countrycode, homepage, videocard1string, videocard2string, osstring, aim; publicmask goes to the user. No reply |
| C | `\updateui\\...` (login) | cpubrandid, cpuspeed, vidocard1ram/videocard1ram, vidocard2ram/videocard2ram, connectionid, connectionspeed, hasnetwork, email, passwordenc/password. No reply; 769 when the email is taken |
| C | `\newprofile\\nick\N[\replace\1\oldnick\O]\id\I` (login) | `\npr\1\profileid\P\id\I`; 1025 nick in use, 1024 otherwise (with `\id\I`) |
| C | `\delprofile\\id\I` (login) | `\dpr\1\id\I` and the connection closes; 3073 last profile, 3072 otherwise |
| C | `\registernick\\uniquenick\U\id\I` (login) | `\rn\1\id\I`; 4097 taken, 4099 namespace 0, 4096 otherwise; no uniquenick: 1 (fatal). With `\id\I` |
| C | `\registercdkey\\(cdkey\|cdkeyenc)\K[\gameid\G]\id\I` (login) | game from gameid or the login's gamename. `\rc\1\id\I`; 4354 profile has a key, 4355 key taken, 4353 bad key, 4352 otherwise |

`passenc`, `passwordenc` and `cdkeyenc` are GameSpy base64 (`[` `]` for 62
and 63, `_` padding) of the text XORed with the "gspy" Park-Miller
keystream (`gamespy.cpp` `gspassenc`, `internal/protocol/gp/password.go`).

The login proof is described in [accounts](accounts.md#gp-proof).

## State

Per connection (under `Runtime.Mu`): challenge, user, profile, login
namespace and gamename, ticket and renewal time, status, buddy statuses,
blocks, blocked-by. Several connections may hold one profile (upstream
allows it for games that share an account); messages reach all of them and
a profile is offline when its last connection leaves.

## Collaborators

- **`Deps.Accounts`** (`*accounts.Service`): proofs, sessions, register,
  profile and user reads and updates.
- **`Deps.Lists`** (`storage.Accounts`): buddies, blocks, requests,
  offline messages.
- **`Deps.CDKeys`** (cdkey service, optional): `AssociateCDKey(ctx,
  gameID, profileID, key)`, returning `gp.ErrCDKeyInvalid`,
  `ErrCDKeyAlreadySet` or `ErrCDKeyTaken`.
- **Provides** `Online(profileID)`, `Report` (`pid:<id>` per game named at
  login), `Run(ctx)` (keep-alives and ticket renewal; takes `Runtime.Mu`).

## Options

| Option | Default | Proposed setting |
| --- | --- | --- |
| `KeepAlive` | 60 s | |
| `IdleTimeout` | 6 h (upstream: none) | `REOPENEDSPY_GP_IDLE_TIMEOUT` |
| `OfflineMessages` | 50 per profile; negative disables | `REOPENEDSPY_GP_OFFLINE_MESSAGES` |

## Logging

Info: `gp login accepted` (profile, user, nick, uniquenick, namespace,
gamename), `gp login rejected` (method, user, reason, err), `gp logout`,
`gp user registered`, `gp newuser rejected`, `gp buddy request`, `gp buddy
authorized`, `gp buddy deleted`, `gp buddy revoked`, `gp block added`,
`gp block removed`, `gp profile created`, `gp profile deleted`, `gp
uniquenick registered`, `gp cd key registered`, `gp user updated`. Debug:
each command name, buddy messages (recipient and type only). Passwords,
proofs, tickets, CD keys and message text are never logged.

## Upstream

Ported: `GP/server/GPPeer.cpp`, `GPDriver.cpp`, `GPServer.cpp`,
`ListHandler.cpp`, every `commands/handle_*.cpp`, `tasks/*` (auth tasks,
buddy request, buddy message, status, presence listener), the web
backend's `Presence/ListController.cs`, `StatusController.cs`,
`BuddyRepository.cs`, `BlockRepository.cs`,
`PresenceProfileStatusRepository.cs`.

Differences on purpose:

- **Hub instead of AMQP and Redis.** Status lives in the connections; the
  periodic 250 s status re-publish (Redis expiry) is gone.
- **Offline delivery.** Upstream refused messages to offline buddies (2307)
  and lost requests to offline profiles. Messages (types 1 and 5) and
  requests are kept and delivered at the next login. Online means "has a
  GP connection" rather than upstream's cached status, so a buddy who has
  not sent `\status\` yet still receives messages.
- **Authorization.** `authadd` consumes only the requester's pending
  request (upstream deleted every request to the authorizer and accepted
  any `fromprofileid` while one existed).
- **Revoke and delete.** Upstream sent the revoke message to the revoker
  and also sent one on `delbuddy`; ReOpenedSpy sends `\bm\6` to the profile that
  lost the revoker from its list, and `delbuddy` is silent.
- **Blocks.** Blocked-by lists load at login (upstream only learned of
  blocks made while online); blocking a profile no longer adds it to the
  receiver's own block list (upstream bug); messages, requests and invites
  from blocked senders are dropped.
- **`\updatepro\` and `\updateui\`** change only the keys sent (upstream
  zeroed absent numeric fields and reset sex to 0); homepage, icquin, aim,
  videocard and OS strings persist (upstream lost them).
- **getprofile** sends `\mar\` for the marriage field (upstream sent a
  second `\pic\`).
- **newuser** maps "email in use with another password" to 514 like
  search (upstream sent fatal 4).
- **newprofile** creates the profile in the login's namespace (upstream:
  namespace 0); `replace` renames `oldnick` to `nick` (upstream deleted
  `oldnick` and renamed the current profile), creating when absent.
- **registernick** in namespace 0 returns 4099 (upstream: success that set
  nothing).
- **registercdkey** sends only `\rc\1` on success (upstream also sent error
  4352) and falls back to the login's game.
- **Sessions** are deleted at logout; a re-login on one connection logs
  the previous profile out first.

## Retail tests

- Whether clients use `|ip|`/`|p|` (here the GP TCP source address, as
  upstream) for direct buddy connections, or need the login's `\port\`.
- GP SDK reaction to pending requests re-sent at every login.
- `\otherslist\` and `\revoke\` semantics against a retail buddy UI.
- Offline message `\date\` display.

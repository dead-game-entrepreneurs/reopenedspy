# Search

Package `internal/service/search`. Listener: TCP 29901
(`REOPENEDSPY_SEARCH_PORT`), runtime `presence` (shared with [GP](gp.md)).
Accounts come from the [account service](accounts.md).

## Role

GameSpy Presence search: profile searches, account checks before a login,
a user's nicks, registration, a profile's buddies and uniquenick
suggestions. Clients open one connection per request and need no login.
Messages are framed as GP's (`\final\`, first key is the command); errors
use GP's table and fatal ones close the connection.

## Messages

Read from upstream `search/server/SMPeer.cpp` and `commands/*`. C: client,
S: server. "Closes" means the server closes the connection after the reply.

| Command | Request keys | Reply |
| --- | --- | --- |
| `search` | `email`, `nick`, `uniquenick`, `namespaceid`, `namespaceids` (comma list), `partnerid` (with email) | `\bsr\PID\nick\N\firstname\F\lastname\L\email\E\uniquenick\U\namespaceid\NS` per profile, then `\bsrdone\`; closes |
| `searchunique` | as `search`; `namespaceid` counts only when not 0; also `namespaces`; `partnerid` or `partnercode` | as `search`; closes |
| `valid` | `userid` or `email`, `partnercode`/`partnerid` | `\vr\1` when the user exists, else `\vr\0`; closes |
| `nicks` | `userid` or `email`, `partnercode`/`partnerid`, password, `namespaceid` | `\nr\0\nick\N\uniquenick\U...\ndone\`, or `\nr\CODE\ndone\` (259 no user, 260 bad password, 256 otherwise); stays open |
| `check` | `nick`, `email`, password, `namespaceid`, `partnerid` | `\cur\0\pid\PID` or `\cur\CODE` (3585 no such email, 3586 no such nick, 3587 bad password, 3584 otherwise); closes. Without nick or email: no reply |
| `newuser` | `email`, `nick`, password, `uniquenick`, `namespaceid`, `partnerid` | `\nur\CODE\pid\PID`: 0 created (or the user's existing profile), 516 uniquenick taken (PID of the holder when the password matched), 514 email in use with another password, 513 bad nick, 515 bad uniquenick, 512 otherwise; closes |
| `others` | `profileid` | `\others\` then `\o\PID\nick\N\first\F\last\L\email\E\uniquenick\U\namespaceid\NS` per profile on profileid's buddy list, then `\odone\`; closes |
| `otherslist` | `profileid`, `opids` (`\|`-separated) | `\otherslist\`, entries as `others` for the opids whose buddy lists hold profileid and whose public mask lacks the buddy-list bit, then `\oldone\`; closes |
| `uniquesearch` | `preferrednick`, `namespaceid` | `\us\N\nick\U...\usdone\` (five suggestions); closes |
| `pmatch`, `profilelist` | | no reply (upstream has none) |

The password is `passenc`, `passwordenc` (GameSpy-encoded, see
[GP](gp.md)), `pass` or `password`; without one the reply is fatal error 1.
Emails in results show only when the owner's public mask has the email bit
or the search named the email; otherwise `[hidden]`.

`nicks`, `check` and `newuser` count against the per-address
authentication limit and take a password-check slot.

## Options

| Option | Default |
| --- | --- |
| `IdleTimeout` | 240 s (upstream `SM_PING_TIME * 2`) |
| `MaxResults` | 100 profiles per search (upstream: no cap) |

## Collaborators

- **`Deps.Accounts`** (`*accounts.Service`): auth, register, user and
  profile lookups, suggestions.
- **`Deps.Lists`** (`storage.Accounts`): `Buddies`, `BuddiesOf`.

## Logging

Info: one line per request (`search`, `search valid`, `search nicks`,
`search check accepted/rejected`, `search user registered`, `search
newuser rejected`, `search others`, `search uniquesearch`) with the emails,
nicks and IDs involved. Passwords are never logged.

## Upstream

Ported: `search/server/SMPeer.cpp`, `SMDriver.cpp`, every
`commands/handle_*.cpp`, and the web backend lookups they reach
(`ProfileRepository.Lookup`, `UserRepository.Lookup`, `AuthController.PostLogin`,
`GetNameSuggestions`, `UserController.PerformRegister`).

Differences on purpose:

- **Email search.** A search naming an unknown email finds nothing
  (upstream dropped the email filter and searched the rest).
- **firstname/lastname** are ignored as upstream (its lookup had no such
  filter), so they do not narrow a search alone.
- **`searchunique`** hides private emails like `search` (upstream always
  showed them).
- **`check`** reports a missing nick as 3586 (upstream: 3585).
- **`otherslist`** is a reverse lookup restricted to `opids` (upstream
  ignored both and returned profileid's own buddies); the public-mask
  filter is upstream's (entries shown when the buddy-list bit is clear).
- **newuser** does not register a CD key (upstream had it disabled).
- **Result cap** of `MaxResults`.

## Retail tests

- `pmatch` and `profilelist` reply formats (unimplemented upstream).
- `otherslist` with a retail client's reverse buddy list.

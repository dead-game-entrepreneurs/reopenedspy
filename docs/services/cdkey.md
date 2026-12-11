# CD key

Package `internal/service/cdkey` (encoding: `internal/protocol/gsxor`,
storage: `storage.CDKeys`). Index: [services](README.md).

## Role

The GameSpy CD key server. A game server running the CD key SDK forwards
each joining client's key response here and admits the client on `\uok\`.
The service answers every request with `\uok\` (as upstream) unless
`Options.Enforce` is set.

The CD key **store** (`storage.CDKeys`, OpenSpy's KeyMaster) is shared with
other services: GP and search register keys to profiles
(`AssociateCDKey`), and gstats finds profiles by key hash.

- **Listener:** UDP 29910 (`cdkey.Port`), `Service.Handle` as the
  `service.UDPHandler`.
- **Runtime:** its own; no in-memory state.

## Wire format

Read from upstream `cdkey/server/CDKeyDriver.cpp` and
`core/OS/gamespy/gamespy.cpp`: each datagram, in both directions, is
`\key\value...` text XORed with the repeating key `gamespy` from its first
byte. The first key names the message. Integer fields are C `atoi`.

| Message | Direction | Fields | Behavior |
| --- | --- | --- | --- |
| `\auth\` | game server to us | `pid` (product/game ID), `ch` (the server's challenge), `resp` (the client's response), `ip`, `skey` (the server's request ID) | Reply `\uok\\cd\<first 32 characters of resp>\skey\<skey>` |
| `\unok\` | us to game server | `cd`, `skey`, `errmsg` | Only with `Enforce`, for a refused key |
| `\resp\` | game server | re-authentication answer | Ignored (we never ask for re-authentication) |
| `\ka\` | game server | | Ignored |
| `\disc\` | game server | client left | Ignored |
| `\uon\`, `\uoff\` | game server | client still on / off | Ignored |

Unknown commands are dropped (logged at debug as a dropped datagram).

The client's response is 72 characters: the hex MD5 of its key, eight random
hex digits, and a hex MD5 binding key, random value and challenge. The first
32 characters are therefore the key's hash, which is what `\cd\` returns and
what the store indexes. The proof part is not checked (upstream neither):
checking it needs the plaintext key.

### Enforce

With `Options.Enforce`, `pid` is read as the catalog game ID. For a game in
the catalog whose rule refuses unknown keys (`CDKeyRule`), a hash the store
does not know for that game gets
`\unok\\cd\<hash>\skey\<skey>\errmsg\Invalid CD Key`. Games without the rule,
games not in the catalog and known keys get `\uok\`.

## CD key store

`storage.CDKeys`, from the web backend's `CdKeyRepository` and
`CDKeyController` and `sql/KeyMaster.sql`:

| Method | Upstream | Behavior |
| --- | --- | --- |
| `CreateCDKey` | `Create` | Adds a key with its lowercase hex MD5; one per game and hash |
| `FindCDKey` | `Lookup` by `Cdkey` | Plaintext or hash (hash compared without case) |
| `CDKeyByHash` | `Lookup` by `CdkeyHash` | Hash only |
| `DeleteCDKey` | `Delete` | Also drops its registrations |
| `CDKeyProfiles` | `ProfileCdKey` rows | Profiles in registration order; the first owns the key |
| `ProfileCDKey` | `LookupCDKeyFromProfile` | A profile's key for a game |
| `AssociateCDKey` | `AssociateCDKeyToProfile` | `ErrCDKeyAlreadySet` if the profile has a key for the game; an unknown key is added (`InsertedByUser`) unless the game's rule refuses unknown keys (`ErrBadCDKey`); several profiles may share a key |
| `CDKeyRule`, `SetCDKeyRule` | `cdkey_rules`, `LookupFailItNotFound` | Per game: refuse unknown keys (default: accept any) |
| `CDKeyValid` | `TestCDKeyValid` | True unless the rule refuses unknown keys and the key is unknown |

The caller checks that the profile exists (upstream's controller did, with
`NoSuchUserException`). GP maps `ErrBadCDKey` to "The cdkey is invalid. "
and `ErrCDKeyAlreadySet` to "The profile has already been registered with a
different cdkey.".

## Logging

Info: `cd key checked` (ip, port, gameid, accepted) per `\auth\`. Debug:
ignored messages by command. Responses and hashes are never logged
(upstream logged the whole request).

## Upstream

Ported from openspy-core `code/cdkey` (`main.cpp`, `server/CDKeyDriver.*`,
`server/handlers/handle_auth.cpp`), `code/core/OS/gamespy/gamespy.cpp`
(`gamespyxor`), `code/SharedTasks/src/OS/SharedTasks/CDKey/*` (the shared
tasks GP and search used), and openspy-web-backend
`Controllers/CDKeyController.cs`, `Repository/CdKeyRepository.cs`,
`Models/CdKey.cs`, `Models/CdkeyRule.cs`, `Models/ProfileCdKey.cs`,
`sql/KeyMaster.sql`.

Intentional differences:

- `Enforce` (off by default) is new; upstream accepted every key.
- `CDKeyValid` checks the given key. Upstream's shared task put the key
  inside `gameLookup`, so the backend saw no key and passed whenever the
  table held any key at all; no core service called it.
- Hashes are compared without case (upstream relied on MySQL collation).

## Retail tests

- `pid` in `\auth\` is the catalog game ID (needed only for `Enforce`).
- `\unok\` with `errmsg` is how the SDK expects a refusal.
- Game servers need nothing back for `\resp\`, `\ka\`, `\disc\`, `\uon\`.

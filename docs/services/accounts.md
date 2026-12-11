# Accounts

Package `internal/service/accounts`, storage domain `internal/storage/accounts.go`
(migration `0001_accounts.sql`). Users of the service: [GP](gp.md),
[search](search.md), and through their own interfaces peerchat, gstats,
cdkey, FESL and the web services.

## Role

The account service is OpenSpy's web backend for accounts, ported from C#
to direct Go calls: registration, profile lookups and updates, password and
GP-proof authentication, partner pre-auth tokens and auth sessions (GP's
login tickets). Upstream kept sessions and tokens in Redis; here they live
in memory with expiry.

The service is not bound to a runtime. Its session map has its own mutex,
so several runtimes (presence, peerchat, gstats, web) can share one
instance. It never takes a `Runtime.Mu`:

- methods with a `context.Context` call storage and must run with the
  caller's `Runtime.Mu` released (`Session.Storage` for password checks,
  `Session.Unlocked` otherwise);
- `NewSession`, `SessionByKey`, `DeleteSession`, `BuddyRequestCutoff` are
  memory-only and safe with a `Runtime.Mu` held.

`Run(ctx)` (once per process) drops expired sessions and buddy requests
every minute.

## Data

| Table | Holds |
| --- | --- |
| `users` | lowercase email, `password_md5`, `password_enc` ([passwords](#passwords)), partner code, public mask, hardware fields, email verified, soft delete |
| `profiles` | nick, uniquenick, namespace, the GP profile fields, the user's partner code (copied; partner codes never change), soft delete |
| `buddies` | `from` sees `to`'s status (`to` authorized `from`) |
| `blocks` | `from` blocks `to` |
| `buddy_requests` | pending requests, 7 days (upstream: Redis `add_req_<to>`, 604,800 s) |
| `offline_messages` | buddy messages for offline recipients, at most 50 per recipient |

IDs may be set on insert (`CreateUser`/`CreateProfile` with `ID != 0`) so an
importer can keep upstream user and profile IDs; PostgreSQL's identity is
moved past them.

### Rules

Read from upstream `UserRepository.cs`, `ProfileRepository.cs`,
`UserController.cs`, `ProfileController.cs` and `Models/User.cs`:

- **Email.** Stored and compared lowercase (`User.Email` setter). One live
  user per (email, partner code).
- **Password.** Only the lowercase hex MD5 is stored (`password_md5`): GP's
  proof is computed over `MD5(password)`, so every check works from it.
  Upstream stored the plain password. Password checks accept the password
  or its hex MD5 (upstream `/v1/Auth/Login` accepts the MD5 for peerchat).
  The hash is never logged.
- **Uniquenicks.** Namespace 0 has none: a uniquenick given there is
  dropped. Elsewhere one live profile per (namespace, partner code,
  uniquenick ignoring case) (`CheckUniqueNickInUse` filters on the user's
  partner code). Validity (`CheckUniqueNickValid`): 1-20 bytes; namespace
  15 (IGN) only `A-Z a-z 0-9 - _ .`; otherwise not starting with `@ + # :`
  and no character at or below `"` (34), at or above `~` (126), `\` or `,`.
- **Nicks.** 1-30 bytes without control characters or backslashes. Not
  unique. A profile needs a nick or a uniquenick.
- **Case.** Nick, uniquenick and email lookups ignore case, as upstream's
  MySQL collation did.
- **Register** (`UserController.PerformRegister`): if the uniquenick is
  taken, the error carries the holder's profile and user IDs only when the
  email's user exists and the password matches (GP returns them as
  `\pid\`); a wrong password is `ErrUserExists`. An existing user with the
  right password gets a new profile, or its existing profile with the same
  nick (and uniquenick) in the namespace (`ProfileRepository.Create`
  updates it instead of inserting).
- **Profile updates** reject a nick another profile of the same user has in
  the namespace (`PerformNickChecks`) and a uniquenick held by another
  profile.
- **User updates** reject an email in use in the partner code and clear
  `email_verified` when the email changes.
- **Deletes** are soft. A user's last profile cannot be deleted
  (`ProfileController.Delete`). Deleting a user deletes its profiles.
- **Lookups.** A profile query must name a user, nick or uniquenick;
  wider queries return nothing (upstream's `is_wide`).
- **Uniquenick suggestions** (`GetNameSuggestions`): the preferred name if
  free, then `preferred_N` with random N in 0-999, five names, partner
  ignored.

## Passwords

GameSpy's proofs need more than a salted hash, so passwords are kept two ways:

- **`password_md5`**, the hex MD5: GP's login proof, peerchat and most
  checks use it (read from upstream code: `GPShared.cpp`, the web backend's
  `AuthController`).
- **`password_enc`**, the password encrypted with AES-256-GCM under the
  server's key (`REOPENEDSPY_PASSWORD_KEY_FILE`). gstats' `\authp\` by
  profile ID proves `MD5(password + challenge)` (upstream
  `Persist/AuthController.cs` `ProfileIDAuth`); observed from Black Hawk
  Down: Team Sabre (PS2) in production, which could not save stats until
  this was added. Upstream stored passwords in plain text instead.

The encrypted copy is written when the plain password is seen: at
registration, at any check that receives it (search `\check\`, `\nicks\`,
peerchat and web logins sending it in plain), on a password change, and by
the OpenSpy importer. GP's own login never sends it, so an account created
before the key was set gains it only through one of those paths. Without a
key, only the MD5 is stored and `\authp\` accepts a proof made from the MD5,
which retail clients do not send. Never log either column; a database dump
plus the key file reveals every password, so keep the key out of backups.

## API

Errors: `ErrNoSuchUser`, `ErrInvalidCredentials`, `ErrUserExists`,
`ErrNickInvalid`, `ErrNickInUse`, `ErrUniquenickInvalid`,
`ErrUniquenickInUse` (also as `*InUseError{ProfileID, UserID}`),
`ErrEmailInvalid`, `ErrCannotDeleteLastProfile`. `storage.AnyPartner` (-1)
and namespace -1 mean "any" where noted.

| Method | Upstream |
| --- | --- |
| `New(store, log, Options) (*Service, error)` | |
| `Register(ctx, Registration) (User, Profile, error)` | `POST /v1/User/register` |
| `NewProfile(ctx, userID, nick, uniquenick, ns)` | `PUT /v1/Profile` |
| `UpdateProfile(ctx, Profile)`, `UpdateUser(ctx, User, newPassword)` | `POST /v1/Profile`, `POST /v1/User` |
| `DeleteProfile(ctx, id)`, `DeleteUser(ctx, id)` | `DELETE /v1/Profile`, `DELETE /v1/User` |
| `User`, `UserByEmail`, `Profile`, `ProfileWithUser`, `FindProfiles`, `ProfilesOfUser`, `UniquenickInUse` | `/v1/User/lookup`, `/v1/Profile/lookup` |
| `SuggestUniquenicks(ctx, preferred, ns, n)` | `/v1/Profile/GetNameSuggestions` |
| `AuthUser(ctx, UserLookup, password)` | `/v1/Auth/Login` without a profile (search `\nicks\`) |
| `AuthNickEmail(ctx, NickEmail, password)` | `/v1/Auth/Login` with nick and email (search `\check\`) |
| `AuthUniquenick(ctx, uniquenick, ns, partner, password)` | `/v1/Auth/Login` with a uniquenick |
| `AuthProfile(ctx, profileID, password)` | |
| `ProofNickEmail`, `ProofUniquenick`, `ProofPreAuth`, `ProofLoginTicket` (`→ GPLogin{User, Profile, Proof, Session}`) | `/v1/Presence/Auth/*` |
| `GenAuthTicket(ctx, profileID, extra) (token, challenge, error)` | `/v1/Presence/Auth/GenAuthTicket` |
| `TestPreAuth(ctx, token, challenge, app)` | `/v1/Auth/TestPreAuth` |
| `PersistPreAuth(ctx, token, sesskey, response)`, `PersistProfileAuth(ctx, profileID, sesskey, response)` | `/v1/Persist/Auth/PreAuth`, `ProfileIDAuth` |
| `NewSession`, `SessionByKey`, `DeleteSession`, `LookupSession` | `/v1/Auth/Session`, `GetSession` |

### GP proof

`Proof(pw, user, a, b) = MD5(pw + 48 spaces + user + a + b + pw)` in hex,
with `pw` the hex MD5 of the password (`GetProofString`). The client's proof
has its challenge first, the server's reply proof the server's first. The
user part is `nick@email` (stored nick and email) or the uniquenick,
prefixed by `partnercode@` when the partner code is not 0. For a login
ticket both password and user part are the ticket; for a pre-auth token the
password is the token's signature and the user part the token.

### Pre-auth tokens

A token is standard base64 of `{"profileId":"N","userId":"N","expiresAt":"UNIX"}`
(upstream's `Dictionary<string,string>` JSON); its challenge is the base64
RSA PKCS#1 v1.5 SHA-1 signature of those bytes. Tokens last 24 hours plus
the requested extra. The key is 512-bit because GP's auth token field is
255 bytes (BF2142 caps it; upstream `PresencePreAuthPrivateKey`). Go's
`crypto/rsa` refuses keys under 1,024 bits, so `Signer` implements signing
on `math/big`; it is checked against `crypto/rsa` with a 1,024-bit key.

`Options.Signer` takes a key from `LoadSigner(path)`: PKCS#1 or PKCS#8 as
PEM, base64 DER (upstream's setting format) or raw DER. Without one, `New`
generates an ephemeral 512-bit key at start-up; tokens then die with the
process (partner flows that cache tokens need a configured key).

### Sessions

Keys are 24 hex characters (upstream's 12-byte cap for BF2142), lasting 6
hours. GP renews its ticket 5 minutes before expiry.

## Settings

| Setting (proposed) | Default | Meaning |
| --- | --- | --- |
| `REOPENEDSPY_PREAUTH_KEY_FILE` | unset: ephemeral key | pre-auth signing key file |
| `REOPENEDSPY_SESSION_TTL` | 6h | auth session life |

## Upstream

Ported: `Repository/UserRepository.cs`, `ProfileRepository.cs`,
`BuddyRepository.cs`, `BlockRepository.cs`, `AuthSessionRepository.cs`,
`PresenceProfileStatusRepository.cs` (as the GP hub),
`Controllers/UserController.cs`, `ProfileController.cs`,
`AuthController.cs`, `Presence/AuthController.cs`, `Presence/ListController.cs`,
`Presence/StatusController.cs`, `Persist/AuthController.cs` (PreAuth,
ProfileIDAuth), `Crypto/RSAProvider.cs`, `PresencePreAuthProvider.cs`,
`Exception/*`; openspy-core `SharedTasks` (Account, Auth, User, Profile,
GPShared, WebError) and `sql/GameTracker.sql`.

Differences on purpose:

- **MD5 storage.** Only `password_md5`. `PersistProfileAuth` therefore
  cannot check upstream's `MD5(plain password + challenge)`; it accepts
  `MD5(password_md5 + challenge)`, which only a client given the hash can
  produce. gstats `\authp\` by profile ID needs a decision (see Retail
  tests).
- **Uniqueness in the database.** Upstream checked uniquenicks in code;
  ReOpenedSpy also has a unique index, and an email index per partner code.
- **Profile deletes are soft** (upstream hard-deleted profiles, which its
  buddy foreign keys would refuse).
- **Missing-profile check.** `AuthNickEmail` reports `ErrNickInvalid` for a
  missing nick (upstream's `/v1/Auth/Login` reported NoSuchUser), so search
  `\check\` returns `GP_CHECK_BAD_NICK`.
- **Pre-auth expiry.** `TestPreAuth` also refuses expired tokens.
- **Validity.** Nick and email limits (30 and 50 bytes, no control
  characters or backslashes) are new; upstream's columns were 31 and 51.
- **Sessions** are deleted on logout (upstream's delete was a no-op).
- **Buddy requests and offline messages** are in PostgreSQL, not Redis.
- **Email verification and password reset** (SendGrid) are not ported.

## Retail tests

- Gstats `\authp\` with a profile ID from a retail game: which password
  form the game hashes.
- A partner pre-auth flow (BF2142) with the 512-bit key and 24-character
  session keys.

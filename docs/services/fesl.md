# FESL

Packages `internal/service/fesl` (service), `internal/protocol/fesl` (wire
format, string crypter), `internal/protocol/sslv3` (SSL 3.0 server).
Per-title options live in `internal/games/<slug>`; Battlefield 2142 is the
only title upstream configured ([bf2142](../games/bf2142/fesl.md)).

## Role

FESL is EA's own login service, not a GameSpy one. EA titles of the GameSpy
era sign in to FESL first (EA account, then a persona, called a "soldier" or
"sub-account" in BF2142), then ask FESL for a GameSpy pre-authentication
ticket (`GameSpyPreAuth`) that they present to GP. The service also sends
the account's entitlements (game features at login, object inventory on
request).

One FESL service serves one title: upstream ran one process per title, each
with its own port and `OPENSPY_FESL_*` settings. In ReOpenedSpy each title is a
`fesl.Service` in its own runtime with its own listener, wrapped in SSL.

## Listener and transport

| Title | Port | Proto | Upstream |
| --- | --- | --- | --- |
| Battlefield 2142 | 18300 | TCP, SSL 3.0 (TLS optional) | compose service `FESL-bf2142` (`18300:30837`) |

The caller wraps the TCP listener with `sslv3.NewListener(ln, cfg)` and
serves `fesl.Service` (a `service.Protocol`) on it with `Runtime.Serve`. The
SSL handshake runs on the connection's first read, inside `Protocol.Read`;
a failed handshake closes the connection with the SSL error as the reason.

### SSL 3.0

BF2142-era clients use EA's ProtoSSL, which speaks SSL 3.0 (upstream
`core/SSL/OpenSSL/SSL/SSLTCPDriver.cpp`: "MOHPA uses SSL2, BF2142 uses SSL3").
Go's `crypto/tls` has no SSL 3.0, so `internal/protocol/sslv3` implements the
server side of RFC 6101 with only what these clients need:

- record layer (types 20 to 23, version 3.0, 16 KiB fragments);
- full handshake with RSA key exchange: ClientHello (SSL 3.0 form, or the
  SSL 2.0-compatible form of RFC 6101 appendix E), ServerHello with a random
  32-byte session ID, Certificate (the configured chain as given),
  ServerHelloDone; ClientKeyExchange (bare RSA block; a TLS-style 2-byte
  length prefix is tolerated), ChangeCipherSpec, Finished; then the server's
  ChangeCipherSpec and Finished;
- SSL 3.0 key derivation (master secret and key block from MD5/SHA-1), the
  SSL 3.0 record MAC (pad_1/pad_2), and the SSL 3.0 Finished hash;
- cipher suites `SSL_RSA_WITH_RC4_128_MD5` (0x0004) and
  `SSL_RSA_WITH_RC4_128_SHA` (0x0005); the first one in the client's list
  wins;
- the pre-master secret is decrypted with `rsa.DecryptPKCS1v15SessionKey`
  (a bad block continues with a random secret, so the client's Finished
  fails; Bleichenbacher countermeasure); its version bytes are not checked;
- alerts: fatal alerts are sent on errors, close_notify on Close (when the
  writer is idle); warnings other than close_notify are ignored;
- no session resumption (a full handshake every time), no renegotiation
  (a handshake record after the handshake is fatal), no compression.

`Config.TLS`: upstream later served TLS through OpenSSL's `TLS_method`, with
`OPENSPY_SSL_MIN_VER`/`MAX_VER`/`CIPHER_LIST` (its comment: BF2142 "has been
updated to support TLS1.2 so SSL3 is dropped", which refers to a patched
client). When `Config.TLS` is set, a client whose ClientHello offers TLS 1.0
or later is handed to `crypto/tls` with that configuration (the bytes already
read are replayed); SSL 3.0 clients on the same port still get SSL 3.0.
Without it, such clients are answered with SSL 3.0, which RFC 2246 clients
that still accept 3.0 negotiate down to. `Config.TLSCertificate()` gives the
same chain and key for the TLS configuration.

### Certificate and key

Upstream loaded `OPENSPY_SSL_CERT` with `SSL_CTX_use_certificate_chain_file`
(PEM, leaf first, then any chain) and `OPENSPY_SSL_KEY` with
`SSL_CTX_use_PrivateKey_file` (PEM). Its sample files
(`docker-support/x509.pem`, `rsa_priv.pem`) show the expected shape: a
self-signed 1024-bit RSA certificate signed with sha1WithRSAEncryption, CA
flag set, C=US and every other name field empty, valid for one year from
2009 (long expired), and a PKCS #1 (`BEGIN RSA PRIVATE KEY`) key.

`sslv3.LoadConfig(certFile, keyFile)` reads the same formats (PKCS #1 or
PKCS #8 key). When Go can parse the leaf, the key must match it; a leaf Go
cannot parse is still sent unchanged. Go refuses RSA keys under 1024 bits;
use 1024 bits as upstream did, since ProtoSSL's limits on larger keys are
unverified. No key material is committed; tests generate keys at runtime.

Which certificates the client accepts: that upstream's sample certificate,
expired and self-signed with empty names, was used at all means the client
does not verify it the way TLS clients do. Revival projects rely on a widely
described ProtoSSL flaw: the client checks the certificate's issuer name
against its built-in EA certificate authorities but does not verify the
signature (nor the validity dates), so a certificate whose issuer names
EA's CA is accepted whatever its signature. This is a candidate, not read
from client code here (see Retail tests).

## Wire format

Every packet (upstream `FESLPeer.h`, `FESLPeer.cpp`):

| Offset | Size | Field |
| --- | --- | --- |
| 0 | 4 | type, four ASCII letters big-endian: `fsys`, `acct`, `subs`, `dobj` |
| 4 | 4 | id: server packets `0x80000000` or a sequence number |
| 8 | 4 | total length, header included, big-endian |
| 12 | n | body: `key=value` lines separated by `\n`; server bodies end in one NUL (counted in the length) |

- Server ids: a per-connection counter starting at 1, incremented for every
  packet except the MemCheck after Hello (id 0) and Ping (id 1). Upstream
  never echoes the client's id.
- Bodies are parsed like upstream's `KVReader('=', '\n')`: the first
  occurrence of a key wins; a line without `=` is a key with an empty value;
  values are read with C `atoi` where upstream did. Trailing NULs are
  dropped.
- `TID`: replies carry the request's `TID` when it had one. Replies that
  upstream built through a callback omit `TID` when it is `-1`; the others
  (Hello, GetAccount, GetTos, GetCountryList, GetTelemetryToken,
  RegisterGame, GetEntitlementByBundle) copy it as given.
- URL encoding is curl's (`curl_easy_escape`: everything except
  `A-Za-z0-9-._~` as upper-case `%XX`); decoding is `curl_easy_unescape`
  (`+` stays).
- Dates use strftime `%h-%e-%g %T %Z`, for example `May- 1-08 08:30:52 UTC`
  (`%g` is the ISO week-based year); then URL-encoded. Hello and feature
  expiration dates come from `gmtime` (zone `GMT`), inventory dates from
  `localtime` on upstream's UTC hosts (zone `UTC`, `Options.InventoryZone`).
- Packets are limited to 16 KiB (upstream's read size). Upstream had no
  multi-packet (`size`/`data` base64 chunk) support and neither does ReOpenedSpy.

### Errors

`TXN=<txn>`, optional `TID`, `errorContainer=[]`, `errorCode=<n>`. Custom
errors (21) add `errorContainer.0.fieldName` and `errorContainer.0.fieldError`.

| Code | Meaning (from upstream's list in `FESLPeer.h`) |
| --- | --- |
| 21 | custom field error (`Account.EmailAddress`, `Account.ScreenName`) |
| 99 | system error |
| 101 | no account found with the specified name |
| 121 | too many unauthorized login attempts (ReOpenedSpy: rate limit) |
| 122 | password does not match |
| 160 | account (name) exists |
| 182 | no error (the success reply of AddSubAccount and NuAddPersona) |

Account errors map as upstream `handle_web_error`: unique nick in use 160;
no such user 101; e-mail in use or invalid 21 `Account.EmailAddress`; nick or
unique nick invalid 21 `Account.ScreenName`; other named errors (invalid
credentials, banned, disabled, user exists, nick in use, last profile) 122;
any other failure (storage, network) 99.

## Messages

Client to server unless noted; every reply below goes to the requester.

| Type, TXN | Request fields | Reply |
| --- | --- | --- |
| fsys Hello | (any) | fsys Hello: `domainPartition.domain`, `messengerIp`, `messengerPort`, `domationPartition.subDomain` (sic), `activityTimeoutSecs=240`, `curTime="<date GMT>"`, `theaterIp`, `theaterPort`; then fsys MemCheck id 0: `memcheck.[]=0`, `type=0`, `salt=<unix time>` |
| fsys MemCheck, Ping | | none |
| fsys Goodbye | | none; the server closes the connection |
| server: fsys Ping | | sent with id 1 every 120 s: `TXN=Ping`, `TID=<seconds since start>` |
| acct Login | `name`, `password`, `returnEncryptedInfo`; or `encryptedInfo` | `lkey`, `displayName` (account name), `userId`, `profileId` (account profile), `encryptedLoginInfo` (when set), `entitledGameFeatureWrappers.[]=<n>` and per feature `.gameFeatureId`, `.status`, `.entitlementExpirationDays` (-1 for none), `.entitlementExpirationDate` (`"<date GMT>"` or empty), `.message` (`"<url-encoded>"` or empty); the `.[]` line is left out when there are none |
| acct NuLogin | `nuid` (e-mail), `password`, `returnEncryptedInfo`; or `encryptedInfo` | `lkey`, `displayName`, `userId`, `profileId`, `encryptedLoginInfo` |
| acct GetSubAccounts | | `subAccounts.[]=<n>`, `subAccounts.<i>="<persona>"`; deferred until a login has fetched the personas (never answered before a login) |
| acct NuGetPersonas | | `personas.[]=<n>`, `personas.<i>="<persona>"`; deferred like GetSubAccounts |
| acct LoginSubAccount, NuLoginPersona | `name` | `lkey`, `profileId` (persona), `userId`; 101 when the persona is not the account's |
| acct AddSubAccount, NuAddPersona | `name` | error reply with code 182 on success; account errors as above |
| acct DisableSubAccount | `name` | `TXN` and `TID` only; 101 when not the account's persona; 99 when deleting fails |
| acct AddAccount | `name`, `password`, `email`, `countryCode`, `zipCode`, `DOBDay`, `DOBMonth`, `DOBYear` | `userId`, `profileId`; empty e-mail or invalid e-mail: 21 `Account.EmailAddress` "The specified email was invalid. Please change it and try again."; name taken: 160; anything else: 99 |
| acct GetAccount | | `parentalEmail` (upstream's fixed EA address), `countryCode`, `countryDesc="<name>"`, `thirdPartyMailFlag=0`, `dobDay`, `dobMonth`, `dobYear`, `name` (account nick), `email`, `profileID`, `userId`, `zipCode`, `gender` (M when sex is 0, else F), `eaMailFlag=0` |
| acct UpdateAccount | `email`, `countryCode` (others ignored) | `TXN`/`TID`; changes the e-mail, then the account profile's country, each only when sent and different; account errors as above |
| acct GameSpyPreAuth | | `challenge=<url-encoded>` (when not empty), `ticket=<url-encoded>`, for the selected persona, else the account profile; 122 on any failure |
| acct GetCountryList | | `countryList.<i>.description="<name>"`, `countryList.<i>.ISOCode`: countries in the Americas or Europe except the Caribbean, plus a fixed list (AU NZ PR ZA CN JP HK GU KR PH EG LY IN PK AF MY ID SG TH), sorted by name |
| acct GetTos | | **fsys** GetTos: `tos="<terms of service>"` |
| acct GetTelemetryToken | | `telemetryToken="teleToken"`, `enabled=0`, `disabled=1` |
| acct RegisterGame | | `TXN`/`TID` |
| acct SendAccountName, SendPassword | | none |
| subs GetEntitlementByBundle | | subs: `EntitlementByBundle.[]=0` |
| dobj GetObjectInventory | `domainId`, `subdomainId`, `partitionKey`, `objectIds.[]`, `objectIds.<i>` | dobj: `entitlements.[]=<n>`, then per item `entitlements.<i>editionNo`, `objectId`, `dateEntitled` (url-encoded date, no quotes), `useCount`, `entitleId` (no dot after the index, as upstream); no reply without `objectIds.[]` |
| anything else | | none (logged) |

### Saved logins (encryptedInfo)

Upstream `StringCrypter` (key file `OPENSPY_FESL_STRCRYPT_PKEY`): when a
login asks `returnEncryptedInfo=1`, the server seals `\name\<n>\password\<p>`
(NuLogin: `\nuid\...`) with RSA PKCS #1 v1.5 using its key, base64-encodes
it, and returns it URL-encoded as `encryptedLoginInfo`. The client sends it
back later as `encryptedInfo`; the server URL-decodes, decrypts, and reads
the name, password and `returnEncryptedInfo` from the backslash pairs. A
sealed string that does not decrypt, or a server without a key, gets 101.
The string is returned (as received) in the reply of every later login on
the connection, as upstream.

## State

Per connection: the sequence counter, the logged-in user and account
profile, the session key, the selected persona, the persona list (fetched
after each login), pending GetSubAccounts/NuGetPersonas, the sealed login
string, and the last ping time. Nothing is shared between connections.
Entitlements: the title's built-in features and items (`Options.Features`,
`Options.Inventory`), then the account's rows in storage domain `fesl`
(by user ID and game ID; a stored feature replaces a built-in one with the
same ID; a stored item with a built-in item's entitle ID is skipped).

Timeouts: a connection that sends nothing for 240 s is closed (the
framework's idle timeout, `IdleTimeout`); the server pings every 120 s
(`Run`).

## Options and dependencies

`fesl.New(rt, fesl.Deps{Accounts, Store}, fesl.Options{...})`.

| Option | Upstream | Meaning |
| --- | --- | --- |
| `Name` | | listener name in logs (BF2142: `fesl-bf2142`) |
| `GameID` | `OPENSPY_FESL_GAMEID` | catalog game for stored entitlements and the stats gamename |
| `DomainPartition`, `SubDomain` | `OPENSPY_FESL_DOMAIN_PARTITION`, `_SUBDOMAIN` | Hello fields |
| `MessagingHost`, `MessagingPort` | `OPENSPY_FESL_MESSAGINGHOSTNAME`, `_MESSAGINGPORT` | Hello `messengerIp`, `messengerPort` |
| `TheaterHost`, `TheaterPort` | `OPENSPY_FESL_THEATREHOSTNAME`, `_THEATREPORT` | Hello `theaterIp`, `theaterPort` |
| `TermsOfService` | `OPENSPY_FESL_TOS_PATH` (file contents) | GetTos text |
| `Crypter` | `OPENSPY_FESL_STRCRYPT_PKEY` | saved-login key (nil: refused) |
| `Features`, `Inventory` | web backend repositories | built-in entitlements |
| `PingInterval` | `FESL_PING_TIME` (120 s) | ping interval; idle timeout is twice this |
| `InventoryZone` | | `%Z` of inventory dates (`UTC`) |

`Deps.Store` (may be nil) is `storage.FESL`'s `FESLGameFeatures` and
`FESLInventory`.

### Accounts (consumer interface)

`Deps.Accounts` is implemented by the accounts service. EA accounts are
GameSpy users with partner code 20; each has a hidden account profile in
namespace 1 whose unique nick is the EA account name, and personas in
namespace 2 (upstream `FESL_ACCOUNT_NAMESPACEID`, `FESL_PROFILE_NAMESPACEID`).
Errors are the package's sentinels (`fesl.ErrNoSuchUser`, ...), wrapped or
not; any other error counts as a backend failure.

| Method | Required behavior (upstream web backend) |
| --- | --- |
| `Login(req)` | `UniqueNick` set: the profile with that unique nick in `NamespaceID` whose user has `PartnerCode`; `Email` set: the user with that e-mail and partner code, and its profile in `NamespaceID` (zero `Profile` when it has none). No match: `ErrNoSuchUser`. Password: the stored password, or its hex MD5 (`AuthController.PostLogin`); else `ErrInvalidCredentials`; banned or disabled accounts `ErrAccountBanned`/`ErrAccountDisabled`. Success creates a session for app `req.App` ("FESL") and returns its key, at most 26 characters (upstream: the first 12 bytes of an MD5 as 24 lower-case hex digits, "due to limitations of BF2142") |
| `Register(r)` | `UserController.PerformRegister`: e-mail invalid `ErrEmailInvalid`. With an existing user for e-mail and partner code: unique nick taken in the namespace gives `ErrUniqueNickInUse` when the password matches, else `ErrUserExists`; otherwise a matching password adds the profile to that user, a wrong one is `ErrUserExists`. Without one: unique nick taken `ErrUniqueNickInUse`, else create the user and the profile (nick, unique nick, namespace, country, zip code, birth date) |
| `Profiles(userID, partnerCode, namespaceID)` | the user's non-deleted profiles in that namespace, in a stable order (upstream: by ID) |
| `CreateProfile(userID, namespaceID, nick, uniqueNick)` | unknown user `ErrNoSuchUser`; invalid unique nick `ErrUniqueNickInvalid`, invalid nick `ErrNickInvalid`; unique nick taken in the namespace (within the partner code) `ErrUniqueNickInUse`; returns the new profile |
| `DeleteProfile(profileID)` | deletes (upstream: marks deleted) the profile; `ErrNoSuchUser` when unknown, `ErrCannotDeleteProfile` for a user's last profile (upstream rule; the account profile keeps personas from being last) |
| `UpdateEmail(userID, email)` | e-mail used by another user of the same partner code: `ErrUserExists` (upstream) or `ErrEmailInUse`; invalid: `ErrEmailInvalid` |
| `UpdateCountry(profileID, countryCode)` | sets the profile's country code |
| `AuthTicket(profileID)` | GameSpy pre-auth ticket for GP (`Presence/AuthController.GenAuthTicket`): unknown profile `ErrNoSuchUser`; else a ticket (upstream: base64 JSON with profile ID, user ID and expiry one day ahead) and its challenge (upstream: base64 RSA signature of the ticket), both non-empty; GP's pre-auth login must accept them |

Upstream's web backend also announced every new session on RabbitMQ
(`auth.events`) so FESL could close duplicate logins; see Upstream.

## Stats

`Report` counts each connection with a persona selected as online in the
title's catalog gamename (BF2142: `stella`), keyed `pid:<persona ID>` so a
persona also signed in to GP counts once.

## Logging

At info: `fesl login accepted` (userid, profileid, txn), `fesl login
rejected` (name, reason), `fesl persona selected`, `fesl persona created`,
`fesl persona refused`, `fesl persona deleted`, `fesl persona not deleted`,
`fesl account created`, `fesl account refused`, `fesl preauth ticket issued`
(profile ID only), `fesl preauth refused`, `fesl user left`, `fesl unknown
command` (type, txn). Commands at debug. Passwords, session keys, sealed
logins and tickets are never logged.

## Upstream

Ported from openspy-core `code/FESL` (`main.cpp`, `server/FESLDriver.*`,
`FESLPeer.*`, `FESLServer.*`, `commands/basic/*`, `commands/nu/*`,
`tasks/*`), `code/core/SSL/OpenSSL/SSL/*` (`SSLTCPDriver`, `SSLPeer`,
`StringCrypter`, `Base64`), `code/core/OS/KVReader.cpp` and `url_encode`;
openspy-web-backend `Controllers/FESL/*`, `Repository/GameFeatureRepository.cs`,
`Repository/ObjectInventoryRepository.cs`, `Models/EA/*`, and
`Models/Country.cs` (the country table, generated into
`internal/service/fesl/countries.go`).

Intentional differences:

- **Transport.** Upstream used OpenSSL (SSL 3.0 at the time, later TLS only);
  ReOpenedSpy implements SSL 3.0 itself and can hand TLS clients to crypto/tls.
  SSL 2.0 (Medal of Honor: Pacific Assault) is not supported.
- **Framing.** Upstream treated each socket read as exactly one packet;
  ReOpenedSpy frames by the header length, so split or coalesced packets work.
- **Body parsing.** A value runs to the end of its line; upstream cut it at
  a second `=`.
- **Entitlements.** Upstream's backend returned hard-coded entitlements for
  game 1324 only; they are the BF2142 title's built-in options here, and
  accounts may have more in storage (by user ID, not upstream's profile ID,
  which its backend ignored).
- **TIDs.** GetObjectInventory's reply carried an uninitialized TID
  upstream; it carries the request's. After `encryptedInfo`, upstream read
  `TID` from the decrypted string (so dropped it); ReOpenedSpy uses the
  request's.
- **NuLogin.** Upstream's email login sent no profile lookup, so the
  backend created no session: `lkey` and `displayName` were empty and
  `profileId` 0. ReOpenedSpy returns the account profile and a session key.
- **NuAddPersona** replied `TXN=AddSubAccount` upstream (wrong callback);
  it replies `TXN=NuAddPersona`.
- **NuLoginPersona** for an unknown persona got no reply upstream; it gets
  101 like LoginSubAccount.
- **UpdateAccount** treated a missing `email` key as an empty e-mail and
  wrote it; ReOpenedSpy changes only fields that are sent. Upstream also left its
  cached e-mail stale after an e-mail-only change.
- **Rate limit.** Logins are subject to the process's per-IP authentication
  limit; refused attempts get 121.
- **Duplicate logins.** Upstream's driver closed (fsys Goodbye) a connection
  whose user, profile and session key matched a new session's; the key never
  matches a new session's, so it never fired. Nothing is closed in ReOpenedSpy.
- **Not logged in.** As upstream, account commands do not check for a login;
  they act on user ID 0, which the accounts service rejects.
- **Countries** come from the embedded table, sorted by name with a
  case-insensitive ordinal sort (upstream: .NET culture-sensitive OrderBy;
  same order for this ASCII table).

## Retail tests

Not yet verified against a real game:

- BF2142's ProtoSSL negotiates SSL 3.0 with RC4 (which suite it prefers) and
  sends an SSL 3.0 (not SSL 2.0-compatible) ClientHello.
- Which certificates BF2142 accepts (the issuer-name weakness described
  above; whether upstream's empty-name certificate works with the unpatched
  client; RSA key sizes above 1024 bits).
- Whether patched clients offering TLS work through `Config.TLS`.
- The Hello values BF2142 needs for messaging and theater (upstream's compose
  file set none).
- That BF2142 accepts the inventory keys without the dot
  (`entitlements.0editionNo`) and the GetTos reply as an `fsys` packet.
- Whether BF2142 limits personas to four (error 163 in upstream's list is
  never sent).
- Whether clients echo the server Ping and what they do with its TID.

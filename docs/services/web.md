# Web services

Packages `internal/service/web` (mux) and `internal/service/web/<name>`:
`auth`, `commerce`, `competition`, `sake`, `gamestats`, `gsa`; helpers
`soapxml` (ElementTree-compatible XML), `gscert` (login certificates) and
`jsvalue` (ordered JSON and JavaScript string conversions). Battlefield
2142's stats site and snapshot processor live in `internal/games/bf2142/stats`
([stats.md](../games/bf2142/stats.md)), Black Hawk Down's leaderboards in
`internal/games/blkhwkdnps2` ([leaderboards.md](../games/blkhwkdnps2/leaderboards.md)). Storage domain: `sake`
(`internal/storage/sake.go`, migration `0006_sake.sql`).

## Role

GameSpy titles reach these services over plain HTTP on port 80 by host name.
OpenSpy ran each as its own process (Python under uWSGI, Node, C#) behind
nginx. ReOpenedSpy serves all of them from one `http.Handler` (`web.Mux`) on a
loopback listener; a reverse proxy on port 80 forwards every GameSpy host to
it unchanged and the mux routes by `Host` and path.

| Service | Package | Protocol |
| --- | --- | --- |
| AuthService | `auth` | SOAP: `LoginProfile`, `LoginUniqueNick`, `LoginRemoteAuth`, `LoginPs3Cert`; answers carry a signed login certificate |
| CommerceService (Direct2Game) | `commerce` | SOAP: `GetStoreAvailability`, `GetPurchaseHistory` (fixed stubs) |
| CompetitionService (ATLAS) | `competition` | SOAP: `CreateSession`, `CreateMatchlessSession`, `SetReportIntention`, `SubmitReport` (DIME), `CheckProfileOnBanList` |
| StorageService (SAKE) | `sake` | SOAP records, ratings, search; `SakeFileServer` upload and download |
| Stats files | `gamestats` | Text and XML stats of Tony Hawk's and Mortal Kombat titles (os-gamestats-web); games' own pages (Black Hawk Down leaderboards) |
| GameSpy Arcade | `gsa` | MOTD, version check, software catalog, portraits, user files, chat clubs (gsa-motd-web) |
| BF2142 stella | `games/bf2142/stats` | Stats site (`*.aspx`) and news XML |
| Black Hawk Down news | `games/blkhwkdnps2` | ANNOUNCEMENTS list and messages (text) |
| Mortal Kombat sites | `games/kombat` (Armageddon `games/mkarmps2`, Deception `games/mkdeceptionps2`) | Server info, player stats, rankings and news (XML and text) |

## Host names and routes

`web.DefaultRoutes(web.Handlers{...})` builds this table (from upstream's
`compose/nginx-conf/default.conf`; GameSpy Arcade's own hosts from the
comments in gsa-motd-web `index.js`). A `*.` pattern matches any subdomain
(the game name is the first label) but not the bare domain.

| Host | Paths | Handler |
| --- | --- | --- |
| `*.auth.pubsvs.gamespy.com` | all (clients post to `/AuthService/AuthService.asmx`) | `auth` |
| `*.d2g.pubsvs.gamespy.com` | all (`/commerce/1.0/...`) | `commerce` |
| `*.comp.pubsvs.gamespy.com` | all (`/ATLAS/...`) | `competition` |
| `*.sake.gamespy.com` | `/SakeFileServer/upload.aspx`, `/SakeFileServer/download.aspx`, any other path for SOAP (`/SakeStorageServer/StorageServer.asmx`) | `sake` |
| `motd.gamespy.com`, `*.motd.gamespy.com`, `gamespyarcade.com`, `www.gamespyarcade.com`, `www.gamespyid.com`, `webservices.gamespyid.com` | `/thug/`, `/thug2/`, `/thps7ps2/web/thaw_`, `/thugpc/`, `/thug2pc/`, `/thawpc/web/thaw_`, and the Mortal Kombat folders whose site is off (`/mkarmps2/`, `/mkarmpalps2/` with `REOPENEDSPY_MKA_STATS=false`; `/mkdeceptionps2/`, `/mkdeceppalps2/` with `REOPENEDSPY_MKD_STATS=false`) | `gamestats` |
| `gamestats.gamespy.com`, `*.gamestats.gamespy.com` | the same prefixes, `/blkhwkdnps2/bhd_score2.asp`, `/blkhwkdntsps2/bhdts_score2.asp` (on the MOTD hosts too) | `gamestats` |
| `gamestats.gamespy.com`, `*.gamestats.gamespy.com` | `/mkarmps2/`, `/mkarmpalps2/` | Mortal Kombat: Armageddon's site ([mkarmps2](../games/mkarmps2/README.md#stats-site)), through `Handlers.Extra` |
| `gamestats.gamespy.com`, `*.gamestats.gamespy.com` | `/mkdeceptionps2/`, `/mkdeceppalps2/` | Mortal Kombat: Deception's site ([mkdeceptionps2](../games/mkdeceptionps2/README.md#stats-site)), through `Handlers.Extra` |
| MOTD hosts | everything else (`/motd/`, `/software/`, `/users/`, `/aunit1.asp`, `/bundle.asp`, `/`) | `gsa` |
| `stella.prod.gamespy.com` | all | BF2142 stella |
| `www.novalogic.com`, `novalogic.com` | `/rebellion/...` | Black Hawk Down news ([announcements](../games/blkhwkdnps2/announcements.md)), a game route added through `Handlers.Extra` |

Anything else answers 404. DNS for these names must point at the proxy.
[web-nginx.conf](web-nginx.conf) is a sample server block. The client
address is the peer's, or `X-Real-IP` / the last `X-Forwarded-For` entry
when the peer is a loopback proxy (`web.ClientIP`).

## AuthService

Requests are SOAP envelopes in namespace `http://gamespy.net/AuthService/`;
the `SOAPAction` header selects the operation and must match exactly,
quotes included (`"http://gamespy.net/AuthService/LoginProfile"`). Before
parsing, `<s1` and `</s1` are rewritten to `<ns1`/`</ns1` (upstream's PS3
fix: that client declares `ns1` and writes `s1`).

| Operation | Request fields | Behavior |
| --- | --- | --- |
| `LoginProfile` | `profilenick`, `email`, `partnercode`, `namespaceid`, `password/Value` | `Accounts.LoginNick` |
| `LoginUniqueNick` | `uniquenick`, `partnercode`, `namespaceid`, `password/Value` | `Accounts.LoginUniqueNick` |
| `LoginRemoteAuth` | `authtoken`, `challenge` | `Accounts.LoginAuthToken` (pre-auth token from GP or `LoginPs3Cert`) |
| `LoginPs3Cert` | `npticket` (ignored) | Issues a pre-auth token for `PS3ProfileID`: `authToken`, `partnerChallenge` |

`password/Value` is hex of PKCS#1 v1.5 RSA encryption with the signing key's
public half (the key games carry). A partner code above 1000 is treated as 0
(upstream: some games send their product ID). The per-IP authentication rate
limit and password-hash slots of `Runtime.Access` apply to the two password
logins.

The response is `<ns1:<Op>Result>` with `responseCode` first: 0 success, 2
user not found, 3 invalid password, 4 invalid profile, 7 server error
(malformed request, undecryptable password, rate limited). On success it is
followed by `peerkeyprivate` and `certificate`:

| Certificate element | Value |
| --- | --- |
| `length`, `version` | `0`, `1` |
| `partnercode`, `namespaceid`, `userid`, `profileid` | From the login (the user's partner code) |
| `expiretime` | Session expiry, Unix seconds |
| `profilenick`, `uniquenick` | Profile names |
| `cdkeyhash` | `D41D8CD98F00B204E9800998ECF8427E` (upstream's fixed MD5 of nothing) |
| `peerkeymodulus`, `peerkeyexponent` | Peer key, lowercase hex padded to even length (`010001`) |
| `serverdata` | 128 random bytes, lowercase hex |
| `signature` | Uppercase hex PKCS#1 v1.5 RSA signature (MD5) |

The signed bytes are `length`, `version`, `partnercode`, `namespaceid`,
`userid`, `profileid`, `expiretime` as 32-bit little-endian integers, then
the UTF-8 `profilenick`, `uniquenick`, `cdkeyhash`, then the raw modulus,
exponent and server data (`gscert.Certificate.SignedBytes`, from
`CryptoWriter.generate_signature`). `peerkeyprivate` is the peer key's
private exponent in the same hex form.

Responses are serialized as Python's `ET.tostring(..., encoding='utf8')`
wrote them: `<?xml version='1.0' encoding='utf8'?>` and a newline, the
envelope as `SOAP-ENV`, the service namespace as `ns1` (namespace
declarations on the root, sorted by prefix), empty elements as `<x />`,
text escaping only `&`, `<`, `>`.

## CommerceService

Namespace `http://gamespy.net/commerce/`. The request must be XML.
`"http://gamespy.net/commerce/2009/02/CatalogService/GetStoreAvailability"`
answers `status/code` 0 and `storestatusid` 10;
`".../PurchaseService/GetPurchaseHistory"` answers `status/code` 0 and
`orderpurchases/count` 0. Other actions: 400.

## CompetitionService (ATLAS)

Namespace `http://gamespy.net/competition/` for requests and responses.
Every operation but `CheckProfileOnBanList` carries the login certificate
(same elements as above, in this namespace), verified with the AuthService
key (MD5 or SHA-1 signature). Results: 0 success, 7 report invalid (unknown
session), 8 certificate invalid (missing element or bad signature), 9
missing parameter. Malformed values (non-numeric integers, bad hex, a csid
that is not 24 hex digits, a truncated report) answer HTTP 500 as upstream's
uncaught exceptions did.

| Operation | Fields | Response |
| --- | --- | --- |
| `CreateSession` | `certificate`, `gameid`, `platformid` (optional) | `CreateSessionResponse/CreateSessionResult`: `result`, `csid`, `ccid` |
| `CreateMatchlessSession` | same | `CreateMatchlessResponse/CreateMatchlessResult` (upstream's names) |
| `SetReportIntention` | `certificate`, `csid`, `ccid` (unused), `authoritative`, `gameid` | `result`, `ccid` |
| `SubmitReport` | DIME message: SOAP record, then the binary report | `result` |
| `CheckProfileOnBanList` | `HostProfileId`, `HostPlatformId` | `result` 0, `UserConfig` (`ProfileID`, `PlatformID`, `IsBanned` false) |

Session and connection IDs are MongoDB-style: 24 hex digits (4-byte time,
8 random bytes). A session's creator gets an intention with authoritative 0;
`SetReportIntention` upserts the (game, profile, session) intention and
returns its ID. A report is stored with its session; the binary report is
decoded (`modules/ScReportParser.py`) into JSON: `roster`
(`connection_id`, `team`), `auth_data`, `result_section`
(`player_results`, `team_results`), `game_keys`, `player_keys`,
`team_keys` (key ID to value; int32, int16, byte, 7-bit-length string,
little-endian float; an unknown type ends its section, as upstream).

## StorageService (SAKE)

Requests use namespace `http://gamespy.net/sake` and SOAP actions
`"http://gamespy.net/sake/<Op>"`. `CreateRecord` answers in
`http://gamespy.net/sake`; every other operation in
`http://gamespy.net/sake/` (trailing slash), exactly as upstream. Each
response is `<Op>Response` holding `<Op>Result` (a result string) and the
operation's other elements as siblings of the result.

Authentication: `loginTicket` is the GP session key (`Sessions`);
`gameid` names the game. Result strings: `Success`, `RecordNotFound` (also
for a table that never held a record: upstream returned it instead of
`TableNotFound` "to trick games into using it anyways"), and
`LoginTicketInvalid`.

| Operation | Fields | Behavior |
| --- | --- | --- |
| `CreateRecord` | `tableid`, `values/RecordField` | Creates the caller's record; `recordid` (numbered from 1 per game and table) |
| `UpdateRecord` | `tableid`, `recordid`, `values` | Merges fields into the caller's record |
| `DeleteRecord` | `tableid`, `recordid` | Deletes the caller's record |
| `GetMyRecords` | `tableid`, `fields/string` | The caller's records |
| `GetSpecificRecords` | `tableid`, `recordids/int`, `fields` | Those records, any owner |
| `SearchForRecords` | `tableid`, `fields`, `filter`, `sort`, `offset`, `max`, `ownerids/int` | Filtered, sorted, paged records |
| `GetRecordCount` | `tableid`, `filter` | `count` |
| `RateRecord` | `tableid`, `recordid`, `rating` | Stores the caller's rating; `numRatings`, `averageRating` |
| `GetRecordLimit` | — | `limitPerOwner` 5000, `numOwned` 1 (upstream's constants, no login check) |
| `GetRandomRecords` | — | Upstream's stub: `Success` and empty `values`; with `tableid`, `fields`, `gameid` it returns up to `max` random matching records |
| `GetRandomRecord` | `tableid`, `fields`, `filter` | One random matching record |

Values are `RecordField` elements `name` + `value/<type>Value/value`, with
types `asciiString`, `unicodeString`, `byte`, `short`, `int`, `float`,
`boolean`, `dateAndTime`, `binaryData` (the first present, in that order).
`values` holds one `ArrayOfRecordValue` per record and, per requested field
in request order, a `RecordValue` (`name`, `<type>Value/value`). Reserved
fields `recordid`, `ownerid`, `row` (1-based position) and `tableid` (its
text, still as `intValue`) are always written; `num_ratings`,
`average_rating` and `my_rating` are written when the record has no field of
that name; other fields the record lacks are skipped (as upstream). Floats
are printed as Python's `repr` (`100.0`, `1e+16`), booleans `true`/`false`,
dates `2006-01-02T15:04:05Z` (milliseconds when set).

The filter language is OpenSpy's, not GameSpy's SQL-like one: a tokenizer
with `=`/`==`, `and`/`&&`, `or`/`||`, `>`, `>=`, `<`, `<=` (operators match
case-insensitively at any token start, so a field named `orders` reads as
`or`), quoted strings, integers, and identifiers; no parentheses; precedence
comparison > and > or. A comparison is `field op literal`; it matches only
values of the same type class as MongoDB did (a string never equals a
number), missing fields never match. Identifiers other than `ownerid`,
`tableid`, `recordid`, `row` are fields. Structurally invalid filters (a
bare value, a number on the left, an operator missing an operand) answer
HTTP 500. `sort` is `field [desc], ...`; mixed types sort in MongoDB's type
order; ties keep record ID order. A negative `offset` or a `max` below 1 is
HTTP 500 (MongoDB rejected them).

Files: `POST /SakeFileServer/upload.aspx?gameid=G&pid=P` with
`multipart/form-data`; the last form field's name is the file name and its
first value the data. Success: 200 with `Sake-File-Id` and
`Sake-File-Result: 1`; a missing `gameid`/`pid` or a body that is not
multipart: 400 with `Sake-File-Result: 0`. The same (game, profile, name)
keeps its file ID. `GET /SakeFileServer/download.aspx?gameid=G&pid=P&fileid=F`
returns the data (`application/octet-stream`, `Content-Disposition:
attachment; filename="<name>"`), 404 when not the owner's, 400 when a
parameter is missing. Upload hooks (`Options.FileRecords`, per game ID) also
write the file ID into the uploader's first record of a table; upstream did
this for Saints Row 2 (game 2110: table `user_file_storage`, `filename` =
`MPStorage`, `file_id`).

## Stats files (os-gamestats-web)

Per Tony Hawk's site (`gamestats.UpstreamTHPS`: prefix, game ID, ratings
limit 20): `hs_at.txt`, `bc_at.txt` (`high_scores_alltime`,
`best_combos_alltime`), `hs_mo.txt`, `bc_mo.txt` (`*_recent`, preceded by
the document's date as `M/D/YYYY` with a zero-based month) print
`Level:<name>` and `score:rating:nick` lines from the game's leaderboard
document (base key ""); `ratings.txt` prints `highscore:rating:last_name` of
the game's best-rated player pages. Missing values print as JavaScript did
(`undefined`). Per Mortal Kombat prefix (`UpstreamMK`, all game 986 upstream):
`GetHOFStats.asp` / `GetOnlineStats.asp` write `HOFStats` / `OnlineStats`
(`tagName`, `rootAttributes`, `pages` with `columns`, `sorts`, `entries`) as
XML; `GetServerInfo.asp` the date (zero-based month, year minus 1900) and
age limits 13; `GetPlayerStats.asp` upstream's fixed stub player;
`news/news.html` and `news/news_file_1.txt` the news options. No upstream
code fills these documents; operators or another processor must. Armageddon
and Deception cannot use these stubs (the stub player's ID never matches,
and the news index needs `articles="10"`), so their folders are their own
sites unless `REOPENEDSPY_MKA_STATS=false` or `REOPENEDSPY_MKD_STATS=false`.

`Options.Pages` adds games' own pages by exact path; the web wiring adds
Black Hawk Down's two leaderboards there
([leaderboards.md](../games/blkhwkdnps2/leaderboards.md)).

## GameSpy Arcade (gsa-motd-web)

| Path | Behavior |
| --- | --- |
| `GET /motd/motd.asp`, `.aspx` | Empty (tracking only) |
| `GET /motd/vercheck.asp`, `.aspx` | `\newver\0` |
| `GET /motd/validate.asp?cookie=N` | `\isreg\1\cookie\<f(N)>\` with upstream's transform (`ValidateSubscriptionHandler.js`) |
| `GET /software/services/index.aspx?mode=files&services=A\B&since=T` | Per service modified at or after T: `[name]`, `fmt=`, `fsvid=`, `file=num1\num2\md5` |
| `mode=full[&services=...]` | `[name]`, `fpmt=`, the service keys |
| `mode=modified&since=T[&productid=P]` | `name - detection services files` (Unix times) for visible active services changed after T |
| `mode=detect&since=T[&productid=P]` | `[name]`, `dmt=`, detection keys, newest first |
| `GET /software/...` | Files under `StaticDir` (the file hashes above read `StaticDir/services/<name>/<fsvid>/<file>`) |
| `GET /software/welcome.asp`, `/software/eula/`, `/aunit1.asp`, `/software/banner.html` | Placeholder texts |
| `POST /bundle.asp` | Empty |
| `POST /software/imglib/ppost.asp?pid&picnum&ppass`, `ippost.asp` | Portrait (96x96) or chat icon (20x16) after a password check: `GSIOK` or `GSIERR: ...` |
| `GET /software/imglib/portraits/user/<path>.<ext>`, `icons/user/...` | Stored image |
| `POST /software/imglib/userfilepost.asp?pid&fname` (`data=`) | Stores a file (no password, as upstream): `GSIOK` |
| `GET /software/imglib/userfiles/<path>` | Stored file |
| `GET /software/chatclubs/club.aspx?cmd=...` | `create`/`modify`: saves a chat club (`OK_CREATE\chan\title[\pw]`); `getpw`: `OK_GETPW\`; `destroy`: `ERR_FAILURE\...`; else `ERR_CLUBLIMIT\...` |
| `GET /users/features.asmx/GetFeatures` | Feature IDs 10013 and 10007 |

Paths match case-insensitively with an optional trailing slash (Express).
Portrait paths are GSA's: `pid/1000000 / (pid%1000000)/1000 / pid%1000 /
0(picnum%10+1000)`; user files `.../pid%1000/<fname>`. The catalog
(`gsa_*` tables, upstream's `MOTDWeb.sql`) is cached for `CatalogTTL`.

## Options

| Package | Option | Default | Meaning |
| --- | --- | --- | --- |
| `auth` | `SigningKey` | required | Signs certificates, decrypts passwords; its public half verifies ATLAS certificates |
| `auth` | `PeerKey` | required | Key pair given to clients (`peerkey*`) |
| `auth` | `AuthTokenExpiry` | 1h | `LoginPs3Cert` token lifetime |
| `auth` | `PS3ProfileID` | 0 (refuse, code 2) | Profile `LoginPs3Cert` logs in (upstream: a stub account) |
| `commerce` | `StoreStatusID` | 10 | `storestatusid` |
| `competition` | `CertificateKey` | required | AuthService public key |
| `sake` | `FileRecords` | none | Upload hooks by game ID |
| `sake` | `RecordLimit`, `NumOwned` | 5000, 1 | `GetRecordLimit` answers |
| `sake` | `MaxBody`, `MaxFile` | 1 MiB, 16 MiB | Body limits |
| `gamestats` | `THPS`, `MK` | upstream tables | Sites |
| `gamestats` | `NewsIndex`, `NewsFile` | upstream index, a neutral welcome | MK news |
| `gamestats` | `Pages` | none | Games' pages by path |
| `gsa` | `ProductID` | 60 | Product of catalog queries without `productid` |
| `gsa` | `StaticDir` | none | `/software/` files and hash sources |
| `gsa` | `CatalogTTL` | 1m | Catalog cache |
| `gsa` | texts, `MaxUpload` | placeholders, 1 MiB | Placeholder pages, upload limit |

## Collaborators

- **Needs.** `auth.Accounts` (accounts service), `sake.Sessions` and the
  stella `Sessions` (GP session keys), `gsa.Passwords` and `gsa.ChatClubs`
  (accounts, peerchat), BF2142 `Profiles` and `Snapshots` (accounts, gstats
  persist); storage domain `sake` for everything else.
- **Provides.** `auth.Service.PublicKey` for the competition service.

## Upstream

Ported from `webservices/` (AuthService, CommerceService, CompetitionService,
StorageService: every handler and module), `os-gamestats-web`
(`Main.js`, `API/requests/*`), `gsa-motd-web` (`index.js`, `motd/*`,
`services/*`, `MOTDWeb.sql` schema), `compose/nginx-conf/default.conf`
(routes), and the web backend endpoints they called
(`openspy-web-backend`: `AuthController`, `Presence/AuthController`,
`AuthSessionRepository`, `SnapshotController`, `LeaderboardRepository`,
`PlayerProgressRepository`).

Intentional differences:

- One loopback listener and mux instead of one process per service; MongoDB,
  Redis and MySQL data live in PostgreSQL (`0006_sake.sql`).
- Keys: the signing key comes from a configured PEM file (PKCS#1 or #8) or
  is generated per start (1024-bit); the peer key is a separate key (upstream's
  compose used the signing key's own file, handing its private exponent to
  every client). Clients patched for OpenSpy carry OpenSpy's public key;
  serving them needs that key pair configured.
- An undecryptable password answers code 7 without a lookup (upstream asked
  the backend with a null password).
- `LoginPs3Cert` uses `PS3ProfileID` instead of upstream's fixed profile
  55697.
- SAKE `UpdateRecord` merges fields; upstream replaced the record's whole
  field set.
- SAKE booleans are stored as parsed (`true`/`1` true) and printed
  `true`/`false`; upstream stored Python's `bool(text)` (every non-empty
  text, including `false`, was true) and printed `True`.
- SAKE dates print as `xsd:dateTime` with `T`; upstream printed Python's
  `str(datetime)` plus `Z` (`2020-01-02 03:04:05Z`). Empty strings print
  empty; upstream printed `None`.
- SAKE `RateRecord` stores ratings and returns real totals (upstream: always
  0 and 0.0); `num_ratings`, `average_rating`, `my_rating` fields;
  `GetRecordCount` and `GetRandomRecord` exist (upstream: 400);
  `SearchForRecords` honors `ownerids` (upstream ignored it).
- The SAKE upload hook creates the record when the table is new (upstream's
  hook failed with TableNotFound, an HTTP 500 after storing the file).
- ATLAS DIME is parsed with standard padding first and upstream's padding
  (1-4 bytes, options ignored) as a fallback.
- Arcade chat clubs: `getpw` answers an empty password and `destroy` fails,
  which is what upstream did in effect (a response-object bug and a crash);
  both lack any authentication, so they are not made to work. `modify` is
  limited to the requester's own club channels (upstream rewrote any
  channel's properties). Placeholder texts are neutral instead of OpenSpy's.
- MK news file text is an option with a neutral default (upstream's text
  imitated the publisher's voice).
- Player search (stella) is capped at `SearchLimit`.

## Retail tests

- SAKE booleans `true`/`false` and dates with `T` are read by the SDK
  (upstream printed `True` and a space).
- Games tolerate skipped fields in SAKE `values` rows.
- `GetRandomRecord`, `GetRecordCount` request and response element names.
- Real ATLAS clients' DIME padding (which of the two parses applies).
- `CheckProfileOnBanList`, CommerceService stubs satisfy their games.
- PS3 `LoginPs3Cert` with a configured stub profile.
- xml-writer output (`<?xml version="1.0"?>` and a newline, `<x/>`) as the
  MK and stella news clients expect.
- GameSpy Arcade with an imported `MOTDWeb.sql` catalog; portrait formats
  other than BMP, GIF, JPEG and PNG (upstream used ImageMagick).

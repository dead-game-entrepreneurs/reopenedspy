# Battlefield 2142 stats

Package `internal/games/bf2142/stats`. Two parts: the snapshot processor
(upstream `bf2142-snapshot-processor`, C#) turns gstats game snapshots into
player pages, and the stella site (upstream `bf2142-stella_stats`, Node)
serves them to the game at `stella.prod.gamespy.com`. Both use the `sake`
storage domain's player progress pages and leaderboard documents, game ID
1324 (`stella`).

## Processor

`NewProcessor(log, ProcessorDeps{Snapshots, Pages}, ProcessorOptions)`;
`Run(ctx)` polls `Snapshots.PendingSnapshots` every 30 s (50 at a time),
applies every update of each snapshot, then marks it processed. Upstream
received the same snapshot over AMQP when an update with `complete` was
appended.

A snapshot update is the game server's key/value map. Keys matching
`(\w|-)+_<n>` are player `n`'s stats; `v<stat>-<id>_<n>` and
`w<stat>-<id>_<n>` are vehicle and weapon stats; other known keys are game
properties (`gm` game mode, `win` winning team, `mapend` end time in Unix
seconds, ...). The stat table (`fields_gen.go`) is generated from upstream's
`BF2142ServerInfo.cs`: each stat's key, C# type, handler and the pages that
show it. Players without a positive `pid` are skipped.

Per player, on page `player_info` (atomically):

1. Increment stats are added (`$inc`); for a vehicle or weapon present in the
   snapshot all its increment stats are added (0 when not sent).
2. Greater-equal stats keep the maximum (`$max`).
3. Set stats are written (`pid`, `nick`, constants `bp-1`=1, `ent-1..3`=0,
   `csgpm-*`, `ctgpm-*`, `trp`, `attp-*`; 0 when not sent). Values are stored
   as numbers when they read as numbers, as upstream's `ToString` then
   `int.TryParse`/`double.TryParse`.
4. Computed (one pass, from the document before it): `attp-1` (team 2) or
   `attp-0` +1; `win` (team = winning team) or `los` +1; `csgpm-<gm>` +
   commander time (`tac`) and `ctgpm-<gm>` + commander score (`cs`) (sic);
   `kgpm-<gm>` +1; `bksgpm-<gm>` and `brs` = max with the round's `gsco`;
   `acdt` first and `lgdt` last play day; `kdr` = `klls/dths`, `ovaccu` =
   `toth/tots`, `vkdr-<id>`, `wkdr-<id>`, `waccu-<id>` (`wbh/wbf`) for every
   vehicle (0-15) and weapon (0-42), 0 when the divisor is not positive and
   null when the dividend is missing. Then `wlr` = `win/los`.

The play day is midnight UTC of `mapend`. Then pages `player_info_<p>` for
`base`, `ply`, `titan`, `wrk`, `com`, `ovr`, `comp`, `veh`, `wep` are
replaced by the stats listed for them, in `player_info`'s key order, and
progress pages `player_progress_<p>` (`point`, `score`, `ttp`, `role`,
`flag`, `waccu`, `wl`, `twsc`, `sup`) get the day's entry: the player's
totals of that page's variables plus `date`, newest first, 25 days kept.

## Stella site

All answers are HTTP 200 `text/html`. A success is `O`, then per group an
`H` line (tab-terminated column names of the group's widest row) and `D`
lines (values as `(v || 0).toString()`), then `$\t<n>\t$` where n counts
one per `O`/`H`/`D` marker plus the UTF-16 length of every name and value.
A group whose first row's first value is null or undefined has no `D` lines.
Errors are `E\t<code>\n$\t<1+len(code)>\t$\n`: 404 unknown path, 104 no data
or invalid `gsa` session, 999 anything else.

`auth`: 24 hex digits is a GP session key checked against the profile in
`pid`; otherwise EACrypter-encoded: `]`→`/`, `[`→`+`, `_`→`=`, base64, then
one AES-128 block (EACrypter's tables are AES with key
`4CBB56AA780000C365FFEF4423122C2C`; the test suite checks this against a
port of the tables) whose bytes 8-11 are the profile ID (little-endian).
`gsa`, when present, must be a session key of that profile's user. `asof`
is the current Unix time, but only for an EACrypter `auth` (otherwise
undefined, printed `0`, which also drops header rows that start with it).

| Path | Answer |
| --- | --- |
| `getawardsinfo.aspx` | `pid nick asof`; page `awards` rows (or an empty award row) |
| `getbackendinfo.aspx` | `asof tid serverip cb`; `config`: game version, `rankSettings.setRank` lines, `rankSettings.save`, those lines again (upstream bug), `awards.setData` lines, from leaderboard `settings` (`scores`, `awards`); empty when missing |
| `getleaderboard.aspx?type&id&pos&after&pid&dogTagFilter&buddiesFilter` | `size asof`; the player's row (leaderboard row, else `pid nick playerrank countrycode rank Vet`); the page of leaderboard `type[_id]`, filtered by pid list (`pid`, the player's `player_dogtags` keys intersected with `buddiesFilter`, or `buddiesFilter`) |
| `getplayerinfo.aspx?mode&pid` | `asof cb`; the player's `player_info[_mode]` (or the leaderboard's first row) with `nick`/`subaccount` first; with `pid` that player's too, else the unlock list |
| `getplayerprogress.aspx?mode` | `asof pid`; page `player_progress_<mode>` (104 when missing) |
| `clearranknotification.aspx` | Sets `rnkcg` to the string `"0"` on `player_info` and `player_info_base`; `result OK` |
| `getrankinfo.aspx`, `rankchange.aspx`, `selectunlock.aspx` | `asof pid nick`; `result OK` |
| `getunlocksinfo.aspx` | `asof pid nick`; `AvCred 0`; upstream's ten unlock IDs |
| `playersearch.aspx?nick` | `pid asof`; `searchpattern *`; matching unique nicks in namespace 2, partner 20 |
| `validateplayer.aspx?pid&SoldierNick` | `pid nick spid asof`; `Ok`, `InvalidReportedNick`, `InvalidReportedProfileID`, or without a valid session pid 0, nick `INVALID <nick>` cut to 23 units and `InvalidAuthProfileID` |
| `EA2142News/English.xml`, `BF2142EANews/English.xml`, `BF2142ticker/English.xml` | News XML (options; upstream's placeholders by default) |

Leaderboard documents (`sake` leaderboards, base key = type) are arrays of
rows; lookups filter rows by `pid` (`$in`), count them, then slice
(`pos`-1, `after`; negative offsets count from the end).

## Upstream

Ported: `bf2142-snapshot-processor` (`SnapshotProcessor.cs`,
`PlayerSnapshotHandler.cs`, `PlayerInfo_ComputedHandler.cs`,
`PlayerInfoOutputHandler.cs`, `PlayerProgress_Handlers.cs`,
`BF2142SnapshotConverter.cs`, `BF2142ServerInfo.cs`, converters), and
`bf2142-stella_stats` (all of `API/`, `OpenSpy/`, `EACrypter.js`). Not
ported: `AwardsHandler.cs` (disabled upstream; its award write had no
filter), `ProcessorConfiguration` rank lookup (never called; `rnk` is never
computed upstream either).

Intentional differences:

- Unknown keys and unparsable values are skipped; upstream failed the whole
  snapshot (and failed on a missing `nick`, `tots` or `tt`).
- Vehicle and weapon IDs are read whole; upstream took the last digit, so
  IDs 10 and up were credited to 0-9. Vehicles 0-15 all exist (upstream's
  table repeated 8 and lacked 13).
- A day's progress entry is set to the day's totals; upstream added the
  totals to an existing entry on each further round that day.
- Updates and players are processed in order (upstream ran updates
  concurrently); players with pid 0 are skipped.
- A snapshot without `mapend` uses the processing day.
- Requests that crashed upstream's Node handlers (hung requests) answer
  `E 999`.
- No leaderboard builder exists upstream; documents must be loaded by
  operators (the `settings` document also holds the rank table).

## Retail tests

- The stella response format and column order (the game reads by name?).
- `getbackendinfo` with real rank and award settings; the duplicated rank
  lines are harmless.
- EACrypter `auth` values from a real client decode to the profile ID.
- `validateplayer` kicking behavior on BF2142 servers.
- Snapshot keys of a real BF2142 server all map to the stat table.

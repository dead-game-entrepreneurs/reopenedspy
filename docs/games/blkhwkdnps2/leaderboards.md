# Black Hawk Down leaderboards (PS2)

Delta Force: Black Hawk Down (`blkhwkdnps2`, game 1135) and Black Hawk Down:
Team Sabre (`blkhwkdntsps2`, game 1401) on PlayStation 2 show "RANKINGS"
from a text page on `gamestats.gamespy.com`. OpenSpy served it on its live
server but never published the code, so everything here comes from the two
executables. Package `internal/games/blkhwkdnps2`: a snapshot processor that
sums each player's rounds into a stats page, and the leaderboard page, served
by the `gamestats` web service ([web.md](../../services/web.md#stats-files-os-gamestats-web)).

Evidence labels: **client** = read from client code (addresses below),
**candidate** = a server-side choice nothing in the client fixes.
Executables read: Black Hawk Down `SLUS_211.24` (NTSC v1.01) and Team Sabre
`SLUS_214.14` (NTSC v1.02), MIPS R5900, analysed with Ghidra's Emotion
Engine language. Column names are from each disc's `TEXT/AMERICAN.ASR`.

## Request

**Client.** The game calls `ghttpGetExA` with no headers or POST data; the
URL is built in one 1024-byte buffer:

```
http://gamestats.gamespy.com/blkhwkdnps2/bhd_score2.asp?version=1&region=0&sortcol=<c>   (Black Hawk Down)
http://gamestats.gamespy.com/blkhwkdntsps2/bhdts_score2.asp?version=1&region=0&sortcol=<c> (Team Sabre)
```

followed by one of:

| Suffix | When |
| --- | --- |
| `&offset=<o>&numrows=<n>` | A page of the main list: `o` is the 0-based position of the first row, `n` at most 50. Opening the screen asks `sortcol=53&offset=0&numrows=50` (MERIT). Scrolling asks for the rows next to those held (`n` < 50) or a fresh 50 around the target |
| `&p=<own profile ID>` | The player's own row (no offset/numrows) |
| `&p=<id>&p=<id>...` | "FRIENDS ONLY": one `p` per GP buddy (no offset/numrows) |

then, for a weapon list, `&weapon=<name>` (names below), then
`&sortorder=asc` and/or `&ignorezero=1` from per-column tables. `version` is
always 1 and `region` always 0. The request times out after 60 seconds.

### Sort columns

`sortcol` indexes a column list; the label is text entry `0x364 + sortcol`
(Black Hawk Down) or `0x38b + sortcol` (Team Sabre). How the value is
displayed comes from a per-column type table: **time** (seconds, shown
`mm:ss`, or `hh:mm:ss` from one hour) or **number** (shown `%i` when whole,
else with one, two or three decimals). Menus offer these groups (Team Sabre
adds the last two):

| Group | Sort columns |
| --- | --- |
| General | 0-17, 30-33, 47-54 |
| Flags | 34-39 |
| King of the Hill (zone) | 40-46 |
| Classes | 18-29 |
| Renegade (Team Sabre) | 55, 56, 58 |
| Bomb (Team Sabre; the menu shows no entries in v1.02) | 59, 60, 61, 63, 64 |

`&sortorder=asc` is added for column 11 (shots per kill); `&ignorezero=1` for
3, 6, 7, 8, 11, 12, 14, 17, 20, 23, 26, 29, 32, 33, 36, 37, 39, 41, 43, 44,
46 and 52 (both games), and 61, 62, 64 (Team Sabre). Column 54 (RANK) is shown
**plus one**, and the player's own value of it is kept as their overall rank.

| Col | Label | Type | Server value (from totals) |
| --- | --- | --- | --- |
| 0 | TIME CONNECTED | time | Σ `t0time` + `t1time` |
| 1 | SPAWNS | number | Σ class spawns |
| 2 | TIME ALIVE | time | Σ class times |
| 3 | LIFE EXPECTANCY | time | time alive / spawns |
| 4 | KILLS | number | Σ weapon kills |
| 5 | DEATHS | number | Σ weapon deaths |
| 6 | KILLS PER DEATH | number | kills / deaths |
| 7, 8 | KILLS, DEATHS PER MINUTE | number | per minute connected |
| 9, 10 | SHOTS FIRED, SHOTS HIT | number | Σ weapon `_f`, `_h` |
| 11 | SHOTS PER KILL | number | fired / kills |
| 12 | ACCURACY | number | 100 × hits / fired |
| 13, 14 | SUICIDES, PER MINUTE | number | `suicides` |
| 15 | ROUNDS PARTICIPATED IN | number | snapshots with the player |
| 16, 17 | TEAMKILLS, PER MINUTE | number | `tks` |
| 18-20 | SPAWNS, TIME, LIFE EXPECTANCY AS MEDIC | number, time, time | `med_sp`, `med_tm`, time / spawns |
| 21-23 | ... AS ASSAULT | | `cqb_sp`, `cqb_tm` |
| 24-26 | ... AS GUNNER | | `gun_sp`, `gun_tm` |
| 27-29 | ... AS SNIPER | | `sni_sp`, `sni_tm` |
| 30, 31 | SPAWN POINT CAPTURES, CAPTURE ATTEMPTS | number | `psp_c`, `psp_a` |
| 32 | SPAWN POINT CAPTURE SUCCESS RATE | number | 100 × captures / attempts |
| 33 | SPAWN POINT CAPTURES PER MINUTE | number | |
| 34, 35 | FLAGS GRABBED, CAPTURED | number | `flag_g`, `flag_c` |
| 36 | FLAGS CAPTURED PER MINUTE | number | |
| 37 | FLAGS CAPTURE RATE | number | 100 × captured / grabbed |
| 38, 39 | FLAGS SAVED, PER MINUTE | number | `flag_s` |
| 40, 41 | ZONE TIME, PER MINUTE | time, number | `zone_t`; seconds per minute connected |
| 42, 43 | ZONE KILLS, PER MINUTE | number | `zone_k` |
| 44 | ZONE KILLS PER ZONE DEATH | number | `zone_k` / `zone_d` |
| 45, 46 | ZONE DEATHS, PER MINUTE | number | `zone_d` |
| 47 | MEDIC SAVES | number | `msaves` |
| 48 | MEDIC HEALS RECEIVED | number | `mheals` |
| 49 | TOTAL HEADSHOTS | number | Σ weapon `_s` |
| 50, 51 | ROUNDS WON, LOST | number | see [rounds](#rounds-won-and-lost) |
| 52 | WIN TO LOSS RATIO | number | won / lost |
| 53 | MERIT | number | see [merit](#merit-and-rank) |
| 54 | RANK | number | rank index 0-19 (shown 1-20) |
| 55 | RENEGADE POINTS (Team Sabre) | number | 0: not in snapshots |
| 56 | RENEGADE ATTEMPTS | number | 0 |
| 58 | SUCCESS RATIO | number | 0 |
| 59-61, 63, 64 | BOMB PICKUPS, BOMBS PLANTED, BOMBS PLANTED / M, BOMB CARRIER KILLS, BOMB CARRIER KILLS / M | number | 0 |

Labels and types are **client**; the server formulas in the last column are
**candidate** (the client only sorts and prints what it gets). Ratios with a
zero divisor are 0, so `ignorezero=1` drops them. "Per minute" divides by
minutes connected.

Weapon lists (`&weapon=`) use sort columns 0-14 with labels at
`0x3a1 + c` / `0x3c8 + c`: KILLS, DEATHS, KILLS PER DEATH, KILLS PER MINUTE,
TIME (time), SHOTS, HITS, ACCURACY, HITS PER MINUTE, SHOTS PER MINUTE, SHOTS
PER KILL, DEATHS PER MINUTE, FRACTION OF TIME, FRACTION OF KILLS, HEADSHOTS.
`sortorder=asc` for 10 and 11, `ignorezero=1` for 2, 3, 7-13 (**client**).
The server reads the weapon's `_k`, `_d`, `_f`, `_h`, `_t`, `_s` totals;
per-minute columns use the weapon's time, fractions divide by all weapons'
time or kills, accuracy is a percentage (**candidate**). Weapon table index
25 (Black Hawk Down's frag grenade) offers columns 0, 5, 6, 7, 10, 13;
indexes 19, 21 and 22 offer 0-13; the rest 0-14 (both games check the same
indexes). Names
(**client**, table `0x3fd1c8` / `0x41fa08`): `hands m16 m16m car15 car15m g3
g36 m21 m24 mcrt m82 psg1 m249 m60 m240 mp5 m9 c45 shgn sat det clay at4 50c
minig frgg flshg smkg bin knf ak47 rpg snipe med lbirdmedpk enm16 ensho
enmac`; Team Sabre adds `l115` and `mk23`. (`lbirdmedpk` is two snapshot
weapons, `lbird` and `medpk`, run together in the leaderboard table.)

## Response

**Client** (parser `0x2f8fc8` / `0x30daa0`): plain text, tokens each ended
by `|`, rows ended by `^`, nothing else:

```
BHDScore|<pos>|<rank text>|<name>|<int>|<v1>|[<v2>|[<v3>|[<v4>|]]]^<pos>|...^
```

Team Sabre's first token is `BHDTSScore`. The reader takes the text up to
the next `|` (at most 100 bytes; a missing `|` ends the list), so:

- The first token must be the header, else the reply is a failure (the
  menu reverts to the previous list).
- Each row: `pos` (`atoi`, 1-based position in the whole list), `rank
  text` (shown in the first column, up to 7 characters), `name` (up to 20,
  shortened with `...` to fit), an integer the screen never reads, then 1
  to 4 values parsed as decimals; after each value the next byte decides: `^`
  ends the row, anything else is another value. Only the first value is
  shown, under the column's label and type. A row not ended by `^` fails the
  whole reply.
- The list ends where no further `|` follows (so a trailing newline is
  harmless). At most 50 rows are kept (`numrows` rows of a page, 1 for the
  own row).
- **An empty list is the header alone** (`BHDScore|`): zero rows, no error.
  The own-row request with no row leaves the player unplaced. An HTTP
  failure or the 60-second timeout shows "Timed out while retrieving
  account info." (Black Hawk Down text `0x3b7`).
- Paging needs `pos` to count up by one from the requested offset: when
  scrolling the client checks that the new rows' first `pos` is one after
  (or `n` before) the rows it holds, and rejects the reply otherwise.

The server writes (**candidate** for the free fields):

```
BHDTSScore|1|1|SynthA|1001|18|^2|2|SynthC|1003|7|^
```

`rank text` repeats the position, the integer is the profile ID, one value
(rounded to three decimals, printed without trailing zeros). Names are the
profile's unique nick, else its nick (BHD signs in with
`gpConnectUniqueNickA`), with `|` and `^` replaced by `_`. Rows sort by the
column value, descending unless `sortorder=asc`, ties by profile ID;
`ignorezero=1` leaves out players whose value is 0. Positions count the
filtered list. `&p=` requests answer the listed profiles' rows at their
positions in the full list (up to 50). An unknown `sortcol` or `weapon` is a
valid list (header only, or all zero). The page is HTTP 200 `text/plain`;
only a storage failure is a 500.

## Data source

**Client.** Nothing on the leaderboard is sent by the client as such: the
game host reports every ranked round to gstats as a snapshot, and the
original backend computed the list from those.

- `NewGame` at round start; at round end (`0x388db8` / `0x3a29e8`) one
  `SendGameSnapshotA(..., final=1)` then `FreeGame`/`NewGame`. Black Hawk
  Down sends it only for a ranked server with at least four players; Team
  Sabre for any ranked server.
- Game keys: `statsver`, `gamever`, `dedicated`, `maxplayers`, `fraglimit`,
  `timelimit`, `autoaim`, `ff`, `respawndelay`, `score_t0`/`score_t1` (team
  games), `roundtime`, `gametype`, `mapname`, `numplayers`.
- Player keys `\<key>_<n>\<value>`, written only when non-zero: `pid`
  (profile ID), `auth` (an auth string), `player` (always empty), `t0time`,
  `t1time` (seconds on each team, clipped to the round), `ctime`, `dtime`
  (join and leave times), `suicides`, `tks`, `med_sp`/`med_tm`,
  `cqb_sp`/`cqb_tm`, `gun_sp`/`gun_tm`, `sni_sp`/`sni_tm` (spawns and time
  alive per class), `psp_c`, `psp_a`, `flag_g`, `flag_c`, `flag_s`,
  `zone_t`, `zone_k`, `zone_d`, `msaves`, `mheals`, and per weapon
  `<w>_k`, `_d`, `_s`, `_f`, `_h`, `_t`.
- Meanings from the stat hooks: a non-team kill adds 1 to the killer's
  weapon `_k` and, for a headshot, `_s`; a teamkill adds to `tks` instead.
  A death adds 1 to `_d` of the weapon the victim held, and to `suicides`
  for a suicide. `_f` and `_h` add shots fired and hits, `_t` time held;
  `zone_k`/`zone_d` count kills/deaths of players in the zone; `mheals`
  sums healing received (a float).
- gstats persist: the client reads public read-only slot (type 2) index 0
  of its own profile (`0x389f90`, parser `0x38a160`) for `tdm_rank`,
  `tdm_merit`, ... `ttag_merit`, `overallrank`, `overallmerit` and medal
  counts and times (`dsc`, `hgm`, `sm`, ... with `_time`). That slot is
  server-written; ReOpenedSpy does not write it yet (see below). Its own
  writes are private read-write slots: index `0x0c50e7fe` (settings blob)
  and `0x8e5ea2fc` (a list of 10-byte names), neither of them stats.

**Server.** `blkhwkdnps2.Processor` polls each game's unprocessed snapshots
(`storage.Persist`), takes the last update of each completed one, and adds
every player with a positive `pid` and an existing profile to the
`sake` player progress page `stats` of that game (`Totals`, JSON). It marks
the snapshot processed; snapshots unfinished after 6 hours (rounds that
were not ranked never send one) are marked without being applied. The
leaderboard reads all of a game's `stats` pages per request. `pid` is
trusted: `auth_<n>` is not checked (**candidate**: it is presumably the
SDK's `GenerateAuth` proof).

### Rounds won and lost

**Candidate.** A player's team is the one with more time (`t0time` vs
`t1time`); when the team scores differ, that team won or lost. Rounds
without both scores different, or equal team times, count neither.

### Merit and rank

The game never sends merit or rank; GameSpy's backend computed them with a
formula nothing in the client shows (it only reads the results from the
persist slot above, and shows rank 1-20: Recruit, Private, ..., General,
text entries `0x4db`-`0x4ee`, icons `icon_pv2` to `icon_general1`).
ReOpenedSpy's **candidate**, `Totals.Merit`:

```
merit = kills + 3 × flags captured + flags saved + 2 × spawn point captures
        + medic saves + zone kills + 5 × rounds won − 2 × teamkills − suicides   (at least 0)
```

and the rank index is the highest `i` with `merit >= RankMerit[i]`
(`0 25 75 150 250 400 600 850 1150 1500 2000 2600 3300 4100 5000 6000 7500
9500 12000 15000`). Both are computed when the page is read, so changing
them applies to past rounds.

## Client addresses

| | Black Hawk Down | Team Sabre |
| --- | --- | --- |
| Screen setup (first request) | `0x2f6a50` | `0x30b1b8` |
| Screen update, display, state machine | `0x2f75b0` | `0x30be30` |
| Menu and column choice | `0x2f8318` | `0x30cd40` |
| Request builder | `0x2f99a8` | `0x30e478` |
| Page request / friends request | `0x2f8e68` / `0x2f8f58` | `0x30d940` / `0x30da30` |
| Header check / token reader | `0x2f9868` / `0x2f98b0` | `0x30e338` / `0x30e380` |
| Row parser / scroll merge | `0x2f8fc8` / `0x2f9500` | `0x30daa0` / `0x30dfd0` |
| Value formatter | `0x2fb228` | `0x30fe50` |
| HTTP: `ghttpGetExA` wrapper, completion callback | `0x16a5f0`, `0x16a7a8` | |
| Snapshot builder | `0x388db8` | `0x3a29e8` |
| Stat hooks (spawn, death, kill, fired, hits) | `0x389940`, `0x3899b8`, `0x389e98`, `0x389da8`, `0x389e20` | |
| Persist get/set wrappers, rank slot reader | `0x16b710`, `0x16b778`, `0x38a160` | |
| Tables: asc / ignorezero / weapon asc / weapon ignorezero | `0x3fd310` / `0x3fd358` / `0x3fd348` / `0x3fd390` | `0x41fb60` / `0x41fbb8` / `0x41fba8` / `0x41fc00` |
| Tables: value type, weapon value type | `0x3fd7f8`, `0x3fd8d8` | `0x4200d0`, `0x4201d8` |

## Settings

| Variable | Default | Meaning |
| --- | --- | --- |
| `REOPENEDSPY_BHD_STATS` | `true` | Serve both leaderboards and process their snapshots |
| `REOPENEDSPY_BHD_STATS_POLL` | `30s` | Snapshot polling interval |

## Not done

- The public persist slot (type 2, index 0) with per-mode ranks, merits and
  medals is not written, so in-game "Your rank is" and server rank limits
  read nothing from ReOpenedSpy. The totals hold what a writer would need
  except per-mode splits (`gametype` is not kept) and medal rules (the
  client's text gives thresholds as `%i`).
- Team Sabre's renegade and bomb columns: its snapshots carry no such keys.

## Retail tests

- **Candidate:** the reply format above is accepted end to end (header,
  `|`/`^` framing, one value per row) on both games, including an empty
  list (`BHDScore|`), paging, "FRIENDS ONLY" and the own-row request.
- **Candidate:** `rank text` = position and the profile ID in the unused
  integer are fine (the original server's choices are unknown).
- **Candidate:** value scales: accuracy and success rates as percentages,
  per-minute columns per minute connected, fractions as 0-1.
- **Candidate:** the merit formula and rank thresholds; ties ordered by
  profile ID.
- **Client, unverified on hardware:** a real host's final snapshot reaches
  `\updgame\` with `done` set and the keys above (Black Hawk Down: ranked and
  at least four players).
- **Candidate:** won/lost from team times and `score_t0`/`score_t1`.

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
  `zone_k`/`zone_d` count kills/deaths of players in the zone. A medic's
  heal adds `amount × 0.01` to the patient's `mheals`, which is healing
  received in full-health units (`0x36e208` → `0x389d00`). A medic save
  (revive) adds 1 to the medic's `msaves` (`0x389cb8`).
- `gametype` is a name, from game type IDs 2-10: `TDM`, `CTF`, `TKOTH`,
  `SAD`, `AAD`, `FB`, `FFA`, `TAG`, `TTAG` (`0x388658`).
- gstats persist: the client reads its own profile's public read-only slot
  (type 2, index 0) for its rank, merit and medals ([rank slot](#rank-slot)).
  The server writes that slot. The game's own writes are private read-write
  blobs: index `0x0c50e7fe` (settings) and `0x8e5ea2fc` (a list of 10-byte
  names), neither of them stats. They are read back with an empty `\keys\`
  ([gstats](../../services/gstats.md#client-evidence)).

**Server.** `blkhwkdnps2.Rules` is the games' ruleset in the shared
[snapshot stats processor](../../services/snapstats.md). For each completed
snapshot, it adds every player with a positive `pid` and an existing profile
to the `sake` player progress page `stats` of that game (`Totals`, JSON):
the sums above, per-game-type merit counters (`modes`), and the medals
awarded so far (`medals`). It then rewrites that player's
[rank slot](#rank-slot). Snapshots still unfinished after 6 hours are dropped
(rounds that are not ranked never send a final update). The leaderboard reads
all of a game's `stats` pages per request. `pid` is trusted: `auth_<n>` is
not checked (**candidate**: it is presumably the SDK's `GenerateAuth` proof,
MD5 of the player's secret and `GetChallenge`).

### Rounds won and lost

**Candidate.** A player's team is the one with more time (`t0time` vs
`t1time`); when the team scores differ, that team won or lost. Rounds
without both scores different, or equal team times, count neither.

### Merit and rank

The game never sends merit or rank. GameSpy's backend computed them with a
formula nothing in the client shows: it only reads the results from the
persist slot above, and shows rank 1-20 (Recruit, Private, Private First
Class, Specialist, ..., Sergeant Major of the Army, Second Lieutenant, ...,
General; text entries `0x4db`-`0x4ee`, icons `icon_pv2` to `icon_general1`).
No community source found describes the PS2 formula. The Xbox version
(NovaWorld, 19 different ranks from New Recruit to 5 Star General) had a
points ladder documented by a reader on
[GameRevolution](https://www.gamerevolution.com/guides/37368-delta-force-black-hawk-down-xbox-cheats):
0, 1, 101, 351, 851, 1751, 3001, 5751, 9401, 14551, 21701, 31351, 44501,
61201, 83801, 114001, 153001, 205001, 270001. It does not say what earns a
point, and its ranks do not line up with PS2's.
ReOpenedSpy's **candidate**, `Mode.Merit` in `internal/games/blkhwkdnps2/stats.go`
(10 points per kill, `MeritScale`, to fit that ladder):

```
merit = 10 × ( kills + 3 × flags captured + flags saved + 2 × spawn point captures
             + medic saves + zone kills + 5 × rounds won − 2 × teamkills − suicides )   (at least 0)
```

The rank index is the highest `i` with `merit >= RankMerit[i]`. For ranks
0-18 that is the Xbox ladder above, with its 44,001-44,500 gap closed. For
General (19) it is one step further at the ladder's last ratio:
`0 1 101 351 851 1751 3001 5751 9401 14551 21701 31351 44001 61201 83801
114001 153001 205001 270001 355001`. So one kill makes Private, about 10
make Private First Class, and General takes about 35,000 kills' worth.

Merit and ranks are computed from stored totals whenever a page or slot is
read, so changing the formula or `RankMerit` re-ranks every player. On the
next restart the processor rewrites every rank slot. If players who know the
original rules turn up, change these two in `stats.go`; nothing else needs
to move.

## Rank slot

**Client** (reader `0x389f90`, parser `0x38a160`; Team Sabre has identical
tables). After signing in, and again 10 seconds after each round, the game
calls `GetPersistData` for its own profile, type 2, index 0, and parses the
blob as text:

- The blob must end with a NUL, otherwise the read counts as a failure. An
  empty blob resets everything to 0.
- Per game type (table `0x400a90`, rows by game type ID; SAD has none):
  `tdm_rank`, `tdm_merit`, `ctf_*`, `tkoth_*`, `aad_*`, `fb_*`, `ffa_*`,
  `tag_*`, `ttag_*`. Each key is found with `strstr`, and the value is read
  with `strtol(.., 10)` one byte past the key.
- Overall and medals (table `0x400af0`): `overallrank`, `overallmerit`, then
  14 medal counts, each searched as `<key>\` and read right after it.
  `<key>_time` is read one byte past the key.
- `overallrank` is the rank index 0-19, shown as text `0x4db + rank`
  ("Your rank is %d" shows it plus one). The game reports it to servers,
  which use it for MIN RANK / MAX RANK, clamped to 0-19. The previous
  values are kept, so a promotion shows after a round.
- A medal count is its level 0-4: the medal screen lights the first `count`
  of its 4 icons. `_time` is a Unix time, shown as the award date (`gmtime`).

Because keys are found with `strstr`, a key contained in a longer key must
come first: `tag_*` before `ttag_*`, `sm` before `dssm` and `msm`.
ReOpenedSpy writes:

```
\overallrank\<r>\overallmerit\<m>\tdm_rank\<r>\tdm_merit\<m>\ ... \ttag_merit\<m>\dsc\<lvl>\dsc_time\<unix>\ ... \dc2_time\<unix>NUL
```

Every key is always present (0 when not reached). Ranks come from the
candidate [merit](#merit-and-rank): overall from all rounds, per type from
that type's rounds only.

### Medals

**Client**: names (text `0x3d1`-`0x3de`), descriptions (`0x3df`-`0x3ec`)
and level thresholds (table `0x3fd558` / `0x41fe30`, 12 bytes per level).
A medal's level is how many of its levels the totals reach, in order. It is
raised and stamped with the round's time when a round reaches the next one.
The statistic for each description is the **candidate**.

| Key | Medal | Description | Levels | Server statistic |
| --- | --- | --- | --- | --- |
| `dsc` | Distinguished Service Cross | %i hours service | 5, 15, 70, 300 | hours connected |
| `hgm` | Hill Giant Medal | %i minutes on the hill | 10, 60, 240 | `zone_t` / 60 |
| `sm` | Soldiers Medal | %i spawn point captures | 3, 50, 500, 1200 | `psp_c` |
| `ib` | Infantry Badge | making %i kills | 5, 50, 300 | kills |
| `bs` | Bronze Star | making %i kills | 1000, 3000, 10000 | kills |
| `ss` | Silver Star | making %i kills | 20000, 30000, 40000 | kills |
| `hm` | Headhunters Medal | %i headshots | 5, 50, 500 | Σ weapon `_s` |
| `cmb` | Combat Medic Badge | saving %i team mates as a medic | 3, 50, 300, 1000 | `msaves` |
| `ph` | Purple Heart | being healed %i times | 5, 50, 500 | `mheals` |
| `dssm` | Defense Superior Service Medal | saving %i flags | 5, 75, 200 | `flag_s` |
| `aam` | Army Achievement Medal | capturing %i flags | 3, 75, 750 | `flag_c` |
| `dc` | Delta Cross | making %i knife kills | 10, 100, 1000 | `knf_k` |
| `msm` | Meritorious Service Medal | participating in %i rounds while winning at least %i in %i | (20, 1, 2), (40, 13, 20), (100, 16, 20) | rounds ≥ N and won / rounds ≥ a / b |
| `dc2` | Delta Star | participating in %i rounds while achieving %i kills for every %i deaths | (50, 1, 1), (75, 1, 2), (100, 2, 5) | rounds ≥ N and kills / deaths ≥ a / b |

Delta Star's ratios, as the description reads them, fall from level to
level. With levels counted in order, level 1 still needs one kill per death
over 50 rounds.

**Community sources** agree with the client's first levels. The
[GameFAQs PS2 list](https://gamefaqs.gamespot.com/ps2/561607-delta-force-black-hawk-down/cheats)
("Service Medals (Online Mode)") gives Army Achievement 3 flags, Combat
Medic 3 saves, Defense Superior Service 5 flags saved, Delta Cross 10 knife
kills, Delta Star 50 rounds at one kill per death, Hill Giant 10 minutes,
Headhunters 5 headshots, Meritorious Service "win 10 out of 20 games",
Purple Heart "being saved 5 times by a medic", and Bronze Star 1,000 kills.
Its Distinguished Service Cross (15 hours) and Infantry Badge (300 kills)
are the client's second and third levels, and its Soldiers Medal (5 spawn
points) is above the client's 3; the client's table is used.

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
| Persist get/set wrappers, rank slot reader / parser | `0x16b710`, `0x16b778`, `0x389f90` / `0x38a160` | |
| Rank slot key tables (per type, overall and medals) | `0x400a90`, `0x400af0` | same contents |
| Medal levels, medal screen | `0x3fd558`, `0x2fa750` / `0x2fad78` | `0x41fe30` |
| Game type names | `0x388658` | |
| Tables: asc / ignorezero / weapon asc / weapon ignorezero | `0x3fd310` / `0x3fd358` / `0x3fd348` / `0x3fd390` | `0x41fb60` / `0x41fbb8` / `0x41fba8` / `0x41fc00` |
| Tables: value type, weapon value type | `0x3fd7f8`, `0x3fd8d8` | `0x4200d0`, `0x4201d8` |

## Settings

| Variable | Default | Meaning |
| --- | --- | --- |
| `REOPENEDSPY_BHD_STATS` | `true` | Serve both leaderboards, process their snapshots and write rank slots |
| `REOPENEDSPY_SNAPSTATS_POLL` | `30s` | Sweep interval for snapshots not pushed by gstats (`REOPENEDSPY_BHD_STATS_POLL` still works) |

## Not done

- Team Sabre's renegade and bomb columns: its snapshots carry no such keys.
- A rank slot written at startup for totals from before medals were kept
  stamps newly reached medals with the startup time until the player's next
  round records them.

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
- **Client, unverified on hardware:** the rank slot above is accepted:
  "Your rank is", promotions after a round, the medal screen, and MIN/MAX
  RANK on ranked servers.
- **Candidate:** the medal statistics, notably Purple Heart from `mheals`
  (full-health units of healing received; the community describes it as
  "being saved by a medic", which the snapshot does not report per patient).

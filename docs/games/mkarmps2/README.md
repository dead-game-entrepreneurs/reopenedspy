# Mortal Kombat: Armageddon (PS2)

Mortal Kombat: Armageddon on PlayStation 2 (`mkarmps2`, game 1372; PAL
`mkarmpalps2`, 1430) uses GameSpy for everything online: GP sign-in,
peerchat lobbies (`#mka_1_anykombat`), the master server, NAT negotiation,
gstats match reports, and a stats and news site on `gamestats.gamespy.com`.
Package `internal/games/mkarmps2` reads its reports for the Mortal Kombat
engine it shares with [Deception](../mkdeceptionps2/README.md)
(`internal/games/kombat`): the match stats ruleset (in the shared
[snapshot stats processor](../../services/snapstats.md)), that site and the
lobby key overlay. The rules, site and lobby keys below are the engine's,
for both games.

Evidence labels:
- **client:** read from client code, `SLUS_214.10` addresses.
- **observed:** seen in production snapshots and logs from 2026-12-11/12. Two
  players played 15 Versus matches (one ended in a disconnect) and set up
  profiles. One Motor Kombat race was aborted.
- **candidate:** not yet confirmed.

The PAL disc has not been read. It is assumed identical apart from its
gamename (**candidate**).

## Match reports

**Client** (`0x344a70`): at the end of a match each console sends its own
gstats snapshot (`\updgame\` with `done`). Keys come from function tables
(`0x5e5c80` game, `0x5e5d00` per player, `0x5e5db8` per mode, `0x64cd40`
per round). The sender is `pid_0`. Player 0 (`pi_0`) is usually the
console's own player, but not always (observed below).

| Key | Meaning |
| --- | --- |
| `sst` | Snapshot type: 1 match, 2 profile |
| `gvr` | Game version (84 on the US disc) |
| `ugi` | Match ID from the host's counter (`0x345f10`); both reports of a match share it |
| `gty` | Game type: 0 Versus Kombat, 1 Motor Kombat (settings `0x660380`) |
| `vio` | Meant as the blood level; the getter reads the same field as `gty`, so it always equals `gty` |
| `dto` | Settings field 8 (1 in every observed report; death traps **candidate**) |
| `gab` | Match aborted (result field `+0x64`) |
| `dsc`, `dct` | Disconnect flags (`+0x6c`, `+0x70`) |
| `pro` | The profile of the player that result field `+0x60` names (local or opponent) |
| `pid_0`, `aut_0`, `dui_0`, `pdm_0`, `pdd_0`, `pdy_0` | The sender's profile ID, auth proof, DNAS ID, birth date |
| `pi_<n>`, `pn_<n>`, `pc_<n>`, `ps_<n>` | Each player's profile ID, name, city and state |
| `ft_<n>` | Result field 0, the same for every player |
| `ch_<n>` | Character by the in-game slot, not by player |
| `r<k>w_<n>` | 1 when player `n` won round `k` (`k` = 0..2, Versus) |
| `pp_<n>` | Player `n`'s finishing place (Motor Kombat, up to the race's player count) |

**Observed** in the 30 reports so far:
- Every finished match has two reports with the same `ugi`. Each is written
  from its sender's side, and both agree on the result.
- `ft` varies between finished matches, and both reports agree on it. It is
  read as "finished with a fatality" (**candidate**: the code only shows it
  is result field 0).
- In finished matches, `pro` named the sender in 13 pairs and the opponent
  in one, so it is not the winner.
- The first disconnect (`dsc` = `dct` = 1) had a single report, from the
  player still connected, and its `pro` named the opponent.
- A desync on 2026-12-12 (US emulator against a console in Chile, direct
  connection): both consoles reported `dsc` = `dct` = 1 with no rounds won,
  listed the same player first (`pi_0`), so one report's sender was
  `pi_1`, and both named the same player in `pro`, including that
  player's own report.
- The aborted Motor Kombat race had `gab` 1 and places −1.

Profile snapshot (`sst` 2, `0x345750`): unsuffixed `pi`, `pn`, `pc`, `ps`,
`pdm`, `pdd`, `pdy`, `dui`, sent when a player sets up their profile.

## Stats rules

`kombat.Rules` keeps one `sake` player progress page, `mkstats`, per
profile and game. It holds the profile the game reported and a record per
game type:

- **A match counts once.** A report names both players (`pi_<n>`), so it
  updates both pages. Each page keeps the last 64 match keys (game type,
  `ugi` and the sorted profile IDs), so the other player's report of the same
  match changes nothing. If the two reports disagree, the first one processed
  wins. Known gap: if a storage failure stops a report after the first page
  is written, and the other player's report names the other winner and is
  processed before the retry, both players keep a win for that match.
  Closing it needs one stored result per match or an atomic two-page update.
- **Only a player's own report counts.** A report counts only if its
  sender (`pid_0`) is one of its players (`pi_<n>`), in any slot. Aborted matches (`gab`), unknown game
  types and draws are marked processed and not counted.
- **Who sent it.** Every report must carry its sender's proof (below). A
  report whose proof fails is marked processed and not counted.
- **Versus:** the player who won more rounds wins the match. A fatality
  (`ft` 1) adds to the winner's fatalities.
- **Motor Kombat:** the single best place wins and everyone else loses; a
  tie for first counts nothing (**candidate**: only an aborted race has been
  seen).
- **Disconnect:** the player who dropped gets a disconnect and their streak
  goes to 0. That's `pro` when it names one of the players, whoever sent
  the report; otherwise the sender's opponent. Nobody gets a win or a loss.
  A desync counts the same way: the game flags it as a disconnect too.
  - That `pro` names the player who dropped is a **candidate**, from the
    observed disconnects above: one report from the remaining player naming
    the opponent, and a desync whose two reports both named the same
    player. The client code shows only that `pro` is the player result field
    `+0x60` names.
  - Why: the client totals games as wins + losses + disconnects (lobby panel,
    `0x34b110`), so a disconnect is its own outcome.
  - A sender could claim the opponent dropped. That costs the opponent a
    disconnect but gains the sender nothing.
- **Streak:** positive for wins in a row, negative for losses. `best_streak`
  is the longest winning run. Each game type keeps its last 64 results in
  match time order (the round's completion time) and derives both from them,
  plus the streaks before that window. Reports processed out of order, after
  a retry or a full queue, still give the chronological streaks.
- **Ranking per game type:** most wins, then fewest losses, then fewest
  disconnects, then lowest profile ID. Only profiles with a counted match are
  ranked. These rules are ours, not the game's or GameSpy's, so the community
  can change them.

Snapshots already stored when the processor first runs are applied by its
sweep, oldest first.

## Proofs

**Client:** MK never proves a profile on its gstats connection. Its copy of
the stats SDK has only three commands, decrypted from their `ProjectAphex`
XOR: `\auth\` (game sign-in, `0x5e8e20`), `\newgame\` (`0x5e8dc0`) and
`\updgame\` (`0x5e8de0`). `\authp\`, `\getpid\` and the persist commands
are not in the game, so a host profile of 0 is normal (observed: all 36
production snapshots).

Instead, each snapshot proves its sender in `aut_0`, the SDK's
`GenerateAuth(GetChallenge(game), password)`:

- **The formula** (`0x38d050`): `aut_0` is the hex MD5 of the secret
  followed by the challenge (`%s%s`).
- **The secret** is the player's GameSpy password. It sits at profile offset
  `0x65` (up to 9 characters, set by `0x368130`), and the account
  constructor (`0x366ee0`) fills it with the password, beside the nick and
  an email like `<nick>@midwaysportsnet.com`.
- **The challenge** (`0x38d7f0`) is the one `\newgame\` derives from the
  connection's session key (`0x38d870` -> `0x38e360`). That's the server's
  `SessionChallenge(sesskey)`, the same value `\authp\` proofs use.

The SDK computes this for the stats backend to check. OpenSpy never checked
it (snapshots are stored as sent), and that is the only reason MK reports
looked unverified.

ReOpenedSpy checks it:
- gstats stores each snapshot's session challenge (`challenge` column,
  migration `0009`).
- `Rules.Verify` (a snapstats `Verifier`) recomputes the proof with the
  sender's stored password, using the same check as `\authp\` by profile
  ID (`PersistProfileAuthChallenge`).
  - The sender is a match report's player 0 or a profile snapshot's `pi`.
  - The password comes from the encrypted copy kept with
    `REOPENEDSPY_PASSWORD_KEY_FILE`, which MK accounts get when they are
    created.
- **Outcomes:**
  - **Verified:** the report counts, and its sender may change their own
    profile and name.
  - **Rejected:** the proof is wrong or missing, or the sender's account has
    no stored password. The report is marked processed, not counted, and
    logged (`snapshot not counted`, reason `proof rejected`).
  - **Unchecked:** snapshots stored before the challenge was kept have
    nothing to check against. They count once, unverified.
- **What a verified report proves:** only its sender. The opponent named in
  a verified match report is updated as the report says, and the first
  processed report of a match still decides it. Disagreeing reports are
  limited to players cheating against themselves or each other.
- **Unverified reports** (older snapshots, or with the check off) may fill a
  profile but not change one, and only fill an empty name. A host profile counts as proved only on
  snapshots with a challenge: older ones may hold a profile `\getpid\` only
  looked up.

`REOPENEDSPY_MKA_PROOFS=false` turns the check off; every report then counts
unverified, as before.

## Stats site

**Client:** `http://gamestats.gamespy.com/mkarmps2/` (`0x6336f0`), fetched
with GameSpy's HTTP SDK. `kombat.Site` serves both folders (`/mkarmps2/`,
`/mkarmpalps2/`) on the gamestats hosts. This replaces OpenSpy's stubs
([web](../../services/web.md#stats-files-os-gamestats-web)), which the game
could not use:
- **Rankings never filled** (read from upstream code: os-gamestats-web
  `MK_PS2/StatsFormatter.js` formats a document nothing writes). Observed on
  production on 2026-12-12, requesting `GetOnlineStats.asp` and
  `GetHOFStats.asp` directly (not from a console): both answered 500.
- **A fixed stub player** with `profile_id` 10000 (read from upstream code:
  os-gamestats-web `GetPlayerStats.js`), which never matches the player the
  client looks up (client, `0x3caf60`).
- **A news index of `articles="1"`** (read from upstream code: the news
  option in os-gamestats-web `Main.js`), which the client's exact
  `articles="10"` match never finds (client, `0x349aa0`).

`REOPENEDSPY_MKA_STATS=false` turns the ruleset and the site off, and the
stubs come back.

### GetServerInfo.asp

**Client:** `%sGetServerInfo.asp?title_id=%s&local_id=%d&%s` (`0x63eff0`).
The game reads `SERVER_INFO` attributes `time_month` (from 0), `time_day`,
`time_year` (minus 1900), `online_eligible_age` and `voice_eligible_age`
(`0x3cb6f0`). It also reads a `LOCAL_INFO` child with `content_directory`
(used in the news URLs) and `string_table`. ReOpenedSpy sends the date and
13 for both ages, and no `LOCAL_INFO`.

**Client** (`0x3c6de0`): right after server info the game downloads its
string table, `<base URL><string_table>`, and parses it as `STRING`
elements with `id` and `value` (`0x3cac20`, "SetupLocalization"). With no
`LOCAL_INFO`, `string_table` is empty, so it requests the folder itself
(`/mkarmps2/`). A failed download or an empty body ends the online login
with the "temporarily unavailable" message.
- **Observed:** on 2026-12-12 every reconnecting client stopped there after
  the site answered that request with Go's "404 page not found" text.
- **Before then:** OpenSpy's stub site answered with an empty 404, and
  players got through. How the client treats that exactly is unclear.

The site now serves an empty table there (`<STRINGS></STRINGS>`), and
every other unknown path gets an empty 404, as the stubs did.

### GetPlayerStats.asp

**Client:** `%sGetPlayerStats.asp?profile_id=%d&%s` (`0x63efc0`), where the
last `%s` is `lang=eng|fre|ita|ger|spa`.

The game looks up the `PLAYER` element whose `profile_id` equals its own
(`0x3caf60`), so the document must carry the requested ID. It reads:

- **Profile:** `profile_last_updated` (up to 32 characters). `city` and
  `state` become the lobby keys `b_cl` and `b_sl`, with empty or `Unknown`
  replaced. When the profile isn't local yet it also reads
  `player_dob_month`, `player_dob_day` and `player_dob_year`, and sets the
  player's birth date from them, which feeds the age checks. It then reads
  the `time_*` attributes and `voice_eligible_age`.
- **`GAME_STATS`, one per `game_type`** (0, 1) (`0x34a900`): `rank`,
  `position`, `wins`, `losses`, `streak` and `disconnects`, published as
  lobby keys `b_<type>_0`..`b_<type>_5`. The lobby panel (`0x34b110`) shows
  them as follows:
  - `position`, with −1 as "N/A".
  - Wins/losses.
  - Streak as `W n` / `L n` / `0`.
  - Versus disconnects out of all games.
- **`STATS` pages, one per `game_type`:** the player's own ranking row. When
  the player is outside the ladder's rows, the game appends that row to the
  ladder (page type 1, below), using `rank` from `b_<type>_0`.

ReOpenedSpy serves the profile from the page, with these values:
- Birth date: as the player reported it. Without one it is 1/1/1980,
  upstream's stub date, which the game took from every player before this
  site existed (observed).
- `rank` and `position`: both the player's place, or −1 when unranked.
- `GAME_STATS` also carries `total_games` and `best_streak`, as upstream's
  stub did.

The page is served to anyone who asks for the profile ID, as GameSpy's was,
so the reported city, state and birth date are public.

### GetOnlineStats.asp and GetHOFStats.asp

**Client:** `GetOnlineStats.asp?` or `GetHOFStats.asp?` plus the `lang=`
parameter (`0x34bae0`), parsed by `0x349e80`. The root's `STATS` children
are tables (`0x3467d0`):
- **Headers:** `column_0` is the title and `column_1`.. up to 10 are the
  headers. Each value is copied into a 20-byte field, so keep them to 19
  characters.
- **Rows:** `ENTRY` children hold `column_1`..`column_N`.
- **Sorts:** an optional `SORTS` child gives a per-column code from −1 to 7;
  6 and 7 run a formatter over that column.
- **Page types:**
  - `page_type` 2 keeps only the first `ENTRY`, per `game_type`, as a
    six-field record. Its meaning is unknown and it is not served.
  - Any other type is stored as a page, up to 10.
  - `page_type` 1 also gets the player's own row appended, as above.

| Document | Pages (each per game type where it applies) |
| --- | --- |
| `GetOnlineStats.asp` (`OnlineStats`) | Page type 1 "TOP KOMBATANTS": Rank, Kombatant, Wins, Losses, Streak, Discon., top 100 |
| `GetHOFStats.asp` (`HOFStats`) | Page type 0: MOST WINS, BEST STREAK, MOST FATALITIES (Versus); MOST RACE WINS, BEST RACE STREAK (Motor Kombat) |

Pages are in English whatever `lang` asks for.

### News

**Client:**
- The index is `%s%s/news/news.html` (`0x6343e0`), where the second `%s`
  is `content_directory`, and parsed by `0x349aa0`. Each body is
  `%s%snews/%s` (`0x6343c8`), the file named in the index.
- The game finds the index as the `NEWS` element whose `articles` attribute
  is exactly `10` (`0x3bccf0` compares the value), then reads every
  `ARTICLE`: `subject`, `date` and `file`, each up to 20 characters.
- Bodies are read as 8-bit text.

ReOpenedSpy serves the game's messages from the `news` table, the same one
as [Black Hawk Down's announcements](../blkhwkdnps2/announcements.md#managing-messages),
managed with `reopenedspy-news -game mkarmps2` (or `mkarmpalps2`):
- No `content_directory` is sent, so the index is requested as
  `/mkarmps2//news/news.html`. That and `/mkarmps2/news/news.html` both
  answer.
- The index is `<NEWS articles="10">` with the newest 10 messages.
  `subject` is the first line, cut to 19 characters. `date` is `MM/DD/YY`,
  as upstream. `file` is `msg<id>.txt`, served at `/mkarmps2/news/msg<id>.txt`
  in Latin-1, with other characters as `?`.
- With no stored messages the game gets the built-in welcome (`msg0.txt`).

## Lobby keys

**Client:**
- **Publishing:** each player's lobby panel (rank, W/L, streak,
  disconnects) comes from peerchat channel keys the player's own console
  publishes: `b_<type>_0`..`b_<type>_5`, set from `GAME_STATS`, plus `b_cl`
  and `b_sl`.
- **Where they come from:**
  - At lobby sign-in the game copies the whole account object, key table
    included, into the lobby layer's player object (`0x361700`, copying
    `+0x1b4`/`+0x274` into `gp-0x51a0`).
  - On each room join it publishes the `b_*` keys from that copy
    (`0x364370` → `0x3653c0`, `SETCKEY`).
- **No refresh:** later `GetPlayerStats` fetches (`0x3cc0c0` after
  matches, `0x3cfde0` periodically) update only the account object, which
  is why the main menu is current. The call that follows them (`0x367bb0`)
  is empty in this build. So within a session the lobby keeps the stats it
  had at sign-in.
- **Observed** on 2026-12-12: a player's console fetched its new record
  after a match and kept publishing the old one until it signed in again.

**Server:** `kombat.LobbyKeys` is peerchat's
[key overlay](../../services/peerchat.md#key-overlay) for both games and
Deception's:
- **Values:** each profile's `b_<type>_0..5`, with the same values as
  `GetPlayerStats`' `GAME_STATS` (rank and position −1 when unranked).
- **Refresh:** held in memory and rebuilt from the stats pages every 15
  seconds.
- **Effect:** other players see current stats when the game next reads
  keys, at a room join or its periodic `GETCKEY` of the room.
- **The player's own panel** may still show the sign-in values
  (**candidate**: it may also take the server's `BCAST`).

## Retail tests

- **Candidate:** the stats screens show the ladder, the hall of fame pages,
  the player's own row below the top 100, and the lobby panel values above.
- **Candidate:** news appears with `articles="10"`, and LF line breaks in
  bodies display as breaks.
- **Candidate:** `ft` is a fatality finish, and `dto` is death traps.
- **Candidate:** Motor Kombat places (`pp`) start at 0 for the winner, and a
  finished race reports them.
- **Candidate:** what the six-field `page_type` 2 record is for.
- **Candidate:** the PAL disc matches the US one.
- **Candidate:** other players' lobby panels show current stats from the
  key overlay, and whether the player's own panel updates too.
- **Candidate:** `pro` in a disconnect report names the player who dropped.
- **Read from client code, not yet seen verified:** a real console's
  `aut_0` matches the password and session challenge (a new profile's first
  snapshot is the quickest check).

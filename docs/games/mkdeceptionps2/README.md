# Mortal Kombat: Deception (PS2)

Mortal Kombat: Deception on PlayStation 2 (`mkdeceptionps2`, game 986; PAL
`mkdeceppalps2`, 993) uses GameSpy as Armageddon does: GP sign-in, peerchat
lobbies, the master server, NAT negotiation, gstats match reports, and a
stats and news site on `gamestats.gamespy.com`. Both games come from the
same Midway online code, so they share one engine (`internal/games/kombat`):
the [stats rules](../mkarmps2/README.md#stats-rules), the
[stats site](../mkarmps2/README.md#stats-site), the
[lobby keys](../mkarmps2/README.md#lobby-keys) and the
[proof check](../mkarmps2/README.md#proofs). Package
`internal/games/mkdeceptionps2` reads Deception's reports and names its
modes. This page covers only how Deception differs.

Evidence labels:
- **client:** read from client code, `SLUS_208.81` (US, version 1.01)
  addresses.
- **observed:** seen on production on 2026-12-12: one player signed in and
  sent a profile snapshot, and its site requests.
- **candidate:** not yet confirmed.

The PAL disc has not been read. It is assumed identical apart from its
gamename (**candidate**).

## Modes

**Client:** three online game types (`game_type`): 0 Versus Kombat,
1 Puzzle Kombat, 2 Chess Kombat (the strings at `0x5cd108`). The site and
the lobby keys carry one record per type, so `GAME_STATS`, the ladders and
the `b_<type>_<i>` keys run over three types.

## Match reports

**Client** (`0x409000`): at the end of a match each console sends its own
snapshot (`snapshot_type` 1). Key tables are at `0x57f930` (game),
`0x57f9e0` (player), `0x57fc10` (per mode) and `0x57fc20` (per round).
Unlike Armageddon, the keys have long names:

| Key | Meaning |
| --- | --- |
| `snapshot_type` | 1 match, 2 profile |
| `game_ver`, `gamever` | Game version (98 observed), version string |
| `unique_game_id` | Match ID. The host derives it and hands it to the joiner (`0x424f20`, `0x4238c0`); a rematch adds 1 (`0x3f6b40`) |
| `game_type` | Mode (above). `violence` reads the same field, as Armageddon's `vio` does |
| `game_round_max`, `game_round` | Rounds possible (3 Versus, 3 or 1 Puzzle, 1 Chess) and played |
| `deathtraps_on` | Death traps setting |
| `game_aborted`, `profile_aborted` | A player left: 1, and that player's profile ID (`0x409ee0`) |
| `disconnect`, `disconnect_type` | The connection was lost: 1, and the error class (`0x409f30`) |
| `pid_0`, `auth_0`, `dnas_unique_id_0`, `player_dob_*_0` | The sender's profile ID, proof, DNAS ID and birth date |
| `profile_id_<n>`, `player_name_<n>`, `player_city_<n>`, `player_state_<n>` | Player `n`: 0 is always the sender's own player, 1 the opponent (`0x40ad90`) |
| `fatality_<n>`, `character_<n>` | Versus: result field 0, the same for both players, and the character |
| `character_<n>`, `pieces_<n>`, `spells_<n>`, `traps_<n>`, `moves_<n>`, `matches_<n>` | Chess |
| `round_<r>_round_winner_<n>` | Versus: 1 when player `n` won round `r` (0..2) |
| `round_<r>_life_<n>`, `round_<r>_handicap_<n>`, `round_<r>_deathtrap_<n>`, `round_<r>_time_left` | Versus round details |
| `round_<r>_alive_<n>` | Puzzle: 1 when player `n` survived round `r` |
| `round_<r>_puzzle_score_<n>`, `most_blocks`, `biggest_chain`, `supers`, `quickest_kill` | Puzzle round details (same pattern) |
| `round_0_chess_score_<n>` | Chess: 1 for the winner (`0x371270`) |
| `place_<k>_team_<n>` | Chess (k = 0..4) |

How the game decides a match (**client**):
- **Versus:** the round winner field holds the winning slot plus 1; the
  report turns it into one flag per player.
- **Puzzle:** a player survives a round unless the game marks their round
  value −1 (`0x2d6ef0`), and the match winner is the player who survived
  more rounds (`0x2d6dd0`).
- **Chess:** the winner's chess score is set to 1 (`0x371270`).
- **Leaving:** a network error handler (`0x413640`) marks the match aborted
  and names a player for two errors (−8 and −13), and marks a plain
  disconnect for every other error.

**Observed** profile snapshot (`snapshot_type` 2, `0x40a090`): unsuffixed
`profile_id`, `player_name`, `player_city`, `player_state`,
`player_dob_month`, `player_dob_day`, `player_dob_year`, `dnas_unique_id`
and `game_ver`, with `pid_0` and `auth_0`. Production saw one right after
sign-in.

## Stats rules

The [shared rules](../mkarmps2/README.md#stats-rules) apply (a match counts
once, by its key: game type, `unique_game_id` and the sorted profile IDs;
only the sender's own report counts; streaks; rankings). What Deception
reads. Each rule follows the client code cited under
[match reports](#match-reports); no Deception match has been seen yet, so
every result below is a **candidate** until one is.

- **Players:** a report counts only with two distinct `profile_id_<n>`
  players, one of them the sender (`pid_0`). Client: `profile_id_0` is the
  console's own account, `profile_id_1` the opponent's (`0x40ad90`).
- **Versus:** the player with more `round_winner` rounds wins (client:
  `0x40aa50`). A fatality (`fatality` 1) adds to the winner's fatalities, as
  Armageddon's `ft` (**candidate:** the code only shows it is result field
  0, `0x40a9e0`).
- **Puzzle:** the player with more `alive` rounds wins (client: `0x2d6dd0`
  decides the match the same way).
- **Chess:** the player whose `round_0_chess_score` is 1 wins (client:
  `0x371270`).
- **Equal rounds:** not counted. This is our rule.
- **A player left** (`game_aborted` 1): the player `profile_aborted` names
  gets a disconnect and their streak goes to 0 (client: `0x409ee0` sets
  both). Nobody gets a win or a loss, and a report whose `profile_aborted`
  names neither player is not counted. These are our rules, the same as
  Armageddon's.
- **A lost connection** (`disconnect` 1 alone) names nobody (client:
  `0x409f30`), so it counts for no one. Armageddon blames the player in
  `pro` instead, because its reports always name one. This is our rule,
  not the game's, so the community can change it.

Each report must carry its sender's proof, as below.

## Proofs

**Client:** the same stats SDK copy as Armageddon. Its three commands
decrypt from the same `ProjectAphex` XOR (`\newgame\` at `0x581fd0`,
`\updgame\`, `\auth\`), and `\authp\` is missing. `auth_0` is the same
`GenerateAuth` proof: the hex MD5 of the password followed by the session
challenge. The password is the account's at offset `0x8d`, the one the game
signs in to GP with (`0x429000` passes it to the GP connect), and copied
into the profile snapshot's builder (`0x408e00`).

`Rules.Verify` checks it as for Armageddon, with the sender's stored
password. `REOPENEDSPY_MKD_PROOFS=false` turns the check off.

**Observed** on 2026-12-12: the first production profile snapshot
carried a challenge and `auth_0`. When the check was deployed, it
verified against the player's stored password, and the snapshot was applied.

## Stats site

**Client:** `http://gamestats.gamespy.com/mkdeceptionps2/` (`0x5c9220`).
The parsers are Armageddon's, at other addresses, so
[the same site](../mkarmps2/README.md#stats-site) serves both folders
(`/mkdeceptionps2/`, `/mkdeceppalps2/`):

- `%sGetServerInfo.asp?title_id=%s` and
  `%sGetPlayerStats.asp?profile_id=%d` (`0x5ca340`, `0x5ca430`).
- `GetPlayerStats` (`0x3f9f00`): the `PLAYER` element found by
  `profile_id`, then `profile_last_updated`, `city`, `state` (joined as the
  lobby key `b_loc`), the birth date when the profile isn't local, the
  `time_*` attributes and `voice_eligible_age`.
- `GAME_STATS` and the player's own `STATS` rows (`0x40f680`): `rank`,
  `position`, `wins`, `losses`, `streak`, `disconnects` (table `0x57fd30`)
  as lobby keys `b_<type>_<i>`, for game types below 3.
- `GetOnlineStats.asp` and `GetHOFStats.asp` (`0x40ec40`, tables
  `0x40b730`): the same `STATS`, `ENTRY` and `SORTS` format, up to 10 pages,
  and `page_type` 2 read as one six-field record per game type.
- News (`0x40e840`): `%snews/news.html` (`0x5cdad0`), found as `NEWS` with
  `articles` exactly `10`, then `ARTICLE` `subject`, `date` and `file`
  (`%snews/%s`).

Served pages:
- **Ladders** (`GetOnlineStats.asp`): "TOP KOMBATANTS" for each mode.
- **Hall of fame** (`GetHOFStats.asp`): MOST WINS, BEST STREAK and MOST
  FATALITIES (Versus); MOST PUZZLE WINS and BEST PUZZLE STREAK; MOST CHESS
  WINS and BEST CHESS STREAK.
- **News:** from the `news` table, managed with
  `reopenedspy-news -game mkdeceptionps2` (or `mkdeceppalps2`), or a
  built-in welcome.

**Observed:** OpenSpy's stub site let the game sign in, but its
`GetOnlineStats.asp` failed (the stubs read a leaderboard document nothing
writes). `REOPENEDSPY_MKD_STATS=false` brings the stubs back.

## Lobby keys

**Client:** the game sets `b_<type>_<i>` from `GAME_STATS`, and `city`,
`state` and `b_loc` from the player page, on its account (`0x40f680`,
`0x3f9f00`). The shared [overlay](../mkarmps2/README.md#lobby-keys) serves
the three modes' `b_<type>_0..5` from the stats pages. Whether Deception
also publishes only a sign-in copy, as Armageddon does, is a **candidate**.
The overlay is right either way.

## Relay

NAT negotiation and the relay are shared by every game. Deception's match
reports, finished or not, count as the
[success signal](../../services/natneg.md#adaptive-signals); its profile
snapshots do not (`snapstats.Matcher`). Evidence:
- **Observed:** the one profile snapshot so far came right after sign-in
  (2026-12-12).
- **Client:** it is built from the signed-in account (`0x40a090`, data from
  `0x408e00`).
- **Candidate:** that every sign-in sends one, and that match reports
  arrive only after a match was played.

## Retail tests

- **Candidate:** a finished match sends two reports with the same
  `unique_game_id`, and the keys and results read as above in all three
  modes.
- **Candidate:** which player `profile_aborted` names for errors −8 and
  −13, and that a player quitting from the pause menu is one of them.
- **Candidate:** `fatality` is a fatality finish.
- **Candidate:** the stats screens show the ladders, the hall of fame and
  the player's own row, and the news appears.
- **Candidate:** whether Deception publishes its lobby keys only from a
  sign-in copy, as Armageddon does, and whether the lobby shows current
  stats from the overlay.
- **Candidate:** every sign-in sends a profile snapshot, which must not
  mark a NAT negotiation pair as connected.
- **Candidate:** the PAL disc matches the US one.

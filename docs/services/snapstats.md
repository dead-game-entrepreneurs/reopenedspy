# Snapshot stats

Package `internal/service/snapstats`. Index: [services](README.md).

## Role

The shared stats pipeline for games that report results through
[gstats](gstats.md) snapshots (`\newgame\` / `\updgame\`). GameSpy's
backend turned those snapshots into each game's rankings, medals and
leaderboards; OpenSpy published them to RabbitMQ for per-game processors.
ReOpenedSpy runs one processor for every game and keeps the per-game part
to a `Ruleset`:

```
host ──\updgame\ done──▶ gstats ──push──▶ snapstats.Processor ──▶ Ruleset.Add  ──▶ player progress page
                           │                 ▲ sweep (30 s)          Ruleset.Persist ─▶ persist slot (gstats getpd)
                           └─ game_snapshots ┘                                        page ─▶ game's web stats page
```

- **Push and sweep.** gstats hands each completed snapshot to
  `Processor.SnapshotCompleted`, which queues its ID without blocking the
  host's connection; a sweep every `REOPENEDSPY_SNAPSTATS_POLL` picks up
  anything dropped or left from before a restart. Both run on the
  processor's one goroutine, and a snapshot is applied only while
  unprocessed, then marked processed. Each sweep, and each pushed
  snapshot, first drains the game's backlog oldest first, batch after
  batch, so results apply in play order. While an older snapshot keeps
  failing, newer ones of that game wait for it.
- **Unfinished snapshots.** A snapshot without a `done` update is kept for
  6 hours (`Options.Abandon`) and then marked processed without being
  applied. Games call `NewGame` at every round start but send the final
  update only for rounds that count, so these are normal.
- **Startup.** `Run` first brings every page up to the current rules
  (`Ruleset.Refresh`: a medal added since is awarded, dated then, and saved)
  and rewrites its persist slots, so a rule change (a merit formula, a medal)
  reaches players without new rounds. A game whose rewrite fails (the
  database is down) is retried at every sweep.
- **Retries never count a round twice.** Each page (a JSON object) keeps the
  last 32 snapshot IDs added to it under `snapstats_applied`, written in the
  same update as the totals. A snapshot retried after a later step failed
  (another player's page, a persist slot, marking it processed) skips the
  pages it already reached and only rewrites their slots.

## Rounds

`ParseRound` reads a snapshot's last update. It is a round only when that
update has `done` set. The SDK convention for player keys is `<key>_<n>`:

- A key whose last `_` is followed by a decimal `n` (0-255, no sign) is
  player `n`'s key `<key>`. Every other key is a game key.
- A player's `pid` is their profile ID when it is a positive 31-bit number;
  players without one are not counted.
- `Number` reads a value as a non-negative number. Missing, malformed,
  negative or absurd (above 10^12) values read 0, because the host is a
  player's console and is not trusted.

The processor counts each profile once per round. Profiles that do not
exist are skipped and logged at debug.

## Rulesets

```go
type Ruleset interface {
	PageKey() string                                          // player progress page of the totals
	Accept(r Round) bool                                      // whether a round counts
	Add(old json.RawMessage, r Round, p Player) (json.RawMessage, error)
	Refresh(page json.RawMessage, now time.Time) (json.RawMessage, error) // current rules; nil when unchanged
	Persist(page json.RawMessage) ([]Slot, error)             // server-written persist slots
}
```

- Totals are a JSON object in the `sake` player progress table, keyed by
  game, profile and `PageKey`; the key `snapstats_applied` is the processor's. A game's web page reads them back with
  `PlayerProgressPages`.
- `Persist` derives slots from the page alone (no clock), so rewriting them
  is repeatable; anything dated belongs in the page, through `Add` or
  `Refresh`. Slots are written with `storage.Persist.SetPersistData` for the
  page's profile and game, typically public read-only (type 2), which clients
  read with `\getpd\`.
- A ruleset that also implements `PlayerLister` (`Players(r Round) []Player`)
  names the players a round updates, for games whose snapshots identify
  players by other keys than `pid_<n>`. Mortal Kombat: Armageddon's reports
  name both players with `pi_<n>` (Deception's with `profile_id_<n>`), but
  only the sender has a `pid`.
- A ruleset that also implements `Matcher` (`IsMatch(r Round) bool`) tells
  a played match, counted or not, from other snapshots, such as a profile
  update sent at sign-in. `Processor.IsMatch` answers for NAT negotiation's
  [success signal](natneg.md#adaptive-signals); a game without one counts
  every snapshot.
- Rules decide what a round means. Keep formulas that are not in the client
  (merit, ranks) computed from stored totals, so a change applies to every
  past round.

| Game | Ruleset | Page | Persist slots |
| --- | --- | --- | --- |
| Black Hawk Down, Team Sabre (PS2) | `blkhwkdnps2.Rules` | `stats` | rank, merit and medals, type 2 index 0 ([rank slot](../games/blkhwkdnps2/leaderboards.md#rank-slot)) |
| Mortal Kombat: Armageddon (PS2, NTSC and PAL) | `kombat.Rules` with `mkarmps2.Game` | `mkstats` | none: the game reads its stats over HTTP ([stats site](../games/mkarmps2/README.md#stats-site)) |
| Mortal Kombat: Deception (PS2, NTSC and PAL) | `kombat.Rules` with `mkdeceptionps2.Game` | `mkstats` | none, as Armageddon ([mkdeceptionps2](../games/mkdeceptionps2/README.md)) |

BF2142 keeps its own processor (`internal/games/bf2142/stats`) for its
Stella stats site.

### Proofs

A ruleset that also implements `Verifier`
(`Verify(ctx, Round) (Verdict, error)`) checks the sender's proof before a
round counts:
- `Rejected` rounds are marked processed and logged (`snapshot not counted`,
  reason `proof rejected`).
- `Verified` rounds set `Round.Verified`.
- `Unchecked` rounds, with nothing to check, count unverified.
- An error leaves the snapshot for the next sweep.

`Round.Challenge` is the gstats session challenge the snapshot was sent
under (empty for snapshots stored before migration `0009`). Games make
their players' proofs with it (the SDK's `GetChallenge`).

Mortal Kombat: Armageddon checks `aut_0`
([proofs](../games/mkarmps2/README.md#proofs)), Deception the same proof
as `auth_0` ([proofs](../games/mkdeceptionps2/README.md#proofs)). That Black Hawk Down's
`auth_<n>` keys are the same kind of proof is a **candidate** (not read from
its client yet), and nothing checks them.

### Adding a game

1. Read the snapshot builder in the client: its game and player keys, when
   it calls `SendGameSnapShot` with `done`, and what it reads back (persist
   slots from `GetPersistData`, a web stats page).
2. Write `internal/games/<slug>` with a `Ruleset` and its totals type, and
   register it in `internal/server/wire.go` (`wireSnapStats`).
3. Test with a synthetic snapshot through `Processor.ProcessPending` and
   read the persist slot as the client parses it.

## Logging

Info: `game snapshot applied` (snapshot, game_id, host_profile_id, players).
Debug: `player stats added`, `snapshot player has no profile`,
`snapshot not counted`, `unfinished snapshot dropped`, `persist slots
synced` (profiles, refreshed), `snapshot queue full; left for the sweep`.
Error: processing and persist sync failures. Snapshot contents are not logged.

## Not done

- Applying a round is not one transaction: a storage failure partway leaves
  the players already added and the snapshot unprocessed. The retry finishes
  it without adding anyone twice (above), as long as fewer than 32 other
  snapshots reached those pages in between.
- Only Mortal Kombat: Armageddon checks its proofs ([above](#proofs)). For
  other games the `auth_<n>` proofs hosts send with each player are not
  checked, so a
  modified host could report rounds for any profile.

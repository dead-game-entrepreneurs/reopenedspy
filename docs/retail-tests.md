# Retail tests

Little in ReOpenedSpy has yet been checked against a retail game; what has is
labelled **observed** on its page with the game, build and date. Each service
page ends with a **Retail tests** section listing its unverified claims,
labelled by evidence (read from upstream code, read from client code, or a
candidate). Record results there, with the game, disc or build, and date.

- [QR](services/qr.md#retail-tests) and [server browsing](services/sb.md#retail-tests)
- [NAT negotiation](services/natneg.md#retail-tests) and the [relay](services/relay.md#retail-tests):
  most important is whether games accept a relay endpoint in CONNECT
  (observed for Black Hawk Down, PS2); then the adaptive prediction's
  symmetric-mapping check, filtering classes and direct-failure prediction
  on real symmetric and carrier-grade NATs
- [Accounts](services/accounts.md#retail-tests), [GP](services/gp.md#retail-tests),
  [search](services/search.md#retail-tests)
- [gstats](services/gstats.md#retail-tests) (notably which games send a
  password proof in `\authp\`) and [CD key](services/cdkey.md#retail-tests)
- [Peerchat](services/peerchat.md#retail-tests)
- [FESL](services/fesl.md#retail-tests): which certificate unpatched BF2142 accepts
- [UT master](services/utmaster.md#retail-tests)
- [Web services](services/web.md#retail-tests)
- [Black Hawk Down announcements](games/blkhwkdnps2/announcements.md#retail-tests):
  the list and message formats on both games.
- [Black Hawk Down leaderboards](games/blkhwkdnps2/leaderboards.md#retail-tests):
  the reply format and the server's merit and rank; whether its `auth_<n>` keys are the same
  password-and-challenge proof as Mortal Kombat: Armageddon's `aut_0`
  ([snapstats](services/snapstats.md#proofs))
- [Mortal Kombat: Armageddon](games/mkarmps2/README.md#retail-tests): the
  stats screens and news with the served XML, and what `ft`, `dto` and Motor
  Kombat places mean; that a console's `aut_0` verifies (password plus session
  challenge, read from client code); that the PAL disc (`mkarmpalps2`) matches the US one; what
  the six-field `page_type` 2 record is for; and that `pro` names the player
  who dropped
- [Mortal Kombat: Deception](games/mkdeceptionps2/README.md#retail-tests):
  the match report keys and results read from client code (round winners,
  puzzle survivors, the chess score); that a finished match sends two
  reports with the same `unique_game_id`; which player `profile_aborted`
  names; that `fatality` is a fatality finish; whether the game publishes lobby keys only from a sign-in copy
  and the lobby shows the overlay's current stats; that every sign-in sends
  a profile snapshot; the stats screens and news; and the PAL disc
  (`mkdeceppalps2`)
- [Server stats](services/registry.md#stats): the names behind games' numbered
  settings, such as Midnight Club 3's `city` and `type` (observed in a retail
  heartbeat on 2026-12-11: `gamemode` `openstaging`, `city` 3, `type` 4)

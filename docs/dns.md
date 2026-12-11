# DNS

Games find GameSpy by name, so a player's resolver (or the console's DNS
setting) must answer these names with `REOPENEDSPY_ADVERTISE_IP`. ReOpenedSpy does not
serve DNS; use the operator's resolver
([revive-dns](https://github.com/dead-game-entrepreneurs/revive-dns)).

The simplest rule is a wildcard: **`gamespy.com`, `*.gamespy.com`,
`gamespy.net` and `*.gamespy.net`**. The names below are the GameSpy SDK's
defaults (`<gamename>` is the game's catalog name); the source is the SDK
and upstream configuration, and individual games may differ (candidate until
a retail test).

| Name | Service |
| --- | --- |
| `<gamename>.master.gamespy.com`, `<gamename>.ms<N>.gamespy.com`, `master.gamespy.com` | QR (UDP 27900), server browsing (TCP 28900, 28910) |
| `<gamename>.available.gamespy.com` | QR availability check (UDP 27900) |
| `natneg1.gamespy.com`, `natneg2.gamespy.com`, `natneg3.gamespy.com` | NAT negotiation (UDP 27901). With `REOPENEDSPY_NATNEG_SECOND_IP`, point `natneg2` at the second address so symmetric NATs can be detected ([natneg](services/natneg.md#adaptive-signals)) |
| `gpcm.gamespy.com` | GP (TCP 29900) |
| `gpsp.gamespy.com` | search (TCP 29901) |
| `<gamename>.gamestats.gamespy.com`, `gamestats.gamespy.com` | gstats (TCP 29920) |
| `<gamename>.key.gamespy.com`, `key.gamespy.com` | CD key (UDP 29910) |
| `peerchat.gamespy.com` | peerchat (TCP 6667) |
| `<gamename>.auth.pubsvs.gamespy.com`, `<gamename>.comp.pubsvs.gamespy.com`, `<gamename>.sake.gamespy.com`, `motd.gamespy.com`, `stella.prod.gamespy.com` | web services (HTTP 80 via the reverse proxy, [web](services/web.md)) |
| `www.novalogic.com`, `novalogic.com` | Black Hawk Down (PS2) and Team Sabre ANNOUNCEMENTS (HTTP 80 via the reverse proxy, [announcements](games/blkhwkdnps2/announcements.md)) |
| `bf2142-pc.fesl.ea.com` | FESL for Battlefield 2142 (TCP 18300) |
| `ut2004master1.epicgames.com`, `ut2004master2.epicgames.com` (UT2004), `ut2003master1.epicgames.com` (UT2003) | UT master (TCP 28902) |

Platform checks that come before GameSpy (the PS2's DNAS, for example) are
not part of ReOpenedSpy.

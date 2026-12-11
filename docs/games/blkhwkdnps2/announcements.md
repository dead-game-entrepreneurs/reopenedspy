# Black Hawk Down announcements (PS2)

Delta Force: Black Hawk Down (`blkhwkdnps2`) and Team Sabre
(`blkhwkdntsps2`) on PlayStation 2 have an online ANNOUNCEMENTS screen
(text entry `0x5f`). Its messages come from NovaLogic's web site, not from
GameSpy. Package `internal/games/blkhwkdnps2` (`News`), routed on the web
listener by host ([web](../../services/web.md#host-names-and-routes)).

Evidence labels as in [leaderboards.md](leaderboards.md): **client** = read
from client code (Black Hawk Down `SLUS_211.24` addresses, Team Sabre
`SLUS_214.14` in brackets).

## Requests

**Client.** Plain `GET`s through the game's HTTP wrapper (`0x16a5f0`) to
`www.novalogic.com`, port 80:

| | Black Hawk Down | Team Sabre |
| --- | --- | --- |
| List | `/rebellion/<lang>/bhdannounce.txt` (`0x2ddb38`) | `/rebellion/teamsabre/<lang>/msglist.txt` (`0x2f1b40`) |
| Message | `/rebellion/<lang>/<file>` (`0x2ddc90`) | `/rebellion/teamsabre/<lang>/<file>` (`0x2f1c90`) |
| EULA | `/rebellion/eula_unicode_<lang>.txt` (`0x2dbe50`) | same |

`<lang>` is the game's language code: `en fr ge it sp ru am jp` (table
`0x3f9ec0`). The list is fetched once per online session, then each listed
message in turn. If any fetch fails, the remaining messages are not fetched.

## List file

**Client** (parser `0x2de098` [`0x2f2098`], identical in both games):

- Lines end with `\r\n`, the only break the parser splits on. A file with
  bare `\n` reads as one line.
- Leading spaces and tabs are skipped; empty lines and lines starting with
  `#` are ignored; tabs become spaces and trailing spaces are dropped.
- Each line is `<id>,<date>,<file>`, with spaces allowed after each comma:
  - `id` is read with `strtol`, and a line whose id is 0 is skipped.
  - `date` must be at least 10 characters, read as `YYYY?MM?DD`: year 2000
    or later, month 1-12, day 1-31.
  - `file` (up to 63 characters) is the message's name in its URL.
- At most 32 entries are kept.

The date becomes a sort key (`day + (month-1)×31 - 1 + year×400`).

## Messages

**Client** (`0x2ddc90`):

- A body starting with the UTF-16LE byte order mark `FF FE` is read as
  UTF-16LE text. Any other body is read as 8-bit text. Either way, up to
  0x5000 characters are kept.
- The screen lists up to 14 entries at a time, each as its date
  (`MM/DD/YYYY`-style, from the sort key) and the start of its body, so the
  first line reads as a headline. Opening one shows the whole body
  word-wrapped at 80% of the screen width, and it scrolls.
- Line breaks are `\n`: the wrapper (`0x182550`) breaks at LF and at spaces.
  A CR is not handled, so bodies use LF only.
- `0x2ddfd8` returns the body with the newest date (the first of equal dates)
  and marks it read.

## EULA

**Client** (`0x2dbe50`): a fetched EULA is used only when it starts with the
UTF-16 byte order mark. Otherwise, or when the fetch fails, the game shows
its built-in text (entry `0x46e`). ReOpenedSpy does not serve one (404), so
the built-in text appears, as it did before the host resolved at all.

## Server

`blkhwkdnps2.News` answers both games and every language with the same
messages:

- The list is `<n>,<YYYY-MM-DD>,msg<n>.txt` per message, newest first, with
  CRLF and a `#` comment line.
- Each `msg<n>.txt` is UTF-16LE with a BOM, CRLF converted to LF.
- With no `REOPENEDSPY_BHD_NEWS_DIR`, the one message is a built-in welcome
  (`Welcome`).
- With a directory, every file named `YYYY-MM-DD-<name>.txt` (name: letters,
  digits, `-`, `_`) is a message dated by its name, its UTF-8 contents
  trimmed. The newest 32 are kept. A directory without such files stops the
  server at startup. Files are read once at startup.

| Variable | Default | Meaning |
| --- | --- | --- |
| `REOPENEDSPY_BHD_NEWS` | `true` | Serve the announcement host |
| `REOPENEDSPY_BHD_NEWS_DIR` | unset | Message files (inside the container, e.g. under `/secrets`) |

DNS must point `www.novalogic.com` (and `novalogic.com`) at the reverse
proxy, which forwards it like the GameSpy web hosts
([dns.md](../../dns.md), [web-nginx.conf](../../services/web-nginx.conf)).

## Retail tests

- **Client, unverified on hardware:** the list and UTF-16 bodies above show
  in ANNOUNCEMENTS on both games, with LF line breaks and the first line as
  the list headline.
- **Candidate:** which characters the game's font draws (keep to ASCII and
  Latin-1).

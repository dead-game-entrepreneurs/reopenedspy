# Logging

re-spy writes structured JSON logs (`log/slog`) to stdout. The default level
is meant to stay on in production and still be enough to investigate a
player's report: who connected, from where, which game, what they did and why
it ended.

`RESPY_LOG_LEVEL` selects `debug`, `info` (default), `warn` or `error`.

Logs contain client IP addresses, account names (nicks, unique nicks and
profile IDs) and game names on purpose. Treat them like the database:
keep them private. Never logged at any level:

- passwords, password hashes and login proofs or responses;
- auth tokens, login tickets, preauth tickets, session keys and challenges;
- CD keys and CD key hashes;
- e-mail addresses and dates of birth;
- chat, buddy-message and IRC message text;
- cipher keys and certificate private keys.

## Levels

| Level | Use it for |
| --- | --- |
| `error` | A service failed or stopped: a listener died, the database was unreachable, a storage call failed |
| `warn` | Something an operator should look at: a client dropped for not reading its replies, throttled authentication, refused connections (at most once per IP per minute), relay capacity exhausted, `direct` relay mode at startup |
| `info` | One line per meaningful event, never one per packet |
| `debug` | Packet flows: message names and sizes, QR heartbeats, SB list requests, natneg packets, relay drops with their `reason`, stats requests |

Events at `info` include: startup (each runtime, its services and
listeners), connections opened and closed (`reason`, `duration_ms`), logins
accepted or rejected (`reason`), accounts and profiles created, buddy and
block changes, game servers registered and removed, natneg sessions and their
results, relay leases, peerchat registrations, channel joins and operator
actions, FESL logins, UT master servers registered.

## Fields

| Key | Meaning |
| --- | --- |
| `runtime` | the service group (`master`, `presence`, `chat`, `natneg`, ...), on every runtime line |
| `listener` | the protocol (`qr`, `sb1`, `sb2`, `gp`, `search`, `gstats`, `peerchat`, ...) |
| `gamename`, `game_id` | the catalog game a message concerns |
| `conn` | short ID of a TCP connection; every line from that session carries it |
| `ip`, `port` | client address (other ports get their own keys: `local_port`, `relay_port`, `query_port`) |
| `user` | the nick, unique nick or profile the client logged in as, attached at login |
| `profile_id`, `user_id` | GameSpy profile and user numbers |
| `reason` | why something was refused, released or closed |
| `duration_ms` | how long a connection lasted |
| `err` | an error value |

The message (`msg`) is a short event name in lower case, such as
`login accepted`; details go in fields. Services log through the session's
logger (`Session.Log`), which already carries `runtime`, `conn`, `ip` and
`port` (and `user` after login), or through the runtime's logger for events
without a session.

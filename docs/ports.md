# Ports

GameSpy clients dial fixed ports, so these are the defaults and rarely
change; each has a `RESPY_*_PORT` setting for testing or a proxy. Open them
in the host firewall (and any provider firewall) for the services you run.

| Port | Proto | Service | Setting |
| --- | --- | --- | --- |
| 27900 | UDP | QR | `RESPY_QR_PORT` |
| 16500 | UDP | QR prober (outbound queries; replies return here) | `RESPY_QR_PROBER_PORT` (0 off) |
| 28900 | TCP | server browsing v1 | `RESPY_SB_V1_PORT` |
| 28910 | TCP | server browsing v2 | `RESPY_SB_V2_PORT` |
| 27901 | UDP | NAT negotiation | `RESPY_NATNEG_PORT` |
| 27902 | UDP | NAT negotiation port probe | `RESPY_NATNEG_PORT_PROBE_PORT` (0 off) |
| 30700-30899 | UDP | relay pool, only with `RESPY_RELAY_MODE=relay` or `adaptive` | `RESPY_RELAY_FIRST_PORT`, `RESPY_RELAY_LAST_PORT` |
| 29900 | TCP | GP | `RESPY_GP_PORT` |
| 29901 | TCP | search | `RESPY_SEARCH_PORT` |
| 29920 | TCP | gstats | `RESPY_GSTATS_PORT` |
| 29910 | UDP | CD key | `RESPY_CDKEY_PORT` |
| 6667 | TCP | peerchat | `RESPY_PEERCHAT_PORT` |
| 18300 | TCP | FESL (Battlefield 2142) | `RESPY_FESL_BF2142_PORT` |
| 28902 | TCP | UT2003/UT2004 master | `RESPY_UTMASTER_PORT` |
| 80 | TCP | web services, through a reverse proxy to `RESPY_WEB_PORT` (18111, loopback) | [web](services/web.md) |
| 18110 | TCP | health and stats, loopback only | `RESPY_HTTP_PORT` |
| 55443 | TCP | bundled PostgreSQL, loopback only | `RESPY_PG_PORT` |

With `RESPY_NATNEG_SECOND_IP`, NAT negotiation also listens on UDP 27901
and 27902 at that address. Two listeners of one protocol may not share a
port; the configuration refuses overlaps, including the relay pool.

## Packet identification

Every service has its own port, so traffic is identified by port. On the
QR port, a datagram starting with `\` is QR version 1, anything else QR
version 2 ([qr](services/qr.md)).

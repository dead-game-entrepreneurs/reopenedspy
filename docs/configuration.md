# Configuration

All settings are `RESPY_*` environment variables, read at start. Compose
passes them from `.env` ([.env.example](../.env.example)). Durations use Go
syntax (`90s`, `10m`, `6h`); an unset or empty optional setting keeps its
default.

## Process

| Variable | Default | Meaning |
| --- | --- | --- |
| `RESPY_ADVERTISE_IP` | required | IPv4 address players reach |
| `RESPY_BIND_IP` | `0.0.0.0` | Address the game listeners bind |
| `RESPY_ALLOWED_CIDRS` | `0.0.0.0/0` | IPv4 networks allowed to connect |
| `RESPY_MAX_CONNECTIONS`, `RESPY_CONNECTIONS_PER_IP` | 8192, 64 | TCP connection limits |
| `RESPY_SERVICES` | all (FESL only with a certificate) | Comma-separated: `qr`, `sb`, `natneg`, `gp`, `search`, `gstats`, `cdkey`, `peerchat`, `fesl`, `utmaster`, `web` |
| `RESPY_DATABASE_URL` | required (Compose sets the bundled one) | PostgreSQL URL; password in `PGPASSWORD` |
| `RESPY_HTTP_BIND`, `RESPY_HTTP_PORT` | `127.0.0.1`, 18110 | Health and stats listener |
| `RESPY_WEB_BIND`, `RESPY_WEB_PORT` | `127.0.0.1`, 18111 | Web services listener |
| `RESPY_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` ([logging](logging.md)) |

## Accounts

| Variable | Default | Meaning |
| --- | --- | --- |
| `RESPY_PREAUTH_KEY_FILE` | generated per run | RSA key signing pre-auth tickets (PEM PKCS#1/PKCS#8, or base64 DER as upstream) |
| `RESPY_SESSION_TTL` | `6h` | Auth session lifetime |

## Master server, NAT negotiation and relay

| Variable | Default | Meaning |
| --- | --- | --- |
| `RESPY_QR_EXPIRE_SCAN`, `RESPY_QR_EXPIRE_IDLE`, `RESPY_QR_TTL` | `60s`, `420s`, `600s` | How often idle servers are checked, when one is delisted, when it is forgotten |
| `RESPY_SB_PUSH_KEYS` | `false` | Send the catalog's default keys after the first list (upstream never did) |
| `RESPY_NATNEG_SECOND_IP` | unset | Second local IPv4 for full NAT type detection |
| `RESPY_NATNEG_SKIP_ERT` | `false` | Skip the reachability tests |
| `RESPY_RELAY_MODE` | `direct` (relay off, as OpenSpy) | `relay`, `adaptive` or `direct` ([relay](services/relay.md)) |
| `RESPY_RELAY_ADVERTISE_IP`, `RESPY_RELAY_BIND_IP` | the advertise and bind addresses | Relay addresses |
| `RESPY_RELAY_FIRST_PORT`, `RESPY_RELAY_LAST_PORT` | 30700, 30899 | Relay pool |
| `RESPY_RELAY_IDLE_TIMEOUT` | `60s` | Releases an idle relayed pair |

## Presence, stats and chat

| Variable | Default | Meaning |
| --- | --- | --- |
| `RESPY_GP_IDLE_TIMEOUT` | `6h` | Closes a silent GP connection |
| `RESPY_GP_OFFLINE_MESSAGES` | 50 | Offline messages kept per profile (-1 off) |
| `RESPY_GSTATS_KEEPALIVE`, `RESPY_GSTATS_IDLE_TIMEOUT` | `600s`, `1h` | gstats keep-alive and idle limit |
| `RESPY_GSTATS_CDKEY_FALLBACK_PROFILE` | 0 (off) | Profile a failed CD key login signs in as |
| `RESPY_CDKEY_ENFORCE` | `false` | Refuse unknown keys for games whose rule says so |
| `RESPY_PEERCHAT_SERVER_NAME` | `Matrix` | Name in peerchat's welcome lines |

## FESL and the UT master

| Variable | Default | Meaning |
| --- | --- | --- |
| `RESPY_FESL_SSL_CERT`, `RESPY_FESL_SSL_KEY` | unset | PEM certificate chain and RSA key for FESL ([fesl](services/fesl.md)) |
| `RESPY_FESL_TLS` | `false` | Hand clients offering TLS to Go's TLS server |
| `RESPY_FESL_STRCRYPT_KEY` | unset | RSA key for saved-login strings |
| `RESPY_FESL_BF2142_TOS_PATH` | unset | Terms-of-service text |
| `RESPY_FESL_BF2142_MESSAGING_HOST`/`_PORT`, `RESPY_FESL_BF2142_THEATER_HOST`/`_PORT` | unset | Hello reply fields |
| `RESPY_UTMASTER_MOTD`, `RESPY_UTMASTER_COMMUNITY_MOTD` | built-in | UT news text |

## Web services

| Variable | Default | Meaning |
| --- | --- | --- |
| `RESPY_WEB_AUTH_KEY_FILE` | generated per run | RSA key signing AuthService certificates and decrypting passwords |
| `RESPY_WEB_PEER_KEY_FILE` | generated per run | Peer key pair given to clients in certificates |
| `RESPY_WEB_AUTH_TOKEN_EXPIRY` | `1h` | `LoginPs3Cert` token lifetime |
| `RESPY_WEB_PS3_PROFILE_ID` | 0 (refuse) | Profile `LoginPs3Cert` signs in |
| `RESPY_WEB_SAKE_MAX_FILE` | 16 MiB | SAKE upload limit |
| `RESPY_WEB_GSA_PRODUCT_ID`, `RESPY_WEB_GSA_STATIC_DIR` | 60, unset | GameSpy Arcade product and download files |
| `RESPY_BF2142_STATS`, `RESPY_BF2142_STATS_POLL` | `true`, `30s` | BF2142 stats site and snapshot processing |

Ports are listed in [ports.md](ports.md).

# Configuration

All settings are `REOPENEDSPY_*` environment variables, read at start. Compose
passes them from `.env` ([.env.example](../.env.example)). Durations use Go
syntax (`90s`, `10m`, `6h`); an unset or empty optional setting keeps its
default.

## Process

| Variable | Default | Meaning |
| --- | --- | --- |
| `REOPENEDSPY_ADVERTISE_IP` | required | IPv4 address players reach |
| `REOPENEDSPY_BIND_IP` | `0.0.0.0` | Address the game listeners bind |
| `REOPENEDSPY_ALLOWED_CIDRS` | `0.0.0.0/0` | IPv4 networks allowed to connect |
| `REOPENEDSPY_MAX_CONNECTIONS`, `REOPENEDSPY_CONNECTIONS_PER_IP` | 8192, 64 | TCP connection limits |
| `REOPENEDSPY_SERVICES` | all (FESL only with a certificate) | Comma-separated: `qr`, `sb`, `natneg`, `gp`, `search`, `gstats`, `cdkey`, `peerchat`, `fesl`, `utmaster`, `web` |
| `REOPENEDSPY_DATABASE_URL` | required (Compose sets the bundled one) | PostgreSQL URL; password in `PGPASSWORD` |
| `REOPENEDSPY_HTTP_BIND`, `REOPENEDSPY_HTTP_PORT` | `127.0.0.1`, 18120 | Health and stats listener |
| `REOPENEDSPY_WEB_BIND`, `REOPENEDSPY_WEB_PORT` | `127.0.0.1`, 18121 | Web services listener |
| `REOPENEDSPY_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` ([logging](logging.md)) |

## Accounts

| Variable | Default | Meaning |
| --- | --- | --- |
| `REOPENEDSPY_PREAUTH_KEY_FILE` | generated per run | RSA key signing pre-auth tickets (PEM PKCS#1/PKCS#8, or base64 DER as upstream) |
| `REOPENEDSPY_PASSWORD_KEY_FILE` | unset (MD5 only) | 32-byte key (raw, hex or base64) encrypting passwords for proofs that need them ([accounts](services/accounts.md#passwords)) |
| `REOPENEDSPY_SESSION_TTL` | `6h` | Auth session lifetime |

## Master server, NAT negotiation and relay

| Variable | Default | Meaning |
| --- | --- | --- |
| `REOPENEDSPY_SB_PREFER_NATNEG` | `true` when natneg is enabled here, else `false` | List servers that report `natneg=1` for NAT negotiation even when probed reachable ([sb.md](services/sb.md#reachability)); `false` is upstream's behavior |
| `REOPENEDSPY_QR_PROBER_IP` | `REOPENEDSPY_NATNEG_SECOND_IP`, else `REOPENEDSPY_BIND_IP` | Address the QR prober sends from; must differ from the master's ([qr.md](services/qr.md#prober)) |
| `REOPENEDSPY_QR_EXPIRE_SCAN`, `REOPENEDSPY_QR_EXPIRE_IDLE`, `REOPENEDSPY_QR_TTL` | `60s`, `420s`, `600s` | How often idle servers are checked, when one is delisted, when it is forgotten |
| `REOPENEDSPY_SB_PUSH_KEYS` | `false` | Send the catalog's default keys after the first list (upstream never did) |
| `REOPENEDSPY_NATNEG_SECOND_IP` | unset | Second local IPv4 for full NAT type detection |
| `REOPENEDSPY_NATNEG_SKIP_ERT` | `false` | Skip the reachability tests |
| `REOPENEDSPY_RELAY_MODE` | `direct` (relay off, as OpenSpy) | `relay`, `adaptive` or `direct` ([relay](services/relay.md)) |
| `REOPENEDSPY_RELAY_ADVERTISE_IP`, `REOPENEDSPY_RELAY_BIND_IP` | the advertise and bind addresses | Relay addresses |
| `REOPENEDSPY_RELAY_FIRST_PORT`, `REOPENEDSPY_RELAY_LAST_PORT` | 23000, 23199 | Relay pool |
| `REOPENEDSPY_RELAY_IDLE_TIMEOUT` | `60s` | Releases an idle relayed pair |

## Presence, stats and chat

| Variable | Default | Meaning |
| --- | --- | --- |
| `REOPENEDSPY_GP_IDLE_TIMEOUT` | `6h` | Closes a silent GP connection |
| `REOPENEDSPY_GP_OFFLINE_MESSAGES` | 50 | Offline messages kept per profile (-1 off) |
| `REOPENEDSPY_GSTATS_KEEPALIVE`, `REOPENEDSPY_GSTATS_IDLE_TIMEOUT` | `600s`, `1h` | gstats keep-alive and idle limit |
| `REOPENEDSPY_GSTATS_CDKEY_FALLBACK_PROFILE` | 0 (off) | Profile a failed CD key login signs in as |
| `REOPENEDSPY_CDKEY_ENFORCE` | `false` | Refuse unknown keys for games whose rule says so |
| `REOPENEDSPY_PEERCHAT_SERVER_NAME` | `Matrix` | Name in peerchat's welcome lines |

## FESL and the UT master

| Variable | Default | Meaning |
| --- | --- | --- |
| `REOPENEDSPY_FESL_SSL_CERT`, `REOPENEDSPY_FESL_SSL_KEY` | unset | PEM certificate chain and RSA key for FESL ([fesl](services/fesl.md)) |
| `REOPENEDSPY_FESL_TLS` | `false` | Hand clients offering TLS to Go's TLS server |
| `REOPENEDSPY_FESL_STRCRYPT_KEY` | unset | RSA key for saved-login strings |
| `REOPENEDSPY_FESL_BF2142_TOS_PATH` | unset | Terms-of-service text |
| `REOPENEDSPY_FESL_BF2142_MESSAGING_HOST`/`_PORT`, `REOPENEDSPY_FESL_BF2142_THEATER_HOST`/`_PORT` | unset | Hello reply fields |
| `REOPENEDSPY_UTMASTER_MOTD`, `REOPENEDSPY_UTMASTER_COMMUNITY_MOTD` | built-in | UT news text |

## Web services

| Variable | Default | Meaning |
| --- | --- | --- |
| `REOPENEDSPY_WEB_AUTH_KEY_FILE` | generated per run | RSA key signing AuthService certificates and decrypting passwords |
| `REOPENEDSPY_WEB_PEER_KEY_FILE` | generated per run | Peer key pair given to clients in certificates |
| `REOPENEDSPY_WEB_AUTH_TOKEN_EXPIRY` | `1h` | `LoginPs3Cert` token lifetime |
| `REOPENEDSPY_WEB_PS3_PROFILE_ID` | 0 (refuse) | Profile `LoginPs3Cert` signs in |
| `REOPENEDSPY_WEB_SAKE_MAX_FILE` | 16 MiB | SAKE upload limit |
| `REOPENEDSPY_WEB_GSA_PRODUCT_ID`, `REOPENEDSPY_WEB_GSA_STATIC_DIR` | 60, unset | GameSpy Arcade product and download files |
| `REOPENEDSPY_BF2142_STATS`, `REOPENEDSPY_BF2142_STATS_POLL` | `true`, `30s` | BF2142 stats site and snapshot processing |
| `REOPENEDSPY_BHD_NEWS` | `true` | Black Hawk Down ANNOUNCEMENTS, from messages stored with `reopenedspy-news` (a built-in welcome when a game has none; [announcements.md](games/blkhwkdnps2/announcements.md)) |
| `REOPENEDSPY_BHD_STATS` | `true` | Black Hawk Down leaderboards, rank slots and snapshot processing ([leaderboards.md](games/blkhwkdnps2/leaderboards.md)) |
| `REOPENEDSPY_MKA_STATS` | `true` | Mortal Kombat: Armageddon match stats and its stats site (rankings, player stats, news from `reopenedspy-news`); `false` serves OpenSpy's stub pages ([mkarmps2](games/mkarmps2/README.md)) |
| `REOPENEDSPY_MKA_PROOFS` | `true` | Count a Mortal Kombat: Armageddon report only when its `aut_0` proves its sender (needs `REOPENEDSPY_PASSWORD_KEY_FILE`; [proofs](games/mkarmps2/README.md#proofs)) |
| `REOPENEDSPY_MKD_STATS` | `true` | Mortal Kombat: Deception match stats and its stats site; `false` serves OpenSpy's stub pages ([mkdeceptionps2](games/mkdeceptionps2/README.md)) |
| `REOPENEDSPY_MKD_PROOFS` | `true` | Count a Mortal Kombat: Deception report only when its `auth_0` proves its sender (needs `REOPENEDSPY_PASSWORD_KEY_FILE`) |
| `REOPENEDSPY_SNAPSTATS_POLL` | `30s` (else `REOPENEDSPY_BHD_STATS_POLL`) | Sweep for gstats snapshots the [stats processor](services/snapstats.md) was not pushed |

Ports are listed in [ports.md](ports.md).

# Unreal Tournament 2004 and 2003

Packages `internal/games/ut2004` and `internal/games/ut2003`. Both games use
the [UT master server](../../services/utmaster.md) rather than GameSpy's
server browser; the catalog rows `ut2004` (837) and `ut2` (634) give the
gamenames their servers are listed under.

## Client mappings

Converted from upstream `openspy-core/docker-support/utmaster.xml`.

| Client name | Game | Mode | Latest build | Extra data |
| --- | --- | --- | --- | --- |
| `UT2K4SERVER` | ut2004 (837) | server | 3369 | 930 packages |
| `UT2K4CLIENT` | ut2004 (837) | client | 3369 | community MOTD, one community entry |
| `CLIENT` | ut2 (634) | client | 2225 | community MOTD |
| `SERVER` | ut2 (634) | server | 2225 | none |

- **Packages.** `internal/games/ut2004/packages.go` is generated from the
  XML's `UT2K4SERVER` package list in file order: GUID, MD5 and version for
  each of 930 entries (1 at version 29, 14 at 38, 915 at 48). They are public
  package identifiers sent to servers whose packages version is older.
- **Community entry.** Upstream lists one: version 1, "QoL Patches", its
  description and URL (an unofficial UT2004 patch set).
- **MOTD.** Upstream read `motd.txt` and `motd-community.txt`, whose shipped
  contents were placeholders. The defaults are `ut2004.DefaultMOTD`,
  `ut2004.DefaultCommunityMOTD` and the `ut2003` equivalents; the service's
  `Options.MOTD` and `Options.CommunityMOTD` replace them for every mapping.
- **Not mapped.** The UT2004 demo (`ut2004d`, 838) and UT2003 demo (`ut2d`,
  636) have no mappings upstream; their client names are unknown.

## Builds

- 3000 and later are treated as UT2004, older as UT2003 (upstream).
- 2226 (upstream's "UT2XMP") sends an extra u32 per heartbeat player and gets
  no flags in server lists.
- A server whose build equals the client mapping's latest build gets the
  "latest version" flag.

## Retail tests

See the [service page](../../services/utmaster.md#retail-tests).

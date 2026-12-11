# Battlefield 2142: FESL

Package `internal/games/bf2142`. Service: [FESL](../../services/fesl.md).

## Settings

| Setting | Value | Source |
| --- | --- | --- |
| Port | TCP 18300, SSL 3.0 | upstream compose `FESL-bf2142` (`18300:30837`) |
| Game ID | 1324, catalog gamename `stella` | the ID upstream's `GameFeatureRepository` and `ObjectInventoryRepository` matched ("stella/bf2142"); `OPENSPY_FESL_GAMEID` had to be 1324 for BF2142's entitlements |
| Domain partition | `eagames` | the `domainId` BF2142 sends in GetObjectInventory, as matched by upstream's backend |
| Subdomain | `bf2142` | same, `subdomainId` |
| Messaging, theater | not set | upstream's compose file set no `OPENSPY_FESL_*` hosts; the caller may configure them |
| Terms of service | caller's file | upstream `docker-support/fesl_tos.txt` was a placeholder |

The catalog also has `bf2142` (ID 1477, the GameSpy gamename BF2142 uses for
QR and server browsing). FESL counts BF2142 personas under `stella`, the game
upstream's FESL used; the stats document lists the two separately.

## Entitlements

Granted to every account (upstream web backend, hard-coded for game 1324):

- Game feature 2590, status 0, no expiration, no message
  (`GameFeatureRepository.cs`).
- Object inventory, when the request names domain `eagames`, subdomain
  `bf2142`, partition `online_content` and object `bf2142_bp1` (the Northern
  Strike booster pack): two items, entitle IDs 114793868 and 245445381,
  edition 0, use count 0, entitled 2008-05-01 08:30:52 UTC
  (`ObjectInventoryRepository.cs`).

More can be granted per account in storage domain `fesl`.

## Login flow

As read from upstream's handlers (BF2142 uses the "basic" commands): Hello;
GetTos or Login (`name`, `password`, or a saved `encryptedInfo`);
GetSubAccounts; LoginSubAccount or AddSubAccount/DisableSubAccount;
GameSpyPreAuth (the ticket goes to GP); GetObjectInventory and
GetEntitlementByBundle. Retail captures have not been checked here.

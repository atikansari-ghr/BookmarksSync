# Network Access Controls

Every HTTP route passes through the network gate, including Floccus synchronization, browser sign-in, the web interface, and health endpoints. The default country policy allows Saudi Arabia (`SA`) and India (`IN`). Unknown locations are denied. If the database is missing or invalid, **every address outside the explicit management CIDRs is denied**, including loopback. Private and local addresses are not exempt automatically. Set up either the database or management CIDRs before starting a new deployment or upgrading.

## Provision the country database

The database is not bundled with BookmarksSync and the server makes no network lookups. Obtain your own MaxMind GeoLite account and accept its [GeoLite EULA](https://www.maxmind.com/en/geolite/eula). On Debian and Proxmox LXC, the repository includes a setup command that installs a checksum-pinned [MaxMind GeoIP Update](https://github.com/maxmind/geoipupdate/releases) binary and schedules verified Country database updates twice weekly:

```sh
sudo scripts/debian/bookmarksync-geoip-setup
```

Setup prompts for the MaxMind Account ID and license key without echoing the key. It stores them in `/etc/bookmarksync/GeoIP.conf`, owned by root with mode `0600`; credentials stay outside BookmarksSync runtime settings and backups. The updater first writes to a staging directory. BookmarksSync validates the MMDB edition and build time, then the helper atomically replaces the live file and restarts the configured service only when the database changed. Failed downloads and invalid files leave the current database in place.

MaxMind requires DNS and HTTPS access to its update service and the redirected database host; see [MaxMind's updater requirements](https://dev.maxmind.com/geoip/updating-databases/). Twice-weekly updates help keep the local copy current. After setup, inspect the schedule and run an update manually with:

```sh
systemctl list-timers bookmarksync-geoip-update.timer
sudo systemctl start bookmarksync-geoip-update.service
journalctl -u bookmarksync-geoip-update.service --since today
```

Validate a local database explicitly with `bookmarksync network validate-geo --file /path/to/GeoLite2-Country.mmdb`. The setup script supports Debian amd64 and arm64.

For Docker, use a validated MMDB through `BOOKMARKSYNC_GEOIP_DB`; the application mounts its database directory read-only. See [Docker operations](docker-operations.md) for the opt-in updater profile, protected MaxMind secret, scheduling and manual refresh commands. MaxMind credentials are never mounted in the application container.

This product includes GeoLite Data created by MaxMind, available from https://www.maxmind.com. The Country code is used only to apply the configured access policy; BookmarksSync does not expose visitor locations in its UI or API.

The server validates the database type and logs its build date. With `BOOKMARKSYNC_GEOIP_DB` configured, request-time lookups check for file changes at most once every 30 seconds. A missing or invalid database at startup keeps country lookups unavailable until a valid file appears; management CIDRs remain the recovery path. A valid atomic replacement refreshes the reader without a restart. A missing or invalid replacement preserves the last valid reader. The Debian updater also restarts its configured service after publishing a changed database. When managing a database manually, stage and validate it first, then atomically replace the file in the mounted directory.

If the database is missing or invalid, health checks and all other traffic are denied outside configured management CIDRs. Keep a local management path or configured management network available.

## Reverse proxies

Set `BOOKMARKSYNC_TRUSTED_PROXIES` to comma-separated CIDR ranges for the actual proxy peers (for example `127.0.0.1/32` or `192.168.10.0/24`). Only these peers may supply the visitor address, and only through `X-Forwarded-For`. The proxy chain must append its connecting peer at each hop. Configure every proxy hop that can connect to BookmarksSync. Missing or malformed chains from a trusted proxy are denied.

`Forwarded`, `X-Real-IP`, and `CF-Connecting-IP` are ignored. Ensure the final proxy sets or appends a valid XFF chain and prevent direct access around it. Do not trust whole LAN ranges unless every host in that range is a controlled proxy.

The same rules apply behind Nginx Proxy Manager, Pangolin, and Cloudflare Tunnel: identify the TCP peer that actually connects to BookmarksSync and verify that its XFF chain includes each proxy hop. A Cloudflare `CF-Connecting-IP` header alone is not used.

## Management networks and country rules

`BOOKMARKSYNC_MANAGEMENT_CIDRS` is an optional comma-separated list of explicit CIDR ranges that bypass country lookup. It is empty by default. This is for carefully controlled private administration paths; the server does not automatically exempt private, loopback, or link-local addresses. Behind a proxy, the CIDR must match the resolved client address, not the proxy's socket address.

Administrators manage client access under **Administration → Security & Access: countries and networks**. The policy is stored in SQLite as numbered revisions and covers:

- **Country filtering on/off.** Off skips country rules only; IP block rules, sign-in and rate limits still apply.
- **Allow or block list** of ISO country codes (default: allow `SA`, `IN`).
- **Unknown locations** (deny by default). This also applies when the database is missing or invalid, so with *allow* a missing database lets every address pass the country check.
- **Temporary country allowances** with start, end and reason. Start is inclusive and end is exclusive. Times are entered and shown in the policy's time zone (default `Asia/Riyadh`) and stored in UTC. They expire on their own.
- **IP/CIDR rules** with description and optional expiry. *Block* refuses an address or range on every route. *Trust* skips the country check for a range you control. Private addresses are never trusted automatically.

For each request the server resolves the client through trusted proxies (above), then applies, in order: (1) administrator block rules; (2) automatic failed-sign-in blocks; (3) `BOOKMARKSYNC_MANAGEMENT_CIDRS` and trust rules bypass country rules; (4) country filtering off allows; (5) unknown or unavailable location follows the unknown-location setting; (6) an active temporary allowance allows; (7) the allow/block list. Blocks always win over trust and allowances.

The page shows your resolved address, whether it came through a trusted proxy, your current decision, the database edition and build date, and the number of trusted proxies and management networks from the environment (read-only; ranges are never shown). Use **Preview** to see your own result and an optional test address under the proposed rules.

**Safe apply.** Applying a change makes it effective immediately as a *pending* revision. Within 120 seconds you must press **Keep this change** from a connection the new rules allow; otherwise it is rolled back automatically. Rollback is decided by the stored deadline, so it also happens if the server restarts. Only one change can wait at a time, and a change based on an older revision is refused, so two administrators cannot overwrite each other. A change that would block your own connection requires an explicit acknowledgement. **Undo last change** re-applies the previously confirmed policy as a new pending revision; history is never rewritten. Applies, confirmations, cancellations, undos and rollbacks are written to the security audit log (no addresses or rule contents beyond the acting client's IP).

On upgrade the first revision is created from the earlier country mode/list, so effective access does not change. Environment settings (`BOOKMARKSYNC_TRUSTED_PROXIES`, `BOOKMARKSYNC_MANAGEMENT_CIDRS`, `BOOKMARKSYNC_GEOIP_DB`) are never copied into SQLite and cannot be edited in the UI. Management networks remain the host-owned recovery path; they bypass country rules but not administrator block rules.

Recover locally (no network needed):

```sh
bookmarksync network policy --data-dir /var/lib/bookmarksync
bookmarksync network reset-geo --data-dir /var/lib/bookmarksync
```

`policy` prints the confirmed revision and any pending one. `reset-geo` cancels a pending change and confirms the default policy at once: filtering on, allow `IN,SA`, unknown denied, no IP rules or allowances (the display time zone is kept). It records a local system settings activity event and takes effect on the next request while the server is running. With Docker: `docker compose exec -T bookmarksync network reset-geo`.

MaxMind account and license key entry, uploads and scheduled updates from the admin UI are not implemented yet; use the setup script or Docker updater profile described above.

Example service environment:

```ini
BOOKMARKSYNC_GEOIP_DB=/var/lib/bookmarksync-geoip/GeoLite2-Country.mmdb
BOOKMARKSYNC_TRUSTED_PROXIES=127.0.0.1/32,192.168.10.20/32
BOOKMARKSYNC_MANAGEMENT_CIDRS=192.168.10.0/24
```

Debian/LXC provisioning and scheduled updates are automated by the setup script. Final live MaxMind and public proxy/country acceptance require operator credentials and a public route.

## Failed sign-in blocking

After 20 failed sign-ins from one client address within 60 minutes, that address is refused on every route (web UI, Floccus sync, API and health checks) for 60 minutes. Administrators can change the threshold, window and block length on the **Sign-in protection** card of the Administration page (or through `/api/v1/admin/security/settings`). The same card lists active blocks with an **Unblock** button, shows ended blocks on request, and adds manual blocks for one IPv4 address or one IPv6 `/64`. You cannot block the address you are signed in from. Counted failures are wrong website passwords, failed recent-authentication prompts, wrong second-factor or recovery codes, and app credentials that do not verify. A cancelled passkey prompt, a refused country and a request without credentials are not counted. The existing per-account and per-address sign-in limits still apply.

- The address is the resolved client IP described under **Reverse proxies**. IPv6 clients are grouped by `/64`. If your reverse proxy is not listed in `BOOKMARKSYNC_TRUSTED_PROXIES`, every visitor appears to come from the proxy and one person guessing passwords can block everyone. Configure trusted proxies before you rely on this feature.
- Loopback clients (`127.0.0.0/8`, `::1`) are counted and audited but never blocked automatically, so the container health check and a local proxy stay reachable.
- Blocks are tied to addresses, not accounts. Guessing someone's username from elsewhere cannot lock that person out of their own network.
- Blocks apply even to `BOOKMARKSYNC_MANAGEMENT_CIDRS`: those networks skip country checks, not abuse protection.
- Blocks are stored in SQLite and survive restarts. Failure counts are kept in memory and start again from zero after a restart.

List and lift blocks locally (a running server picks up the change within 15 seconds):

```sh
bookmarksync network blocks --data-dir /var/lib/bookmarksync
bookmarksync network unblock --id 3 --data-dir /var/lib/bookmarksync
bookmarksync network unblock --all --data-dir /var/lib/bookmarksync
```

## Security audit and traffic analytics

Sign-ins, blocks, unblocks and protection setting changes are written to a security audit log. Administrators read it, filtered by event or outcome, on the **Activity & traffic** card of the Administration page, or at `/api/v1/admin/security/audit`. Each entry holds only an event code, outcome, sign-in method, user and target IDs, the client IP and its country. Usernames typed at sign-in, passwords, request paths and bookmark data are never stored. Entries are kept for 365 days by default. Setting retention to `0` keeps them forever. Cleanup runs hourly in small batches.

Traffic analytics at `/api/v1/admin/security/traffic` count requests per hour by route category (ui, auth, api, admin, sync, health, other), status class, country and access decision (allowed, refused by country rules, refused by a block). Raw paths, query strings and user identifiers are not recorded. Counts are kept for 90 days by default and can be switched off. The response also reports the recorder's own counters and last flush time, so you can see what analytics cost. The **Activity & traffic** card shows these totals for the last 24 hours to 90 days, with requests per hour, sign-in results by method, and the retention and on/off settings. Changing any security setting asks for your password again if your last sign-in was not recent.

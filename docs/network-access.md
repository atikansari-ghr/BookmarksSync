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

Administrators can change allow/block country rules under **Administration → Country access**. Changes apply to the next request. The page shows whether the database is available, its build date, and the number of configured trusted proxies; it never exposes local paths or proxy CIDRs. Changing rules can block the current session. Recover locally with:

```sh
bookmarksync network reset-geo --data-dir /var/lib/bookmarksync
```

The reset restores `allow` with `IN,SA` and records a local system settings activity event. The process reads policy from SQLite on each request, so the reset takes effect while the server is running.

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

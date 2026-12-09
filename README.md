# BookmarksSync

[![CI](https://github.com/atikansari-ghr/BookmarksSync/actions/workflows/ci.yml/badge.svg)](https://github.com/atikansari-ghr/BookmarksSync/actions/workflows/ci.yml)
![Linux amd64](https://img.shields.io/badge/Linux-amd64-333?logo=linux&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-Compose-2496ED?logo=docker&logoColor=white)
![Go](https://img.shields.io/badge/Go-SQLite-00ADD8?logo=go&logoColor=white)
![Self-hosted](https://img.shields.io/badge/self--hosted-no%20cloud-2E7D32)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

**Your bookmarks, in every browser, on your own server.** BookmarksSync is a small self-hosted
bookmarks server for a family or team. Each person gets a private collection that syncs to Chrome,
Edge, Brave and Firefox through the unmodified **Floccus** extension, and a web app to organize,
tag, search, share and back it all up. One Go binary with SQLite, no cloud service, no
subscription.

![My Bookmarks: folder tree, tag filters and bookmarks in sync order](docs/images/readme/bookmarks.png)
*My Bookmarks: the folder tree, tag filters and bookmarks in the same order your browsers sync them (demo data).*

| | |
|---|---|
| ![Sign-in](docs/images/readme/sign-in.png) *Sign-in with password or passkey* | ![Floccus connections](docs/images/readme/floccus-connections.png) *One Floccus connection per browser* |
| ![Users](docs/images/readme/admin-users.png) *Administration: accounts, roles and usage* | ![Access policy](docs/images/readme/admin-access-policy.png) *Country and network access policy* |
| ![Glass dark](docs/images/readme/style-glass-dark.png) *Glass style, dark* | ![Phone](docs/images/readme/phone-bookmarks.png) *Works on a phone* |

## Install in one line

On a Linux amd64 server, VM or Proxmox LXC (Debian or Ubuntu; enable *nesting* for an LXC), as
**root**:

```bash
bash -c "$(curl -fsSL https://raw.githubusercontent.com/atikansari-ghr/BookmarksSync/main/bookmarksync.sh)"
```

The script installs Docker if it is missing, downloads this repository to `/opt/bookmarksync`,
asks four questions (public address, port, management networks, trusted proxy), writes a private
`.env`, builds the image, creates the first administrator with a random password shown once, and
starts the server. Run the same line again for a menu with **update**, **backup**, **rollback**,
**status**, **health check**, **logs**, **add administrator** and **uninstall**. Each one also works
as a command, for example:

```bash
bash -c "$(curl -fsSL https://raw.githubusercontent.com/atikansari-ghr/BookmarksSync/main/bookmarksync.sh)" -- update
```

More details are in [Install](#install).

## Contents

- [Features](#features) · [Screenshots](#screenshots) · [How it works](#how-it-works)
- [Install](#install) · [First steps](#first-steps) · [Connect Floccus](#connect-floccus)
  · [Update, backup and rollback](#update-backup-and-rollback)
- [Security and privacy](#security-and-privacy) · [Run from source](#run-from-source)
  · [Development and testing](#development-and-testing) · [Documentation](#documentation)
- [Status and limitations](#status-and-limitations) · [License](#license)

## Features

**Bookmarks**
- Folders of any depth, ordered exactly as your browsers keep them, with drag and drop, move,
  rename, bulk actions, search and a tag filter bar.
- **Favorites** across all folders, **Duplicates** review, **Trash** with restore (30 days), and
  public-only **link checks** that find dead links without ever touching internal addresses.
- **Import and export** Netscape HTML (every browser's export format) and XBEL.
- **Sharing**: share a folder with another account as view-only or editable. Shared folders appear
  under *Shared with me* and can have their own Floccus connection.
- **Tags manager**: rename, merge, remove and bulk-assign tags with a preview before anything changes.
- **Keyword shortcuts**: type `mail` to open a bookmark, or `wiki networking` to search a site
  through a `{query}` template. Personal to each account.
- Optional **site icons**, fetched by the server itself into a disposable cache. Internal addresses
  always show a letter badge instead.

**Browser sync**
- Speaks the **Nextcloud Bookmarks** API that the stock **Floccus** extension uses, so no custom
  extension is needed. Verified with Floccus 5.13.0 in Chrome, Edge, Brave and Firefox.
- One **connection per browser**, each with its own app password, read-write or read-only, for
  your whole collection or one shared folder. Revoke one browser without touching the others.
- **Login Flow v2**: Floccus can also sign in through the website and get its app password after an
  explicit consent screen.

**Accounts and sign-in**
- Multi-user with **administrators** and **users**. Accounts are created by an administrator,
  either with an **invitation link**, a **temporary password** that must be changed on first
  sign-in, or a password you set.
- **Passkeys** (fingerprint, face or device PIN) right on the sign-in card, a password tab, optional
  **TOTP** with recovery codes, and optional **Google** or **Authentik** sign-in with explicit
  account linking.
- **Remembered accounts** on a trusted browser show a picker with name and photo.
- Profile photos with round crop and zoom, a header **profile menu** (My profile, Appearance, Help,
  Sign out), active **sessions** you can revoke, and personal **API tokens** with scopes.

**Security**
- **Country and network access policy** for every route, including Floccus and health checks:
  allow or block countries, trusted and blocked IP ranges, temporary travel allowances and a
  confirmation step that protects you from locking yourself out. Country lookups use a local
  MaxMind GeoLite2 database that the server can download and update weekly by itself.
- **Connections view** for administrators: who reached the server recently, which address was
  judged (after trusted proxies), and why each request was allowed or refused.
- **Sign-in protection**: repeated failed sign-ins block the address for a while, with manual
  blocks and unblocks.
- **Security audit log** and privacy-safe **traffic totals**, with CSV exports. Bookmark titles,
  addresses, tags and search terms never appear in Administration.
- CSRF and exact-origin checks, recent re-authentication for sensitive changes, Argon2id password
  hashes, and server-side sessions (12 h idle, 30 days absolute).

**Alerts**
- In-app **alert inbox** with a bell in the header, plus optional **email (SMTP)** and **Telegram**
  delivery to verified personal addresses.
- Administrators choose which alert types exist and their defaults; each person chooses channels
  per type. Covers account-security changes, sharing, failed sign-ins, backups, country database
  and policy changes.

**Interface**
- Two workspaces behind one sign-in: **My Bookmarks** and, for administrators, **Administration**
  (overview, users, security and access, activity and traffic, notifications, backups, updates,
  settings).
- Three styles, **Clean**, **Glass** and **Hybrid**, each in light or dark, with accent colors, per
  account. Administrators set the defaults and can customize the sign-in page.
- A configurable **dashboard**, a responsive layout for phones, and **Help & Guides** bundled into
  the server (works offline) with *Learn more* and *Show me how* walkthroughs on every screen.

**Operations**
- One static Go binary with embedded SQLite (WAL, `synchronous=FULL`) and the React UI built in.
- Docker container that runs as a non-root user with a read-only root filesystem and all
  capabilities dropped.
- **Backups**: compressed full-system archives with weekly and monthly schedules, local, NFS or
  rclone destinations, retention, optional per-destination encryption and verification.
- **Update and rollback** from the installer: every update first makes a verified backup and a
  rollback record, and a failed start brings the previous version and its data back by itself.

## Screenshots

All pictures show the real application with synthetic demo data only: the demo administrator
**Atik Ansari** (initials MAA), fictional accounts, and bookmarks on reserved `example.*` domains.
They are regenerated by [`tests/browser/readme-screenshots.mjs`](tests/browser/readme-screenshots.mjs)
at 1280 × 800 and 390 × 844. A larger gallery of every state and style is in
[docs/screenshots](docs/screenshots/README.md).

### My Bookmarks

| | |
|---|---|
| ![Dashboard](docs/images/readme/dashboard.png) *Dashboard with configurable widgets* | ![Favorites](docs/images/readme/favorites.png) *Favorites across folders* |
| ![Shared with me](docs/images/readme/shared-with-me.png) *A folder another account shared, view-only* | ![Tags](docs/images/readme/tags.png) *Tags manager: rename, merge, remove* |
| ![Shortcuts](docs/images/readme/shortcuts.png) *Keyword shortcuts for bookmarks and site searches* | ![Alerts](docs/images/readme/alerts.png) *Alert inbox* |
| ![Floccus connections](docs/images/readme/floccus-connections.png) *Floccus connections per browser* | ![Help](docs/images/readme/help.png) *Help & Guides, built in* |

### Account and appearance

| | |
|---|---|
| ![Profile](docs/images/readme/account-profile.png) *Profile summary, passkeys and authenticator app* | ![Appearance](docs/images/readme/account-appearance.png) *Style, accent and light or dark* |
| ![Profile menu](docs/images/readme/profile-menu.png) *Header profile menu* | ![Sign-in](docs/images/readme/sign-in.png) *Sign-in card: Password or Passkey* |
| ![Clean dark](docs/images/readme/style-clean-dark.png) *Clean style, dark* | ![Hybrid dark](docs/images/readme/style-hybrid-dark.png) *Hybrid style, dark* |

### Administration

| | |
|---|---|
| ![Overview](docs/images/readme/admin-overview.png) *Server health, accounts, backups, security* | ![Users](docs/images/readme/admin-users.png) *Users: roles, state, usage, temporary passwords* |
| ![Access policy](docs/images/readme/admin-access-policy.png) *Security & Access: countries and networks* | ![Connections](docs/images/readme/admin-connections.png) *Connections: who was allowed or refused, and why* |
| ![Country database](docs/images/readme/admin-country-database.png) *Country database managed by the server* | ![Sign-in protection](docs/images/readme/admin-sign-in-protection.png) *Sign-in protection and address blocks* |
| ![Activity](docs/images/readme/admin-activity.png) *Security audit log and traffic* | ![Notifications](docs/images/readme/admin-notifications.png) *Email and Telegram delivery* |
| ![Backups](docs/images/readme/admin-backups.png) *Backup schedules and destinations* | ![Phone dashboard](docs/images/readme/phone-dashboard.png) *Dashboard on a phone* |

## How it works

```
 Chrome / Edge / Brave / Firefox            Any browser
   └─ Floccus (Nextcloud Bookmarks)           └─ Web app (React, embedded)
              │  HTTP Basic, per-device app password      │  session cookie + CSRF
              ▼                                           ▼
   ┌──────────────── HTTPS reverse proxy (Caddy, NPM, Traefik, Pangolin…) ───────────────┐
   └──────────────────────────────────────┬──────────────────────────────────────────────┘
                                          ▼
          bookmarksync serve  (Go, one binary, port 8080 in Docker)
          ├─ access gate: trusted proxies → country / IP policy → sign-in protection
          ├─ /index.php/apps/bookmarks/…   Floccus adapter
          ├─ /api/v1/…                     web app and token API (api/openapi.yaml)
          └─ SQLite in /var/lib/bookmarksync (Docker volume) + instance.key + backups
```

Every account's bookmarks live in one SQLite database with real folder placements, so the order
you see is the order Floccus syncs. Tags and keyword shortcuts are web-only: Floccus does not sync
them to browsers.

## Install

### Requirements

- Linux **amd64** (x86_64): Debian 12/13 or Ubuntu are installed automatically; any other
  distribution works if Docker Engine with the Compose plugin is already installed.
- 1 CPU, 512 MB RAM and 2 GB disk are plenty for a family. Root access.
- For browser sign-in from other devices: a domain name and an **HTTPS reverse proxy**. Browsers
  only allow passkeys and secure cookies on HTTPS, so plain `http://` is accepted only for
  `localhost`. Floccus sync works without it.

### What the installer does

| Step | Details |
|---|---|
| Docker | Installs Docker Engine and the Compose plugin from `download.docker.com` when missing (asks first). |
| Source | Clones this repository to `/opt/bookmarksync` (`--dir` to change) and checks out `main` (`--ref` for a branch, tag or commit). |
| Settings | Writes `/opt/bookmarksync/.env` (root only, mode 600): public address, bind address and port, management networks, trusted proxies, and the server-managed country database. Existing settings are always kept. |
| Image | Builds `bookmarksync:local` from the checked-out commit with its version and commit embedded. |
| Administrator | Creates the first administrator with a random 20-character password, printed once and never written to disk or to the log. |
| Start | Starts the container, waits for its health check, and prints the address, the reverse-proxy target and the Floccus server URL. |
| Backups | Creates `/srv/bookmarksync-backups` (`--backup-dir` to change), owned by the container user. |

Running it again is safe: it notices the existing installation and offers an update instead.

### Unattended install

```bash
curl -fsSL https://raw.githubusercontent.com/atikansari-ghr/BookmarksSync/main/bookmarksync.sh -o bookmarksync.sh
BMS_PUBLIC_URL=https://bookmarks.example.com BMS_PORT=8080 \
BMS_TRUSTED_PROXIES=192.0.2.10/32 BMS_ADMIN_USER=admin \
  bash bookmarksync.sh install --yes
```

Other variables: `BMS_BIND`, `BMS_MANAGEMENT_CIDRS`, `BMS_ADMIN_PASSWORD`, `BMS_KEEP_BACKUPS`
(default 10) and `BMS_KEEP_IMAGES` (default 3). `bash bookmarksync.sh help` lists everything.

### Reverse proxy

Point your proxy at `http://<server-ip>:8080` and use the public address you gave the installer.
If the proxy runs on another machine (for example a Pangolin/Newt or Nginx Proxy Manager host),
enter its address as a **trusted proxy**, so the server uses the real client address from
`X-Forwarded-For` for the country policy, sign-in protection and logs. Caddy example:

```caddyfile
bookmarks.example.com {
    reverse_proxy 192.0.2.20:8080
}
```

## First steps

1. **Sign in** at your public address with the administrator name and the one-time password.
   Change the password and add a **passkey** under *Account > Security*.
2. **Country database**: under *Administration > Security & Access > Country database*, enter a
   free [MaxMind GeoLite2](https://www.maxmind.com/en/geolite2/signup) account ID and licence key and
   press *Update now*. Until a database is loaded, only the **management networks** from `.env`
   (loopback and private LAN ranges by default) can reach the server.
3. **Access policy**: under *Access policy*, choose the countries that may connect. The default
   allows Saudi Arabia and India and denies unknown locations, so adjust it to your countries before
   you open the server to the Internet. Changes that would lock you out need a confirmation.
4. **Users**: under *Administration > Users*, add people with an invitation link, a temporary
   password or a password you choose.
5. **Notifications** (optional): add SMTP and Telegram settings under *Administration >
   Notifications*; each person then verifies their own address under *Notifications*.
6. **Backups**: add a destination and a schedule under *Administration > Backups & Recovery*.

## Connect Floccus

1. In the web app, open **Connections**, name the connection after the browser, choose *Your
   bookmarks* (or a shared folder) and *Read and write*, and press **Create connection**.
2. Install **Floccus** from your browser's extension store, add a profile of type **Nextcloud
   Bookmarks**, and enter the **Server URL**, **Username** and **App password** exactly as shown.
   The app password is shown only once.
3. Leave the Floccus **server folder empty** (not `/`) to sync your whole collection, choose the
   browser folder, and run the first sync.
4. For a second browser, export its bookmarks as a backup and use *Overwrite browser with server*
   once, so it downloads the server's tree instead of merging a second copy.

The full guide, including the E043/E049 failsafe errors, is in
[docs/guides/user/floccus.md](docs/guides/user/floccus.md).

## Update, backup and rollback

Run the one-line command again, or use the copy in the installation directory:

```bash
bash /opt/bookmarksync/bookmarksync.sh update      # latest main
bash /opt/bookmarksync/bookmarksync.sh backup      # verified backup now
bash /opt/bookmarksync/bookmarksync.sh rollback    # back to before the last update
bash /opt/bookmarksync/bookmarksync.sh status      # version, address, backups
bash /opt/bookmarksync/bookmarksync.sh doctor      # health checks
bash /opt/bookmarksync/bookmarksync.sh add-admin NAME
```

An **update**:

1. stops the app briefly and writes a verified backup to `/srv/bookmarksync-backups`, plus a
   rollback record that pairs the backup with the exact image that was running;
2. keeps that image as `bookmarksync:rollback-<commit>`;
3. builds the new version and starts it;
4. if it does not pass its health check, restores the backup with the previous image and the
   previous source, and reports the failed update. The failed data is kept inside the volume
   (`.bookmarksync-failed-*`) for inspection.

Older backups beyond the newest 10 and rollback images beyond the newest 3 are removed after a
successful update. Copy backups to another disk or machine as well: the server can also write
scheduled backups to NFS or any rclone remote from *Administration > Backups & Recovery*.
A **rollback** restores the data saved before the last update, so changes made since then are lost
(a backup of the current state is made first). Lower-level Docker tools are in
[docs/docker-operations.md](docs/docker-operations.md), backups and restores in
[docs/backup-restore.md](docs/backup-restore.md).

Without Docker, a Debian/LXC systemd package flow is available in
[docs/distribution.md](docs/distribution.md).

## Security and privacy

- Every request passes the access gate first: trusted proxies are resolved, then the country and
  IP policy, then sign-in protection. Without a country database only management networks pass.
- Floccus uses per-device app passwords (256-bit, only a hash is stored); your sign-in password
  never works for sync. Personal API tokens have explicit scopes.
- Administrators manage accounts but cannot read other people's bookmarks. Administration shows
  sanitized activity and totals only.
- The container runs as UID 65532 with a read-only root filesystem, no capabilities and no Docker
  socket. `.env` and backups are readable by root only.
- `instance.key` in the data volume encrypts TOTP seeds and is part of every backup. Keep backups
  private.
- Please report security problems privately to the maintainer (GitHub security advisories on
  this repository) rather than in a public issue.

## Run from source

Go (the version in `go.mod`) is all you need; the built web UI is committed under
`internal/webui/static`.

```sh
echo "a long admin password" | go run ./cmd/bookmarksync user create --username admin --password-stdin --admin --data-dir ./data
BOOKMARKSYNC_MANAGEMENT_CIDRS=127.0.0.0/8,::1/128 \
  go run ./cmd/bookmarksync serve --listen 127.0.0.1:8080 --data-dir ./data --public-url http://localhost:8080
```

- Without `--public-url` only the health endpoints and the Floccus API are served.
- Health: `GET /healthz`, `GET /readyz`, `GET /api/v1/version`.
- Google and Authentik sign-in are configured with environment variables; see
  [docs/authentication.md](docs/authentication.md).
- Migrations run automatically at startup in a transaction. Back up the data directory before
  upgrading.

## Development and testing

```sh
gofmt -l cmd internal       # should print nothing
go vet ./...
go test ./...
(cd web && npm ci && npm run typecheck && npm test && npm run build)   # must leave internal/webui/static unchanged
(cd tests/browser && npm ci && npm test && npm run ui)                 # real-Chromium smoke
```

Screenshots: `node tests/browser/readme-screenshots.mjs` (README) and
`node tests/browser/screenshots.mjs` (gallery and guides), then
`python3 -I scripts/optimize_screenshots.py` and `python3 -I scripts/privacy_check.py`. See
[tests/browser/README.md](tests/browser/README.md).

Code layout: `cmd/bookmarksync` (CLI), `internal/` (config, database, identity, auth, api,
bookmarks, floccus, backup, network, security, server), `web/` (React UI source),
`docs/guides` (bundled help), `scripts/docker` and `scripts/debian` (operations).

## Documentation

| Topic | Document |
|---|---|
| User and administrator guides (also built into the app) | [docs/guides](docs/guides/README.md) |
| Floccus compatibility and tested flows | [docs/floccus-compatibility.md](docs/floccus-compatibility.md) |
| Sign-in, passkeys, TOTP, recovery, tokens | [docs/authentication.md](docs/authentication.md) |
| Country and network access, trusted proxies | [docs/network-access.md](docs/network-access.md) |
| Notifications (SMTP, Telegram) | [docs/notifications.md](docs/notifications.md) |
| Backups and restore | [docs/backup-restore.md](docs/backup-restore.md) |
| Docker operations | [docs/docker-operations.md](docs/docker-operations.md) |
| Debian/LXC packages and releases | [docs/distribution.md](docs/distribution.md) |
| API contract | [api/openapi.yaml](api/openapi.yaml) |
| Acceptance evidence and review | [docs/ACCEPTANCE_EVIDENCE.md](docs/ACCEPTANCE_EVIDENCE.md), [IMPLEMENTATION_REVIEW.md](IMPLEMENTATION_REVIEW.md) |
| Starting a new development session | [PROJECT_HANDOFF.md](PROJECT_HANDOFF.md) |

## Status and limitations

- Floccus compatibility is verified for the sync flows in the compatibility guide (two repeated
  real-browser matrices with Floccus 5.13.0); other flows are listed there as untested.
- Passkeys and provider sign-in were tested in Chromium with a virtual authenticator and a local
  fake OpenID provider; physical passkeys remain an operator check.
- Real MaxMind credentials, SMTP and Telegram delivery need your own accounts.
- Linux amd64 only. The server speaks plain HTTP and is meant to sit behind a TLS proxy.
- The CLI has no password-reset command: use another administrator, or create one with
  `bookmarksync.sh add-admin` and reset the account in *Administration > Users*.

## License

MIT. Copyright (c) 2026 Atik Ansari.

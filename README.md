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

## Quick install

There are two ways to run BookmarksSync. [Install](#install) covers both in full.

**1. Debian LXC, VM or server: one command.** On a fresh **Debian 12 or 13** (amd64), as **root**:

```bash
bash -c "$(curl -fsSL https://raw.githubusercontent.com/atikansari-ghr/BookmarksSync/main/bookmarksync.sh)"
```

It installs the newest published build as a systemd service, with no Docker needed. Run the same
line again for **update**, **backup**, **status**, **repair**, **logs** and **uninstall**.

**2. Docker**: on any Linux amd64 host with Docker. Follow the seven steps in
[Install with Docker](#option-2-install-with-docker-step-by-step).

## Contents

- [Features](#features) · [Screenshots](#screenshots) · [How it works](#how-it-works)
- Install: [Debian LXC (one command)](#option-1-debian-lxc-one-command)
  · [Docker (step by step)](#option-2-install-with-docker-step-by-step) · [Reverse proxy](#reverse-proxy)
- [First steps](#first-steps) · [Connect Floccus](#connect-floccus)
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
- **Backups**: compressed full-system archives with weekly and monthly schedules, local folder,
  SMB / Windows share, NFS share (mounted from the web interface through an optional host helper)
  or rclone destinations, retention, optional per-destination encryption and verification.
- **One-command install on a Debian LXC** with checksum- and provenance-verified builds, or a
  step-by-step **Docker** install. Every update first makes a verified backup, and a failed start
  brings the previous version and its data back by itself.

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

| | Option 1: Debian LXC (one command) | Option 2: Docker (step by step) |
|---|---|---|
| Runs as | systemd service `bookmarksync` | Docker Compose container |
| Program | Newest published build, checksum and provenance verified | Built from this repository on your server |
| Host | Debian 12/13 amd64 LXC, VM or server | Any Linux amd64 with Docker Engine + Compose |
| Data | `/var/lib/bookmarksync` | Docker volume `bookmarksync_bookmarksync-data` |
| Settings | `/etc/bookmarksync/bookmarksync.env` | `/opt/bookmarksync/.env` |
| Updates | Same one-line command, or *Administration > Updates* | `scripts/docker/install.sh update`, or the manual steps |

Both need an **HTTPS reverse proxy** and a domain name for browser sign-in. Browsers only allow
passkeys and secure cookies on HTTPS, so plain `http://` works only for `localhost`. 1 CPU,
512 MB RAM and 2 GB disk are enough for a family.

### Option 1: Debian LXC (one command)

**1. Create the container** (Proxmox example): a Debian 12 or 13 template, unprivileged, 1 core,
512 MB RAM, 4 GB disk, a static IP on your LAN. Docker is not needed, so *nesting* can stay off.
Then open its console (`pct enter <id>`) as root.

**2. Run the installer:**

```bash
bash -c "$(curl -fsSL https://raw.githubusercontent.com/atikansari-ghr/BookmarksSync/main/bookmarksync.sh)"
```

Choose **1) Install** and answer:

| Question | Example | Notes |
|---|---|---|
| Public HTTPS address | `https://bookmarks.example.com` | The exact address your reverse proxy serves |
| Listen address and port | `0.0.0.0:8080` | Where the reverse proxy connects |
| Management networks | `10.0.0.0/8,172.16.0.0/12,192.168.0.0/16` | Allowed in before a country database exists; include your LAN and proxy |
| Administrator username and password | `admin` / at least 12 characters | The first account; others are created in the web app |

The installer:

1. installs `curl`, `python3` and the GitHub CLI;
2. downloads the newest `build-<commit>` release and checks its SHA-256 checksum, its build
   information and its GitHub build attestation (signed by this repository's CI on `main`; no
   GitHub login needed);
3. creates the `bookmarksync` system user, `/var/lib/bookmarksync` and the private settings file,
   and installs the hardened `bookmarksync.service`;
4. creates your administrator, starts the service, checks `/readyz`, and turns on the
   web-managed country database;
5. prints the address, the reverse-proxy target (`http://<container-ip>:8080`) and the Floccus
   server URL.

**3. Day to day:** run the same command again and pick from the menu, or add the command after `--`:

```bash
bash -c "$(curl -fsSL https://raw.githubusercontent.com/atikansari-ghr/BookmarksSync/main/bookmarksync.sh)" -- update
```

| Command | What it does |
|---|---|
| `update` | Makes a full backup and a rollback snapshot, installs the newest verified build, and restores the previous build and data if the new one does not start |
| `backup` | Writes a verified backup ZIP to `/var/backups/bookmarksync` |
| `status` | Version, service state and local readiness |
| `repair` | Reinstalls the current build and service files; data is kept |
| `logs` | The last 200 lines from `journalctl -u bookmarksync` |
| `uninstall` | Removes the service and program; data, settings and backups are kept |

Administrators can also approve updates in **Administration > Updates**: a root-owned queue
worker runs the same verified upgrade. More details are in [docs/distribution.md](docs/distribution.md)
and [docs/debian-maintenance.md](docs/debian-maintenance.md).

### Option 2: Install with Docker (step by step)

Run these commands as root on a Linux amd64 host.

**Step 1: Install Docker Engine and the Compose plugin.** On Debian (for Ubuntu, replace `debian`
with `ubuntu` in both URLs), following [Docker's guide](https://docs.docker.com/engine/install/):

```bash
apt-get update && apt-get install -y ca-certificates curl git
install -m 0755 -d /etc/apt/keyrings
curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc
echo "deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian $(. /etc/os-release && echo "$VERSION_CODENAME") stable" \
  > /etc/apt/sources.list.d/docker.list
apt-get update && apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
docker compose version
```

In a Proxmox LXC, turn on **nesting** (and **keyctl** for unprivileged containers) first.

**Step 2: Get the source.**

```bash
git clone https://github.com/atikansari-ghr/BookmarksSync.git /opt/bookmarksync
cd /opt/bookmarksync
```

**Step 3: Create the settings file.** Replace the address, and add your proxy if it runs on
another machine:

```bash
install -m 600 /dev/null .env
cat > .env <<'EOF'
COMPOSE_PROJECT_NAME=bookmarksync
BOOKMARKSYNC_PUBLIC_URL=https://bookmarks.example.com
BOOKMARKSYNC_HTTP_BIND=0.0.0.0
BOOKMARKSYNC_HTTP_PORT=8080
# Allowed in before a country database exists. Keep 127.0.0.1/32 for the health check.
BOOKMARKSYNC_MANAGEMENT_CIDRS=127.0.0.1/32,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16
# Reverse proxy on another machine, for example 192.0.2.10/32 (empty if none).
BOOKMARKSYNC_TRUSTED_PROXIES=
# Let administrators manage the MaxMind country database in the web interface.
BOOKMARKSYNC_GEOIP_UPDATES=app
BOOKMARKSYNC_GEOIP_DB=/var/lib/bookmarksync/geoip/GeoLite2-Country.mmdb
EOF
mkdir -p geoip
```

**Step 4: Build the image.** This takes a few minutes the first time:

```bash
export BOOKMARKSYNC_COMMIT=$(git rev-parse HEAD)
export BOOKMARKSYNC_VERSION=0.0.0-${BOOKMARKSYNC_COMMIT:0:12}
docker compose build bookmarksync
```

**Step 5: Create the first administrator.** You type the password; it is read from standard input
and never shown:

```bash
read -rsp 'Admin password (12+ characters): ' PW; echo
printf '%s\n' "$PW" | docker compose run --rm --no-deps -T bookmarksync \
  user create --username admin --admin --password-stdin --data-dir /var/lib/bookmarksync
unset PW
```

**Step 6: Start and check.**

```bash
docker compose up -d --no-build bookmarksync
docker compose ps                     # STATUS shows (healthy) after about 15 seconds
docker compose exec -T bookmarksync /usr/local/bin/bookmarksync healthcheck && echo ready
```

**Step 7: Back up, update and roll back.** Create a backup folder that the container user can write:

```bash
install -d -o 65532 -g 65532 -m 700 /srv/bookmarksync-backups
bash scripts/docker/maintain.sh backup /srv/bookmarksync-backups     # verified backup now
```

To update by hand: make a backup, then fetch, build and restart:

```bash
bash scripts/docker/maintain.sh backup /srv/bookmarksync-backups
git pull
export BOOKMARKSYNC_COMMIT=$(git rev-parse HEAD) BOOKMARKSYNC_VERSION=0.0.0-$(git rev-parse --short=12 HEAD)
docker compose build bookmarksync && docker compose up -d --no-build bookmarksync
```

Or let the helper do it. It keeps the old image, writes a rollback record, and restores the
previous version and data if the new one fails its health check:

```bash
bash scripts/docker/install.sh update      # also: backup, rollback, status, doctor, logs, add-admin
```

`scripts/docker/install.sh` can also perform steps 1 to 6 for you on a new host (`bash
scripts/docker/install.sh install`). It prints a random administrator password once. Lower-level
Docker tools (restore to a new folder, published images, the optional GeoLite updater container)
are in [docs/docker-operations.md](docs/docker-operations.md), and backups in
[docs/backup-restore.md](docs/backup-restore.md).

### Reverse proxy

Point your proxy at `http://<server-ip>:8080` for the public address you configured. If the
proxy runs on another machine (for example a Pangolin/Newt or Nginx Proxy Manager host), add its
address to the **trusted proxies** (`BOOKMARKSYNC_TRUSTED_PROXIES` in the settings file). The
server then uses the real client address from `X-Forwarded-For` for the country policy, sign-in
protection and logs. Caddy example:

```caddyfile
bookmarks.example.com {
    reverse_proxy 192.0.2.20:8080
}
```

After changing the settings file, restart: `systemctl restart bookmarksync` (LXC) or
`docker compose up -d --no-build bookmarksync` (Docker).

## First steps

1. **Sign in** at your public address with the administrator you created. Add a **passkey** under
   *Account > Security*.
2. **Country database**: under *Administration > Security & Access > Country database*, enter a
   free [MaxMind GeoLite2](https://www.maxmind.com/en/geolite2/signup) account ID and licence key and
   press *Update now*. Until a database is loaded, only the **management networks** from the
   settings file (loopback and the networks you entered) can reach the server.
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
- The CLI has no password-reset command: use another administrator, or create one on the server
  (`bookmarksync user create --admin …`, or `scripts/docker/install.sh add-admin` for Docker) and
  reset the account in *Administration > Users*.

## License

MIT. Copyright (c) 2026 Atik Ansari.

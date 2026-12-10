# BookmarksSync: project reference and handoff

Prepared for Atik Ansari. Updated **2026-11-30** after the enhancement specification work merged into `main`. Ask any coding agent (Codex Desktop, Claude Code Desktop, or a cloud session) to read this file and [AGENTS.md](AGENTS.md) before starting.

This file holds configuration context only: no passwords, tokens, private bookmark URLs, backup contents, private host addresses or deployment aggregates. The repository is public, so keep those in private notes. Facts dated before 2026-11-30 are historical until rechecked.

## 1. Project identity and scope

| Item | Value |
| --- | --- |
| Project | BookmarksSync |
| Owner | Atik Ansari |
| Repository | <https://github.com/atikansari-ghr/BookmarksSync> (public) |
| Local workspace | Your local clone (the owner's workstation path is in private notes) |
| Working branch | `main` (feature branches merge into it by pull request) |
| `main` at this update | `3af27c8` (PR #21); full evidence run on `a3567e7` |
| Schema | `0024_access_rule_expiry.sql` |
| License | MIT; `Copyright (c) 2026 Atik Ansari` |
| Supported server platforms | Linux **amd64**: Debian/Proxmox LXC and Linux Docker |
| Browser clients | Chrome, Edge, Brave and Firefox, including browsers on Windows |

BookmarksSync is a self-hosted, multi-user bookmarks server. A Go service stores data in local SQLite, embeds its React interface in the executable, and implements a Nextcloud-Bookmarks-compatible API for the unmodified Floccus browser extension. Users organize and sync private bookmarks; explicit folder shares provide controlled collaboration.

Native Windows **server** support is out of scope ([Linux-only design](docs/superpowers/specs/2026-11-24-linux-only-design.md)). The design target is about 20 users and 10,000 bookmarks per user; that is a target, not a measured capacity.

## 2. Rules for every coding session

Read [AGENTS.md](AGENTS.md), [design](docs/design.md), [implementation plan](docs/implementation-plan.md) and the [implementation review](IMPLEMENTATION_REVIEW.md).

- Credit Atik Ansari alone. Git author: `atikansari <atikansari@ansariz.biz>`. No assistant coauthor trailers or generation notices in commits or pull requests.
- Ask one clarification question at a time, and only when needed. The owner prefers autonomous execution and does not want approval questions repeated for work already authorized.
- Preserve the Linux LXC/Docker scope and existing Floccus compatibility.
- Inspect the working tree first. Never force-push or reset away other work.
- Follow Go formatting and the existing TypeScript style. Keep changes focused.
- Add a reproducing test before a behaviour fix. Test authorization, persistence and transactions.
- Use disposable browser profiles and temporary databases. Never run extension tests against the owner's real browser profile.
- Keep `.env`, databases, instance keys, recovery keys, exports, credentials, private logs and scratch files out of Git. `.tools/` is ignored.
- Social drafts go in `linkedin/`, which is excluded globally. Never commit it or add it to `.gitignore`.
- Back up and verify live data before upgrades, migrations or recovery. Never run `docker compose down -v` on the existing deployment.
- A request to edit code is not permission to merge, publish a release or touch an unrelated service. The owner has authorized merging green pull requests into `main` for the enhancement work.
- Report PASS, FAIL, BLOCKED and NOT RUN honestly. An exit code or a worker's report alone does not prove a test passed.
- New migrations go after the current highest number. Never edit an applied migration. Parallel branches must agree on numbers first; `TestMigrationsAreContiguousAndEmbedded` fails on gaps.
- UI changes must commit a rebuilt `internal/webui/static`. When two UI branches meet, resolve the source files, delete `internal/webui/static/assets` and `index.html`, run `npm run build` in `web/`, and commit the result.

## 3. Architecture and repository map

```text
Browser UI / Floccus extension
             |
         HTTPS proxy
             |
       Go HTTP service
             |
  client IP resolution -> network policy -> abuse blocks -> authentication -> API/protocol adapter
             |
     domain services -> local SQLite + private files (+ disposable site-icon cache)
```

| Location | Responsibility |
| --- | --- |
| `cmd/bookmarksync/` | CLI, serving, operator commands and integration tests |
| `internal/config/` | Flags, environment validation and runtime configuration |
| `internal/database/` | SQLite connection, pragmas, transactional migrations |
| `internal/identity/` | Users, roles, invitations, temporary passwords, profiles, app credentials, sessions, tokens, passkeys, TOTP, OIDC, Login Flow |
| `internal/auth/` | Browser authentication, restricted enrollment sessions, CSRF/origin checks, reauthentication, remembered-account passkey flow |
| `internal/api/` | Versioned user/admin JSON API and route policies |
| `internal/bookmarks/` | Bookmarks, folders, placements, tags and tag manager, shortcuts, shares, locks |
| `internal/floccus/` | Nextcloud Bookmarks wire adapter |
| `internal/interchange/` | Netscape HTML and XBEL import/export |
| `internal/backup/` | Full snapshots (including profile photos), destinations, schedules, encryption, retention, recovery |
| `internal/network/` | Trusted-proxy resolution, GeoIP reader, versioned access policy with safe apply |
| `internal/geoip/` | App-managed MaxMind settings, downloader, upload and scheduler |
| `internal/security/` | Failed sign-in blocking, security audit, traffic aggregates |
| `internal/alerts/` | In-app inbox, preferences, email/Telegram outbox |
| `internal/notifications/` | SMTP/Telegram providers and channel verification |
| `internal/profilephoto/` | Photo decode, orientation, re-encode |
| `internal/siteicons/` | SSRF-safe icon fetcher, image sanitizer, cache, background queue |
| `internal/linkcheck/` | Public-URL link checks |
| `internal/updates/` | Release catalog and protected update requests |
| `internal/server/`, `internal/health/`, `internal/version/` | HTTP infrastructure, probes, build identity |
| `internal/securefile/` | Private-file support |
| `internal/help/`, `docs/guides/` | Bundled Help & Guides: Markdown guides with front matter, embedded via `docs/guides/embed.go`; admin guides served only to active admins |
| `internal/webui/static/` | Committed UI build embedded in the binary |
| `web/src/` | React app: `shell/` navigation, `components/Workspace.tsx`, pages, sections, `help/` (guides, tooltips, popups, walkthroughs), `viewCache.ts`, tests |
| `tests/browser/` | Stock-Floccus, sign-in, UI, offline and native Firefox harnesses |
| `scripts/privacy_check.py` | CI privacy and secret check over tracked files; reviewed exceptions in `scripts/privacy-allowlist.txt` |
| `tests/perf/`, `tests/browser/screenshots.mjs`, `tests/browser/readme-screenshots.mjs` | Organizer timing scripts; documentation and README screenshots (`docs/images/readme/`) on a disposable demo server seeded by `tests/browser/lib/demo-seed.mjs` (then `scripts/optimize_screenshots.py`) |
| `bookmarksync.sh` | One-line Debian LXC installer and menu (install, update, backup, status, repair, logs, uninstall); downloads and drives `scripts/debian/bookmarksync` (published verified builds, systemd), then enables the web-managed country database |
| `scripts/docker/install.sh` | Docker install helper (automates the README's Docker steps; update with backup, rollback record and automatic rollback; wraps `scripts/docker/maintain.sh`). Lifecycle test: `scripts/docker/test-installer.sh` (CI) |
| `scripts/debian/`, `scripts/docker/` | Lifecycle, restore, GeoLite, update workers and their regression tests |
| `api/openapi.yaml` | `/api/v1` contract (checked by `TestOpenAPIContractsMatchHandlerEdgeCases`) |
| `.github/workflows/ci.yml` | Checks on every PR; on `main` also publishes the GHCR image and a `build-<sha>` prerelease |
| `docs/` | Designs, guides, dated verification, [acceptance evidence](docs/ACCEPTANCE_EVIDENCE.md) |

SQLite uses a pure-Go driver, WAL, foreign keys, `synchronous=FULL`, a busy timeout and immediate write transactions. Keep the database on local disk. Migrations run from `0001_foundation.sql` to `0024_access_rule_expiry.sql`; see the [review](IMPLEMENTATION_REVIEW.md#2-source-build-and-migrations) for what 0016 to 0024 add.

## 4. Implemented behaviour

### Workspaces

One sign-in, two shells. **Administration** (admins only): Overview, Users, Security & Access, Activity & Traffic, Notifications, Backups & Recovery, Updates, Appearance & Settings at `/admin` and `/admin/{users,security,activity,notifications,backups,updates,settings}`. **My Bookmarks**: `/dashboard`, `/bookmarks`, `/favorites`, `/shared`, `/tags`, `/shortcuts`, `/duplicates`, `/link-checks`, `/trash`, `/connections`, `/alerts`, `/account`. Admins return to their last workspace; regular users always enter My Bookmarks. Clean, Glass and Hybrid styles (Hybrid default) with light/dark, accent, reduced transparency and reduced motion, saved per user.

### Bookmarks

Canonical roots, folders, ordered placements, drag and drop, multi-select, search, Favorites, duplicates, Trash, HTML/XBEL import and export, shares with view/edit enforcement, public-only link checks. Tag manager with rename, merge, delete and bulk assignment, all previewed and scoped. Personal keyword shortcuts (fixed aliases and search templates). Optional background site icons, off by default. The organizer keeps a session-memory view cache (bound to user, session and role) so a return to Bookmarks shows the last view at once and refreshes it in the background.

### Help & Guides

`/help` in both workspaces: searchable guides from `docs/guides` (one source for the app and the repository), page help buttons (*Learn more*, *Show me how*), info tooltips and read-only walkthroughs that target `data-tour` attributes. Admin guides and search hits are filtered server-side. The first-login intro is dismissed per user (`ui.help-intro-dismissed`). When a screen changes, update its guide, its `data-tour` targets and the screenshots.

### Identity and accounts

Admin-created accounts only, by email invitation or temporary password; restricted enrollment session until the password is changed. Admin-only edits of login name, full name and photo, with Floccus rename warnings. Passwords (Argon2id), passkeys, TOTP and recovery codes, linked Google/Authentik identities, revocable sessions (12 hours idle, 30 days absolute), scoped API tokens, per-connection Floccus app secrets, Login Flow v2 with named connections. Optional *Remember this account on this browser* picker with passkey sign-in.

### Security and operations

Versioned country and IP/CIDR access policy with 120-second safe apply and CLI recovery. App- or host-managed MaxMind GeoLite updates. Failed sign-in blocking (20 in 60 minutes gives a 60-minute block), security audit with retention, low-cardinality traffic analytics, protected CSV exports of both. In-app alerts with email/Telegram delivery and per-type preferences. Backups with schedules, destinations, encryption and recovery keys; full and per-user restore. Admin-approved updates through protected host workers; the app keeps `NoNewPrivileges` and gets no Docker socket.

Probes: `/healthz`, `/readyz`, `/api/v1/version`.

## 5. Floccus integration

Choose **Nextcloud Bookmarks** as the Floccus backend and the public origin as the server URL. The harness pins official **Floccus 5.13.0**; 5.14.0 was used for the tag round trip. The owner reported using 5.14.0. Do not describe a 5.14 flow as tested unless it was actually driven.

- On the website approval screen, enter the same **Connection name** as the Floccus profile. Renaming either side does not rename the other.
- Tags and shortcuts are web/API only. Floccus never syncs tags to browsers. Editing a URL in the browser creates a new record without tags and makes a bound shortcut unavailable; edit URLs on the website instead. Details: [floccus-compatibility.md](docs/floccus-compatibility.md#tags-and-keyword-shortcuts).
- Renaming an account changes the Floccus username. Each Floccus profile must be updated to the new login name; the app secret stays the same.
- In the stock folder chooser, select the browser's absolute root.

The owner's browser export once contained 45,741 entries including eight `file:` bookmarks, which explained an unsupported-URL warning. That export count is not a verified server total; do not re-import or delete bookmarks because of the warning.

## 6. Development commands

Use **Go 1.27.4** (from `go.mod`). Production builds use `CGO_ENABLED=0`; the race detector needs CGO and a C compiler. Node >= 20 (CI uses 26). Follow the lockfiles.

```bash
# backend
gofmt -l cmd internal          # must print nothing
go vet ./...
go test ./...
CGO_ENABLED=1 go test -race ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/bookmarksync-linux-amd64 ./cmd/bookmarksync

# web (regenerates internal/webui/static)
cd web && npm ci && npm run typecheck && npm test && npm run build

# privacy check (also in CI)
python3 -I scripts/privacy_check.py

# browser harness
cd tests/browser && npm ci && npm test && npm run test:firefox
BH_GO_EXE=$(command -v go) npm run ui
BH_GO_EXE=$(command -v go) npm run connect
npm run server-sync -- --browser=chrome,edge,brave,firefox
npm run offline -- --browser=chrome,edge,brave,firefox

# lifecycle fixtures (isolated Linux only; some need root)
bash scripts/docker/test-maintain.sh
sh scripts/docker/test-restore-volume.sh
sh scripts/docker/test-geoip-update.sh
bash scripts/docker/test-admin-updates.sh
sudo bash scripts/docker/test-image-env.sh
sudo bash scripts/docker/test-installer.sh   # Docker install helper; BMS_BUILD=0 reuses bookmarksync:local
bash scripts/debian/test-maintenance.sh
sudo bash scripts/debian/test-bookmarksync.sh
sudo bash scripts/debian/test-update-queue.sh
```

Local server for development:

```bash
BOOKMARKSYNC_MANAGEMENT_CIDRS=127.0.0.0/8,::1/128 \
  go run ./cmd/bookmarksync serve --listen 127.0.0.1:8080 --data-dir ./data \
  --public-url http://localhost:8080
```

Create an admin with `user create --username <name> --admin --password-stdin --data-dir ./data`, passing the password on stdin. On PowerShell use `npm.cmd` if `npm.ps1` is blocked.

Stock Floccus assets go in `.tools/floccus-5.13.0-chrome` (official zip SHA-256 in `tests/browser/README.md`). In a Linux cloud container, the Playwright Chromium at `/opt/pw-browsers` can stand in for Brave with `BH_BRAVE_EXE`. Fixture scripts use fake Docker and systemd; they do not prove real Compose compatibility. For real Docker in a cloud container, start `dockerd` yourself; the repository `Dockerfile` may fail there on the sandbox TLS proxy, so a stand-in image built from the host binary was used on 2026-11-29.

## 7. Existing deployment

The live instance is a Docker Compose deployment on the owner's Proxmox LXC (set up like [lxc-ip-testing.md](docs/lxc-ip-testing.md)), behind a reverse proxy for the public HTTPS origin, and it holds real data. Host names, addresses, ports, paths, the private `.env`, the proxy peer, management addresses and backup file names are recorded in the owner's private notes, not here.

| Item | Value |
| --- | --- |
| Last deploy | 2026-11-30 17:30 UTC |
| Deployed source | `a3567e7`, version `0.0.0-a3567e70aea7`, schema 0023. PRs #18 to #21 (schema 24) are not deployed yet |
| Pre-deploy safety | Fresh verified backup and a rollback test, then migrations 0019 to 0023 |
| Post-deploy checks | Database integrity, unchanged bookmark count, public `/readyz`, a real browser sync |
| GeoLite | Switched to app-managed in the private `.env`; the owner still needs to enter MaxMind credentials |
| Disk | Docker build cache cleared before the deploy; clear it again before the next one |

The live LXC was set up by hand before `bookmarksync.sh` existed, so its checkout path, Compose project name and backup directory differ from the installer defaults (`/opt/bookmarksync`, project `bookmarksync`, `/srv/bookmarksync-backups`). Do not point `scripts/docker/install.sh update` (or the Debian `bookmarksync.sh`) at it until those are checked against the private notes; keep using the documented manual deploy there.

How deployments are done: an agent works from the owner's workstation (through Remote Control) to reach the LXC, deploys merged `main` only when the owner authorizes it, backs up and verifies first, and keeps the newest backup. Other services on that host must be preserved; the private notes list them.

Non-destructive checks on the LXC:

```bash
docker compose ps
docker compose exec -T bookmarksync /usr/local/bin/bookmarksync healthcheck
curl -fsS https://<public-origin>/readyz
curl -fsS https://<public-origin>/api/v1/version
```

## 8. Security, configuration and recovery invariants

- Every route passes the access gate, including health checks and Floccus. Without a valid GeoLite database, unknown locations follow the unknown rule (deny by default), so only management CIDRs and trust rules get through. Private and loopback ranges are not exempt automatically.
- Default policy: allow `SA` and `IN`, deny unknown. Policy edits take effect as pending revisions and roll back after 120 seconds unless confirmed. Recovery: `bookmarksync network reset-geo`, `network unblock --all`.
- Environment settings (`BOOKMARKSYNC_TRUSTED_PROXIES`, `BOOKMARKSYNC_MANAGEMENT_CIDRS`, `BOOKMARKSYNC_GEOIP_DB`, `BOOKMARKSYNC_GEOIP_UPDATES`, `BOOKMARKSYNC_PUBLIC_URL`) are host-owned and read-only in the UI.
- Trust only real proxy peers; only their `X-Forwarded-For` chain is used.
- `instance.key` encrypts TOTP secrets and the MaxMind licence key. Back it up with the database. Destination recovery keys in `backup-keys/` are excluded from archives; export them separately.
- Stop the service, or use the online snapshot tools, for a consistent backup. Never copy a live SQLite database, WAL or SHM by hand.
- Restore targets an absent directory. Full rollback must keep destination recovery keys. Additive user recovery never restores sessions, admin roles or revoked shares.
- Docker runs as UID/GID 65532 with a read-only root filesystem, dropped capabilities and no-new-privileges.

## 9. Evidence and outstanding work

Current evidence: [docs/ACCEPTANCE_EVIDENCE.md](docs/ACCEPTANCE_EVIDENCE.md) (2026-11-30, `a3567e7`; follow-up in section 7, 2026-12-01) and the [implementation review](IMPLEMENTATION_REVIEW.md). Earlier dated records: [2026-11-24](docs/verification-2026-11-24.md), [2026-11-25](docs/verification-2026-11-25.md), [2026-11-26](docs/verification-2026-11-26.md).

Still open, in rough priority order:

1. **Owner inputs:** MaxMind account ID and licence key on the live server; SMTP and Telegram provider settings; a physical passkey; Google and Authentik tenants.
2. **Owner PC runs:** tag round trip (case 2b) and the sync matrix in Edge, Brave, branded Chrome and native Firefox; Floccus profile update after an account rename.
3. **Operations:** a real attested `maintain.sh upgrade` from a GHCR digest on a disposable Compose project, including a replacement that fails readiness; independent Debian and Docker installation from a published build.
4. **Decisions for the owner:** whether to soften browser URL-edit tag loss on the server; whether site icons should be on by default; WebP site icons.
5. **Quality:** a full keyboard and screen-reader pass; a background-overhead measurement for traffic analytics.

## 10. Working with coding apps

**Claude projects (cloud):** the project coordinator starts one thread per task. Threads branch from `main`, open a pull request, and merge through the GitHub API once CI is green. Cloud sessions cannot reach the LXC; use Remote Control on the owner's PC for that. Project files (spec, screenshots, design notes) live in the project's shared folder, not in Git.

**Codex Desktop or Claude Code Desktop:** open your local clone and start with:

```text
Read AGENTS.md and PROJECT_HANDOFF.md, then inspect git status, branch and
recent commits. Keep Linux amd64 LXC and Docker as the only server targets.
Preserve user data, credentials and unrelated work. Treat dated deployment
details as historical until rechecked. Follow the owner attribution rules.
My next task is: [task]. Implement it, run the relevant checks, and report
results and remaining limits.
```

At the end of a task, leave a short record:

```text
Task and resulting behaviour:
Branch / exact commit / PR:
Files changed:
Checks actually run and results:
Untested or blocked behaviour:
Deployment performed? Source SHA, backup and readiness evidence (keep private details out of Git):
Remaining work and next step:
```

## 11. Reading order

1. [AGENTS.md](AGENTS.md)
2. This file, then [IMPLEMENTATION_REVIEW.md](IMPLEMENTATION_REVIEW.md) and [ACCEPTANCE_EVIDENCE.md](docs/ACCEPTANCE_EVIDENCE.md)
3. [Design](docs/design.md) and [implementation plan](docs/implementation-plan.md)
4. [README](README.md)
5. [Floccus compatibility](docs/floccus-compatibility.md), [Login Flow](docs/login-flow-v2.md), [offline acceptance](docs/offline-acceptance.md)
6. [Authentication](docs/authentication.md), [workspace guide](docs/workspace-guide.md), [network access](docs/network-access.md), [notifications](docs/notifications.md), [backups](docs/backup-restore.md), [Docker operations](docs/docker-operations.md), [OpenAPI](api/openapi.yaml)

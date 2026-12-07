# BookmarksSync enhancement: implementation review

Review package for the enhancement specification (sections 3 to 17), prepared 2026-11-30. It describes what is on `main`, how each requirement was met, what evidence exists and what is still open. Detailed per-check evidence, commands and screenshots are in [docs/ACCEPTANCE_EVIDENCE.md](docs/ACCEPTANCE_EVIDENCE.md).

Nothing here claims readiness beyond the evidence. Rows marked BLOCKED or NOT RUN in the evidence file are open. Updated after PR #21 (`main` at `3af27c8`, schema 24), and for the 2026-12-01 follow-up in section 11.

## 1. Summary

| Requirement | State on `main` | Open items |
| --- | --- | --- |
| UX: two workspaces, redesign, three styles | Built and tested | No full keyboard/screen-reader audit |
| ACCOUNT: roles, invitations, temporary passwords, admin-only profiles and photos | Built and tested | Real SMTP delivery; rename with a real Floccus client |
| LOGIN: remembered accounts with passkey sign-in | Built and tested | Physical passkey check |
| GEO: policy, trusted networks, safe apply, MaxMind settings and updater | Built and tested | Real MaxMind download (owner key needed); country rules against real outside clients |
| SECURITY: failed sign-in blocks, audit, traffic analytics | Built and tested, including protected exports | Overhead not benchmarked |
| ALERT: in-app, email and Telegram alerts with preferences | Built and tested, including policy, expiry, GeoIP and analytics alerts | Real SMTP/Telegram |
| TAG: tag manager with verified client behaviour | Built; Floccus round trip verified in Chromium | Edge, Brave, branded Chrome and native Firefox runs |
| KEYWORD: personal aliases and search shortcuts | Built and tested | Native address-bar keywords are not possible with stock Floccus (documented) |
| ICON: background cached site icons | Built and tested; off by default | Real Floccus sync with icons on |
| OPS: maintenance fixes, real recovery tests, deployment | Fixed, tested with real Compose, deployed | Real attested upgrade from a registry digest |

## 2. Source, build and migrations

| Item | Value |
| --- | --- |
| Reviewed source | `main` at `a3567e70aea71fe7a6a5366f17e88630af37b7d5` for the full check run; PR #21 (`3af27c8`) reviewed afterwards |
| Spec baseline | `build/bookmarksync` at `37cf678` (schema 0015) |
| Change size | 71 commits; 187 files, about 26,300 lines added and 800 removed (182 files excluding the generated `internal/webui/static`) |
| Largest areas | `internal/api`, `internal/siteicons`, `internal/{identity,security,alerts,network,geoip,profilephoto}`, `web/src/{components,pages,test}` |
| Published build | GHCR image and prerelease `build-a3567e7…` from [CI run 46473355725](https://github.com/atikansari-ghr/BookmarksSync/actions/runs/46473355725), all jobs green |
| Deployed build | The same commit, on the existing LXC instance, 2026-11-30 17:30 UTC (section 9) |

Merged pull requests, in merge order: #2 and #7 (Docker maintenance), #3 (tags and shortcuts), #6 (accounts), #4 (sign-in protection), #5 and #9 (alerts), #8 (site icons), #10 (geographic policy), #14 (MaxMind settings), #12 (account screens), #15 (remembered picker), #11 (alert screens), #13 (protection screens), #16 (profile photos), #17 (workspace redesign), #20 (this review), #21 (spec-gap follow-up).

Migrations are additive and run in one transaction each. `TestMigrationsAreContiguousAndEmbedded` guards numbering, and no earlier migration was edited.

| Migration | Adds |
| --- | --- |
| `0016_shortcuts` | `shortcuts` table |
| `0017_account_enrollment` | `users.full_name`, `email`, `email_verified_at`, `pending` (CHECK: never active), `password_must_change`, `password_expires_at`, `last_sign_in_at`; `web_sessions.restricted`; `user_invitations` (token hash only); rebuilt `admin_activity` with new action codes |
| `0018_security_protection` | `ip_blocks`, `security_audit`, `security_settings`, `traffic_hourly` |
| `0019_alerts` | `alerts`, `alert_deliveries`, `alert_preferences`, `alert_settings`, `alert_type_defaults`, `alert_cursor`, `login_locations` (baseline copied from history so upgrades do not flood) |
| `0020_network_policy` | `network_policy_revisions`; first revision seeded from the earlier country settings |
| `0021_geoip_updates` | `geoip_settings` (licence key encrypted), `geoip_update_runs` |
| `0022_profile_photos` | `users.photo_id` |
| `0023_interface_styles` | No new table; maps each saved `ui.theme` to `ui.style` and `ui.accent` |
| `0024_access_rule_expiry` | Cursor so each ended temporary allowance or expiring rule raises one alert |

The site-icon cache is a separate SQLite file (`<data-dir>/cache/site-icons.db`) with no migration in the main database.

## 3. Requirement map

### UX: workspaces and interface (§4)

- **Files:** `web/src/components/Workspace.tsx`, `web/src/shell/nav.ts`, `web/src/appearance.ts`, `web/src/App.tsx`, `web/src/pages/*`, `internal/webui` (exact route list), `internal/identity` settings (`ui.style`, `ui.accent`, `ui.reduced-motion`, `ui.last-workspace`), migration 0023.
- **Behaviour:** Administration (`/admin`, `/admin/{users,security,activity,notifications,backups,updates,settings}`) and My Bookmarks (`/dashboard`, `/bookmarks`, `/favorites`, `/shared`, `/tags`, `/shortcuts`, `/duplicates`, `/link-checks`, `/trash`, `/connections`, `/alerts`, `/account`). Only admins see the switch. Sign-in lands on the Login Flow continuation, then a valid `?next=`, then the admin's last workspace (Administration the first time); regular users always land on `/dashboard`. Demotion deletes `ui.last-workspace`. Clean, Glass and Hybrid styles with light/dark, accent, reduced transparency and reduced motion; Hybrid is the default for new accounts.
- **Server enforcement:** every admin route is checked server-side (`TestEveryRouteEnforcesItsAuthRules`), not only hidden in navigation.
- **Limits:** keyboard support is tested for the phone menu and dialogs only.

### ACCOUNT: roles, invitations, temporary passwords, profiles (§5)

- **Files:** `internal/identity/accounts.go`, `admin.go`, `internal/api` admin user handlers, `internal/auth` (restricted session gate), `internal/profilephoto`, `web/src/components/AdminUsers.tsx`, `PhotoCropper.tsx`, `web/src/pages/InvitePage.tsx`, `EnrollmentPage.tsx`, migrations 0017 and 0022.
- **Invitations:** 48-hour, single-use, email-bound token. Only its SHA-256 is stored, and it travels in the URL fragment (`/auth/invite#token=…`), so it never reaches logs or Referer headers. Inspect is read-only; accept is an explicit POST and has one winner under concurrency. Resend supersedes older links; cancel leaves the account pending. Without SMTP the request fails with `email_not_configured`; there is no silent fallback.
- **Temporary passwords:** 20 characters, shown once, stored as Argon2id, 48-hour expiry. Sign-in gives a 30-minute restricted session limited to session, CSRF, logout and the password change. Everything else answers `403 password_change_required`.
- **Profiles:** only admins change login name, full name and photo, after recent authentication. Login names are unique ignoring case. A rename keeps the account ID, credentials, shares, passkeys and OIDC links and creates no alias. If Floccus connections exist, the server asks for an explicit acknowledgement and the UI explains what to change in each Floccus profile.
- **Photos:** PNG, JPEG or WebP up to 2 MiB. Bounded decode, EXIF orientation applied, re-encoded to a JPEG of at most 512 px (PNG if transparent), metadata dropped. Served only to the owner and admins. Included in full backups.
- **Final admin:** the last active admin cannot be suspended or demoted, checked inside the transaction.
- **Limits:** real SMTP delivery and a real Floccus rename were not run.

### LOGIN: remembered account picker (§6)

- **Files:** `web/src/remembered.ts` and `LoginPage.tsx`, `internal/auth` passkey begin/finish, `GET /api/v1/auth/remembered-account`.
- **Behaviour:** an unchecked *Remember this account on this browser* box. After a successful full sign-in with the box ticked, the browser stores only the display name, an initials or small local thumbnail, and an opaque hint (the WebAuthn user handle) under `bookmarksync.rememberedAccounts.v1`, capped at 10 with least-recently-used eviction. Choosing an account starts real WebAuthn; the server stores the hint in the flow and rejects a credential for any other account. Password fallback, the *Password* tab for another account, and *Forget this account* are offered. Storage failure falls back to the ordinary sign-in. No public endpoint lists accounts or photos.
- **Limits:** tested with a software authenticator and in component tests. No physical device was used.

### GEO: geographic controls and MaxMind (§7)

- **Files:** `internal/network/policy.go`, `policystore.go`, `gate.go`, `clientip.go`, `reloading.go`; `internal/geoip`; `web/src/components/AdminNetworkPolicy.tsx`, `AdminGeoDatabase.tsx`; CLI `network policy`, `network reset-geo`, `network import-geo`; migrations 0020 and 0021.
- **Behaviour:** the precedence in §7 is implemented exactly (see section 6 of this review). Safe apply: a change takes effect as a pending revision and rolls back automatically after 120 seconds unless confirmed from a connection the new rules allow. The rollback deadline is stored, so it survives restarts. One pending change at a time, stale bases refused, undo creates a new revision, every step audited. A GeoIP lookup error follows the unknown-country rule.
- **Updater:** `BOOKMARKSYNC_GEOIP_UPDATES=host|app`. Host mode (the default when `BOOKMARKSYNC_GEOIP_DB` is set) shows status only. App mode stores the account ID and an AES-256-GCM encrypted licence key, downloads from MaxMind with checksum verification, bounded size and same-host redirects only, installs atomically, keeps the last good file, runs one job at a time and schedules Wednesdays at 03:00 Asia/Riyadh by default. Upload uses the same validation.
- **Limits:** no live MaxMind download yet; the owner still has to enter real credentials.

### SECURITY: abuse protection, audit, analytics (§8)

- **Files:** `internal/security`, `/api/v1/admin/security/{settings,blocks,audit,traffic}`, CLI `network blocks` and `network unblock`, `web/src/components/AdminSecurityProtection.tsx`, `AdminActivityTraffic.tsx`, migration 0018.
- **Behaviour:** 20 failures in 60 minutes from one resolved address (IPv6 per /64) gives a 60-minute block. Failures counted: wrong passwords, failed reauthentication, wrong TOTP or recovery codes, and Floccus app credentials that do not verify. Blocks persist across restarts and are enforced on every route, including management networks. Loopback is never auto-blocked. The audit stores codes, IDs, client IP and country only, with configurable retention (365 days by default; 0 means forever, with a warning). Traffic is hourly counts by route category, status class, country and decision, with no paths or identifiers.
- **Exports:** CSV exports of the audit log and traffic totals need an admin with a recent sign-in, are audited before data is sent, are served `no-store`, and neutralize spreadsheet formulas.
- **Limits:** background overhead is visible as recorder counters but was not benchmarked.

### ALERT: notifications (§9)

- **Files:** `internal/alerts`, `/api/v1/me/alerts[...]`, `/api/v1/admin/alerts`, `web/src/components/AlertBell.tsx`, `AdminAlerts.tsx`, `web/src/pages/AlertsPage.tsx`, migration 0019.
- **Behaviour:** durable per-user inbox with paging, read state and 90-day retention. Email and Telegram go through an outbox after commit, with retries at 1, 4, 16 and 64 minutes (5 attempts), skipped when a provider is not configured, and a 30-minute cooldown that folds repeats. Alerts are fixed templates filled only with validated values, so no user-typed text reaches email or Telegram. Types today: failed-sign-in block, block changes, security settings, new sign-in country, new sign-in address (off by default), temporary-password sign-in, account security, sharing, account administration, backup failure and success, access policy confirmed or rolled back, access rule expired, GeoIP update failed, and analytics failure.
- **Limits:** real SMTP and Telegram delivery need real settings.

### TAG: tag manager (§10)

- **Files:** `internal/bookmarks/tags.go`, `/api/v1/tags{,/rename,/merge,/delete,/assign}`, `web/src/pages/TagsPage.tsx`, `tests/browser/server-sync.mjs` case 2b.
- **Behaviour:** private collection by default, or a shared subtree with `?share=`. Every action has a preview with the affected count. Viewers and read-only tokens are refused (previews too), Floccus locks return 423, grants are rechecked inside the transaction, and all changes are all or nothing. Hidden records are never counted or changed. Tag names stay byte-exact (no case folding or Unicode normalization); renaming onto an existing name returns 409 and points to merge.
- **Limits:** see the compatibility matrix in section 5.

### KEYWORD: personal shortcuts (§11)

- **Files:** `internal/bookmarks/shortcuts.go`, `/api/v1/shortcuts`, `/api/v1/shortcuts/launch`, `web/src/pages/ShortcutsPage.tsx`, migration 0016, `internal/backup/user_restore.go`.
- **Behaviour:** aliases match `^[A-Za-z][A-Za-z0-9_-]{0,63}$` and are unique per user ignoring case. Bookmark shortcuts are bound to the bookmark ID and checked on every read and launch; trash, revoke or deletion make them unavailable without showing a cached URL, and they are never relinked by URL. Search templates must be http(s) with exactly one `{query}` in the path or query string, and the query is encoded for where it sits. Launch is a POST, so query text never appears in URLs or logs. The server never fetches the destination. Shortcuts never change revisions or hashes and are included in full and per-user restore, where alias conflicts are reported and never overwritten.

### ICON: background site icons (§12)

- **Files:** `internal/siteicons`, `/api/v1/bookmarks/{id}/icon`, `/api/v1/admin/site-icons[/refresh]`, `web/src/components/AdminSiteIcons.tsx`.
- **Behaviour:** off by default. A bounded queue (concurrency 2, 5-second request and 15-second origin timeouts, 256 KiB limits, 3 redirects, 1-second per-host spacing) fetches only the origin root, its advertised icons and `/favicon.ico`. Every request and redirect is re-resolved and must dial a vetted public IP, which defeats DNS rebinding; no environment proxy, cookies, credentials or Referer. Images are decoded and re-encoded to PNG of at most 64 px. Enqueue happens after commit and never on the Floccus write path. Icons are served by bookmark ID with an access check, never by site.
- **Limits:** WebP icons are not decoded. No real Floccus sync was run with icons on.

### OPS: maintenance, recovery and deployment (§13, §16)

- **Files:** `scripts/docker/maintain.sh`, `restore-volume.sh`, `test-maintain.sh`, `test-restore-volume.sh`, `internal/backup`.
- **Fixes:** one-off runs use `docker compose run --rm --no-deps --pull never -T` on an exact image that must already exist (no accidental build or pull); the restore helper is passed inline instead of bind-mounted, so UID 65532 never has to read a root-private checkout; `maintain.sh` closes stdin so child containers cannot swallow a streamed script. Compose 2.26 is supported.
- **Evidence:** regression tests fail on the old script and pass now. A real Compose run (Docker 29.9.3, Compose v5.7.1, disposable project) passed backup, verify, restore, rollback, failed-upgrade recovery and recovery-key preservation with a stand-in image.

## 4. Commands, tools and evidence types

The exact commands, results and tool versions are in [ACCEPTANCE_EVIDENCE.md, sections 1 and 2](docs/ACCEPTANCE_EVIDENCE.md#1-source-and-environment). In short, on 2026-11-30 against `a3567e7`: gofmt, vet, the Go suite, the race suite, the Linux amd64 build, web typecheck, 165 web tests, the web build (no diff in the embedded UI), 100 harness and 27 native Firefox harness unit tests, and all Docker and Debian fixture scripts. Real Chromium runs of the sign-in UI smoke (35 checks), the connection consent smoke (3) and a stock Floccus 5.13.0 sync run (20) also passed that day. Live evidence is listed separately there.

Evidence types are kept apart:

| Type | Examples |
| --- | --- |
| Go unit and HTTP tests on temporary SQLite | Most behaviour rows |
| React component tests (Vitest, jsdom) | Workspace landing, remembered picker, account screens |
| Real browser (Playwright Chromium, stock Floccus 5.13.0 and 5.14.0) | Sign-in and consent smokes, tag round trip case 2b, sync matrix |
| Fixture shell tests (fake Docker or systemd) | Maintenance, update queue, GeoLite updater scripts |
| Real Docker and Compose | 2026-11-29 maintenance and recovery run |
| Live instance | 2026-11-30 deployment of `a3567e7` |
| External providers (MaxMind, SMTP, Telegram, Google, Authentik, physical passkeys) | None yet: all BLOCKED on real inputs |

## 5. Native tag and keyword compatibility

Floccus negotiates `syncTags = local.supportsTags && server.supportsTags`, and the browser adapter reports `supportsTags: false`. A browser profile therefore never syncs tags in either direction. Browser bookmark APIs have no keyword field, so shortcuts cannot reach the address bar. Full write-up: [floccus-compatibility.md](docs/floccus-compatibility.md#tags-and-keyword-shortcuts).

| Behaviour | Floccus 5.13.0 | Floccus 5.14.0 | Browsers run |
| --- | --- | --- | --- |
| Download to browser | Tags absent natively | Same | Chromium (Linux) |
| Title edit in browser, then sync | One `PUT`; server tags kept | Same | Chromium |
| URL edit in browser, then sync | `POST` new record plus placement `DELETE`; **new record has no tags**; old record trashed; its shortcut becomes unavailable | Same | Chromium |
| Tag manager change on server, then browser sync | Browser unaffected; tags kept | Same | Chromium |
| Shortcuts | Never sent or received; hashes unchanged | Same | Chromium, Go tests |
| Edge, Brave, branded Chrome, native Firefox | NOT RUN for case 2b | NOT RUN | — |

The URL-edit tag loss is a client behaviour. A server-side heuristic to carry tags across was left as an owner decision.

## 6. Configuration ownership and recovery

**Host-owned (environment, read-only in the UI):** `BOOKMARKSYNC_PUBLIC_URL`, `BOOKMARKSYNC_TRUSTED_PROXIES`, `BOOKMARKSYNC_MANAGEMENT_CIDRS`, `BOOKMARKSYNC_GEOIP_DB`, `BOOKMARKSYNC_GEOIP_UPDATES`. They are never copied into SQLite, and the UI shows only counts and modes, not ranges.

**Application-owned (SQLite, edited in Administration):** network policy revisions (countries, unknown rule, allowances, IP/CIDR trust and block rules, time zone), sign-in protection and retention, alert defaults, site-icon switch, MaxMind account ID and encrypted key (app mode only), interface styles.

**Precedence for each request** (see [network-access.md](docs/network-access.md#management-networks-and-country-rules)): resolve the client through trusted proxies only, then (1) administrator block rules, (2) automatic failed-sign-in blocks, (3) management networks and trust rules bypass country rules, (4) filtering off skips country rules, (5) unknown or unavailable location follows the unknown rule, (6) active temporary allowance, (7) the allow or block list. Blocks always win. Authentication and rate limits always apply.

**Recovery paths:** `bookmarksync network reset-geo` restores the default policy without network access; `network unblock --id|--all` removes blocks; management CIDRs remain the host-controlled way back in.

**Secrets and backups:** `instance.key` encrypts TOTP secrets and the MaxMind licence key, and is included in full backups together with the database and `runtime.json`. Destination recovery keys under `backup-keys/` are deliberately kept out of archives and must be exported separately; they are not the same as `instance.key`. Profile photos are included. The site-icon cache and an app-managed GeoLite file are rebuilt instead. See [backup-restore.md](docs/backup-restore.md).

**Switching GeoLite to app mode on Docker:** set `BOOKMARKSYNC_GEOIP_UPDATES=app` and remove `BOOKMARKSYNC_GEOIP_DB` in the private `.env`, restart, then enter the account ID and licence key under Administration > Security & Access > Country database. PR #18 documents this.

## 7. Security review

| Area | Finding |
| --- | --- |
| Account isolation | Admin status gives no access to other users' bookmarks. Admin analytics are aggregates (`TestAdminHealthContainsNoBookmarkContentOrSecrets`). Alerts cannot cross users (`TestUserCannotSetAdminTypesOrReadOthersAlerts`). Photos are served only to the owner and admins. |
| Public enumeration | No public endpoint lists accounts or photos. Invitation inspect needs the token. Remembered-account data lives only in the browser. |
| Restricted enrollment | Restricted sessions are admitted only by the enrollment routes; every other route answers 403. Pending accounts are inactive by CHECK constraint and cannot get sessions, tokens or sync credentials. |
| Browser hints | The hint is a WebAuthn user handle, not a credential. The server binds the flow to it and rejects other accounts' credentials. Only two documented storage keys are allowed (enforced in the test setup). |
| IP policy | Forwarding headers are trusted only from configured proxies. No automatic private-address trust. Safe apply prevents lockout; CLI recovery is out-of-band. |
| SSRF and image decoding | Site icons and link checks share the public-address check at dial time, on every redirect, with no proxy inheritance. Icons and photos are fully decoded and re-encoded with dimension limits checked first; SVG and HTML are rejected. |
| Job limits | Icon queue concurrency 2 with per-origin spacing; alert outbox bounded retries; GeoLite runs serialized; failure counters and audit writes bounded. |
| Redaction | Audit stores codes and IDs only; licence key and provider secrets are never returned; alert messages are templates; invitation tokens never appear in logs or referrers. |
| Dependencies | `golang.org/x/image` added for WebP photo decoding (owner approved 2026-11-30). govulncheck and npm audit pass in CI. |

The independent reviewer checklist in spec §17 still applies, in particular rerunning the migration, scope, geo rollback, recovery and sync tests named in the evidence file.

## 8. Short workflow walkthrough

1. An admin signs in and lands in **Administration > Overview** ([screenshot](docs/images/review/admin-overview-hybrid.jpg)).
2. Under **Users**, the admin creates an account by invitation or with a temporary password ([screenshot](docs/images/review/user-create-temporary-password.jpg)). The new user must set a password before seeing anything else.
3. Under **Security & Access**, the admin edits the country and IP policy, previews their own result, applies, and presses **Keep this change** within 120 seconds ([screenshot](docs/images/review/geo-policy-editor.jpg)).
4. A user signs in, ticks *Remember this account*, and next time picks their name and uses their passkey ([screenshot](docs/images/review/remembered-picker.jpg)).
5. In **My Bookmarks**, the user organizes bookmarks, manages tags and shortcuts, and reads alerts ([organizer](docs/images/review/organizer-hybrid.jpg), [tags](docs/images/review/tags.jpg), [shortcuts](docs/images/review/shortcuts.jpg), [alerts](docs/images/review/alert-inbox.jpg)).
6. Under **Account**, the user picks Clean, Glass or Hybrid and light or dark ([styles](docs/images/review/styles-grid.jpg)).

## 9. Deployment status

**Performed** on 2026-11-30 at 17:30 UTC by the deployment thread, on the existing LXC instance:

- Source `a3567e7`, version string `0.0.0-a3567e70aea7`.
- A fresh, verified backup and a rollback test were completed before the change.
- Migrations 0019 to 0023 applied; database integrity check passed.
- Bookmark count unchanged before and after; public `/readyz` ready; a real browser sync completed after the deploy.
- The GeoLite database was switched from host-managed to app-managed in the private `.env` so the MaxMind fields appear; no existing database or credentials were lost.

Backup file names, checksums, host addresses and aggregates are private and kept in the owner's deployment notes, not in this public repository.

## 10. Known issues and blocked checks

| Item | Status | How to reproduce or unblock |
| --- | --- | --- |
| Real MaxMind download | BLOCKED | Owner enters the account ID and licence key under Security & Access > Country database, then presses **Update now** and checks the run status |
| Real SMTP and Telegram delivery | BLOCKED | Configure providers under Administration > Notifications, send a test, then trigger an invitation and a block alert |
| Physical passkey with the remembered picker | BLOCKED | Register a hardware or platform passkey, tick *Remember*, sign out and pick the account |
| Google and Authentik sign-in | BLOCKED | Needs real tenant settings (pre-existing gap) |
| Tag round trip in Edge, Brave, branded Chrome and native Firefox | NOT RUN | `npm run server-sync -- --browser=chrome,edge,brave,firefox` on the owner's PC |
| Account rename with a real Floccus profile | NOT RUN | Rename an account with an active connection, then update the Floccus profile's username and sync |
| Real attested `maintain.sh upgrade` from GHCR, with a readiness failure | NOT RUN | Disposable Compose project on the LXC, using a published `build-<sha>` digest |
| Full keyboard and screen-reader audit | NOT RUN | Manual pass over both workspaces |
| Browser URL edits drop server tags | Known client behaviour | Edit a URL in the browser, sync, and see the tags gone on the new record. Owner decision on a server-side heuristic |
| WebP site icons | Not supported | A site that serves only a WebP icon shows the letter badge |

## 11. Follow-up enhancement (2026-12-01)

Scope: performance with a cached view, interface refinement, the Users table, the profile summary, stock-Floccus sync, a privacy clean-up, real documentation screenshots and bundled Help & Guides. No migration (schema stays 24). Evidence, measurements and exact check results: [ACCEPTANCE_EVIDENCE.md section 7](docs/ACCEPTANCE_EVIDENCE.md#7-follow-up-enhancement-2026-12-01-performance-refinement-privacy-and-help--guides).

| Requirement | Files | Notes |
| --- | --- | --- |
| PERF: listings | `internal/bookmarks/{folders,items}.go`, `internal/api/api_resource_handlers.go`, `api/openapi.yaml` | Folder tree no longer reads every placement; folder listings start from the folder's placements. Tree 13.6 to 1.6 ms, listing 14.9 to 2.3 ms at 10,000 bookmarks. New `sort=position` and `/folders?bookmarks=true` keep sync order when reordering |
| PERF: cached return | `web/src/viewCache.ts`, `web/src/pages/OrganizerPage.tsx`, `web/src/sections/{SiteIcon,useScopes}.ts*` | Warm return 91 to 30 ms with no network wait; a folder switch never shows the previous folder's rows; refresh failures say so |
| UI and USERS | `web/src/refine.css`, `web/src/components/AdminUsers.tsx` | One selected style (fill, accent border, heavier text) with a separate focus ring; aligned table that turns into labelled cards below 1100 px |
| PROFILE | `web/src/pages/SecurityPage.tsx`, `web/src/sections/Profile.tsx` | Summary above Security, Sessions and Appearance tabs. Users see it read-only; edits stay on admin-only, recent-auth routes |
| SYNC | No adapter change; harness only | Stock Floccus 5.13.0 real sync, 20 of 20 checks in Chromium |
| PRIVACY | `scripts/privacy_check.py`, `scripts/privacy-allowlist.txt`, CI step, sanitized fixtures and docs | History audited without rewriting it. The detailed audit is private |
| DOCS | `tests/browser/screenshots.mjs`, `scripts/optimize_screenshots.py`, `docs/screenshots/` | 27 real screenshots with the demo identity on synthetic data |
| HELP | `docs/guides/`, `internal/help/`, `internal/api/help.go`, `web/src/help/`, `data-tour` attributes in pages | 20 guides, search, page help, tooltips, popups, six walkthroughs |

Security notes:

- Admin guides, admin images and admin search results are only returned when the stored user is active and an administrator at request time, so a demoted session loses them at once. Article and image names are validated against the embedded index; there is no path input to the file system.
- Guides are rendered by a small Markdown renderer that builds React elements. It never sets HTML, and links outside the app open with `rel="noopener noreferrer"`.
- Walkthroughs only highlight and explain. They never click, type or change data.
- The view cache lives in memory for the tab only. It is cleared on sign-out, account switch, 401 and revoked shares, and late responses from an earlier identity are dropped.
- The privacy check masks matched values in its output, so CI logs never print a secret.

Deployment of this follow-up: performed after merge by the deployment process, with a fresh verified backup first. Status is reported with the merge; private host details stay in the owner's notes.

# Enhancement acceptance evidence — 2026-11-30, follow-up 2026-12-01

This record maps every acceptance area in section 15 of the enhancement specification to the code, tests, screenshots and real-environment checks that exist for it. It is the evidence appendix for [IMPLEMENTATION_REVIEW.md](../IMPLEMENTATION_REVIEW.md).

Statuses follow the repository convention:

- **PASS**: the check ran in the stated environment and succeeded.
- **FAIL**: the check ran and did not succeed.
- **BLOCKED**: the check needs an input that is not available (real credentials, physical devices, an operator action).
- **NOT RUN**: the check is possible but was not performed for this record.
- **IN PROGRESS**: the feature itself is still being built on a separate branch. (None remain since PR #21 merged.)

A passing automated test is not the same as real acceptance. Each row says what kind of evidence it is: Go unit or HTTP tests on temporary SQLite databases, React component tests (Vitest and jsdom), real-browser runs (Playwright Chromium, stock Floccus), shell fixture tests with fake Docker or systemd, real Docker or Compose, or the live LXC.

## 1. Source and environment

| Item | Value |
| --- | --- |
| Source | `main` at `a3567e70aea71fe7a6a5366f17e88630af37b7d5` (merge of PR #17), clean working tree |
| Schema | Migrations `0001` to `0023` (`0023_interface_styles.sql`) |
| Published build | GHCR image and public prerelease `build-a3567e70aea71fe7a6a5366f17e88630af37b7d5`, published by CI run [46473355725](https://github.com/atikansari-ghr/BookmarksSync/actions/runs/46473355725) |
| Local check host | Disposable cloud container: Ubuntu 24.04.5 LTS, Linux 6.18 x86_64, 4 CPUs, run as root |
| Toolchain | Go 1.27.4 (from `go.mod`), gcc 13.3.0 (race detector), Node 22.23.5, npm 10.9.9 |
| Pinned web stack | React 19.3.1, TypeScript 7.0.2, Vite 8.3.5, Vitest 5.1.0 |
| Browser tooling | Playwright 1.65.1, Chrome for Testing 158.0.8127.36 (Playwright Chromium build 1243) |
| Stock Floccus | Official 5.13.0 Chrome build, zip SHA-256 `88ea0f8af37eafd585fccee07a2ff4ab55dcfc83039c80ba7dcc306425f97f91` (matches `tests/browser/README.md`). 5.14.0 was used for the tag round trip on 2026-11-29. |

## 2. Repository checks run for this record

All commands ran from a fresh clone of `a3567e7` on 2026-11-30 between 18:28 and 18:45 UTC. The repository pins Playwright 1.65.1, which expects Chromium build 1255; the container had build 1243 (Chrome for Testing 158.0.8127.36). The real-browser runs used build 1243 through a `PLAYWRIGHT_BROWSERS_PATH` of symlinks, and the sync run passed that binary as `BH_BRAVE_EXE`, so it is unbranded Chromium, not Brave.

| Check | Command | Result |
| --- | --- | --- |
| Go formatting | `gofmt -l cmd internal` | PASS (no output) |
| Go vet | `go vet ./...` | PASS |
| Go tests | `go test -count=1 ./...` | PASS (25 packages ok, 2 without tests) |
| Race detector | `CGO_ENABLED=1 go test -race -count=1 ./...` | PASS (25 packages ok) |
| Supported build | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/bookmarksync` | PASS |
| Web install | `cd web && npm ci` | PASS |
| Web typecheck | `npm run typecheck` | PASS |
| Web tests | `npm test` | PASS (19 files, 165 tests) |
| Web build | `npm run build` | PASS. Rebuilding produced no diff in `internal/webui/static`, so the embedded UI matches the source. |
| Harness units | `cd tests/browser && npm ci && npm test` | PASS (100 tests) |
| Native Firefox harness units | `npm run test:firefox` | PASS (27 tests) |
| Docker GeoLite updater (fixture) | `sh scripts/docker/test-geoip-update.sh` | PASS |
| Docker maintenance (fake Docker) | `bash scripts/docker/test-maintain.sh` | PASS |
| Docker restore helper (fixture) | `sh scripts/docker/test-restore-volume.sh` | PASS |
| Docker update worker (fixture) | `bash scripts/docker/test-admin-updates.sh` | PASS |
| Docker image persistence (fixture, root) | `bash scripts/docker/test-image-env.sh` | PASS |
| Debian maintenance (fixture) | `bash scripts/debian/test-maintenance.sh` | PASS |
| Debian installer lifecycle (fixture, root) | `bash scripts/debian/test-bookmarksync.sh` | PASS |
| Debian update queue (fixture, root) | `bash scripts/debian/test-update-queue.sh` | PASS |
| Debian GeoLite updater (fixture, root) | `BOOKMARKSYNC_TEST_BINARY=<build> bash scripts/debian/test-update-geoip.sh` | PASS |
| Sign-in UI smoke (real Chromium) | `BH_GO_EXE=$(command -v go) npm run ui` | PASS (35 checks: password, TOTP, passkey, OIDC linking and sign-in, admin health, branding, storage and CSP checks) |
| Connection consent smoke (real Chromium) | `BH_GO_EXE=$(command -v go) npm run connect` | PASS (3 checks: named consent, one-time credential used against the Floccus API, desktop and phone layout, rename keeps the app password) |
| Stock Floccus sync, one browser (real Chromium) | `npm run server-sync -- --browser=brave` with the Chrome for Testing binary as `BH_BRAVE_EXE` | PASS (20 checks with stock Floccus 5.13.0 in Chrome for Testing 158: upload, download, server tags kept on a title edit, lock contention 423, read-only credential 403, no secret in database files or server log) |

The Docker and Debian scripts above are fixture tests. They use fake `docker` and `systemctl` commands and temporary roots, so they prove script logic, not compatibility with a real Compose installation. Real Compose evidence is in section 4.

Hosted CI for the same commit ran every required job green: test, race, govulncheck, build, web, browser-harness, npm-audit, ui-smoke, docker, then publish-image and publish-build ([run 46473355725](https://github.com/atikansari-ghr/BookmarksSync/actions/runs/46473355725)).

## 3. Acceptance by area

### Workspaces and interface (spec §4, UX)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| Admin operations refused to regular users on the server | `TestEveryRouteEnforcesItsAuthRules`, `TestRoutePolicies` (`internal/api/api_test.go`); per-feature `...RequireAdmin` tests for security, alerts, backups, health, updates | Go HTTP | PASS |
| Administration shell refused in the UI without loading admin data | `workspaces.test.tsx`: "refuses the Administration shell to a regular user..." | Component | PASS |
| Last-used workspace per admin; first time Administration; regular users always My Bookmarks | `workspaces.test.tsx` (3 tests); `TestDemotionForgetsTheAdministrationWorkspace`; `npm run ui` checks "an administrator first lands in Administration" and "returns to the last-used workspace" | Component, Go, real Chromium | PASS |
| Valid deep links honoured, admin links never for regular users, Login Flow continuation | `workspaces.test.tsx` deep-link tests; `TestWorkspaceRoutesServeTheAppShellExactly`; CI `npm run connect` | Component, Go, real Chromium | PASS |
| Clean, Glass and Hybrid styles; Hybrid default; old themes migrated | `TestInterfaceStylesMigrationCarriesOverOldThemes`, `TestInterfaceStyleSettingsRejectUnknownValues`; `workspaces.test.tsx` style tests | Go migration, component | PASS |
| Light and dark, reduced transparency, reduced motion, saved per user | `workspaces.test.tsx` "saves style, colors, accent, transparency and motion separately"; screenshot [styles-grid](images/review/styles-grid.jpg) shows all three styles in both modes | Component, screenshot | PASS |
| Admin navigation groups and My Bookmarks pages | `web/src/shell/nav.ts`, routes in `web/src/App.tsx` and `internal/webui`; [admin overview](images/review/admin-overview-hybrid.jpg), [user dashboard](images/review/user-dashboard-hybrid.jpg), [organizer](images/review/organizer-hybrid.jpg) | Screenshot | PASS |
| Overview never exposes bookmark content | `TestAdminHealthContainsNoBookmarkContentOrSecrets` | Go HTTP | PASS |
| Phone layout and navigation (about 360 px) | `workspaces.test.tsx` "opens the phone menu with a button and closes it with Escape"; [phone navigation](images/review/phone-navigation.jpg) | Component, screenshot | PASS |
| Existing flows still work (sign-in, factors, organizer, import/export, sharing) | 165 web tests; `go test ./...`; CI `ui-smoke` and `connect` | Mixed | PASS |
| Keyboard accessibility | Escape and focus handling are tested for the phone menu and dialogs only. No full keyboard or screen-reader audit has been done. | Component | NOT RUN (full audit) |
| Every app route served by the server (reload on any page) | `TestWorkspacePagesCoverEveryAppRoute` (PR #21 fixed a 404 on reloading `/alerts`) | Go | PASS |
| Alert tables usable on phones | PR #21 turns alert tables into cards on narrow screens; screenshot `admin-alert-types-phone.png` in the project's review files | Screenshot | PASS |

### Accounts (spec §5)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| Invitation creates a pending, inactive account; only the token hash is stored | `TestInvitationCreatesPendingInactiveAccount` | Go | PASS |
| Link scanners cannot consume the token; acceptance is single-use, including concurrent requests | `TestInvitationInspectDoesNotConsumeAndAcceptIsSingleUse`, `TestInvitationConcurrentAcceptHasOneWinner`, `TestInvitationOverHTTP` | Go, Go HTTP | PASS |
| Expiry, resend (old links invalid) and cancel | `TestInvitationExpiryResendAndCancel`; `adminUsers.test.tsx` resend and cancel | Go, component | PASS |
| No silent fallback without email; delivery failure reported | `TestInvitationRequiresEmailAndReportsDeliveryFailure`; `adminUsers.test.tsx` "offers a temporary password when email is not configured..." | Go HTTP, component | PASS |
| Temporary password gives a restricted session only (no bookmarks, tokens, Floccus, passkeys, OIDC) until changed | `TestTemporaryPasswordYieldsRestrictedSessionUntilChanged`, `TestTemporaryPasswordRestrictsTheSessionOverHTTP`; `enrollment.test.tsx` "replaces every page for a restricted session and calls nothing else" | Go, Go HTTP, component | PASS |
| Temporary password expiry; existing accounts not forced through enrollment | `TestTemporaryPasswordExpiresAndExistingAccountsAreNotForced` | Go | PASS |
| Final active admin cannot be suspended or demoted, including concurrently | `TestUpdateUserProtectsTheLastActiveAdmin`, `TestConcurrentDemotionsLeaveAnAdmin` | Go | PASS |
| Regular users denied account administration | `TestEveryRouteEnforcesItsAuthRules`; `TestProfilePhotoOnlyAdministratorsChangePhotos` | Go HTTP | PASS |
| Real SMTP delivery of an invitation | Tests use a fake mailer | — | BLOCKED (needs real SMTP settings) |
| Screens | [users list](images/review/users-list.jpg), [create with temporary password](images/review/user-create-temporary-password.jpg) | Screenshot | PASS |

### Profiles (spec §5)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| Only admins edit login name, full name and photo | `TestProfileRenameRequiresConnectionAcknowledgement`, `TestProfilePhotoOnlyAdministratorsChangePhotos`; read-only profile in `enrollment.test.tsx` | Go HTTP, component | PASS |
| Case-insensitive uniqueness and concurrent rename collisions | `TestConcurrentRenameToTheSameNameHasOneWinner` | Go | PASS |
| Rename keeps ID, credentials, shares, passkeys and OIDC links; no old-name alias | `TestUpdateProfileRenamesWithoutTouchingCredentials` | Go | PASS |
| Floccus warning before rename and instructions after | `TestProfileRenameRequiresConnectionAcknowledgement`; `adminUsers.test.tsx` rename warning tests | Go HTTP, component | PASS |
| Floccus Basic auth works only with the new name | Covered at the API level in the rename tests | Go HTTP | PASS (API only) |
| Rename with a real Floccus client | Not driven in a browser | — | NOT RUN |
| Photo: PNG, JPEG, WebP; re-encoded, metadata stripped, EXIF orientation applied; SVG/HTML rejected | `internal/profilephoto` tests (6), `TestProfilePhotoRejectsUnsafeAndInvalidUploads` | Go | PASS |
| Photo access limited to owner and admins; replaced files cleaned | `TestProfilePhotoUploadServeReplaceRemove` | Go HTTP | PASS |
| Photos in full backups | `TestCreateIncludesReferencedProfilePhotosOnly` | Go | PASS |
| Round crop with zoom | `profilePhoto.test.tsx` (6); [crop dialog](images/review/profile-photo-crop.jpg) | Component, screenshot | PASS |

### Remembered login (spec §6)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| Checkbox unchecked by default; fresh browser shows ordinary sign-in and no account list | `remembered.test.tsx` "shows the ordinary sign-in on a fresh browser and remembers nothing without opt-in" | Component | PASS |
| Only minimal display data and an opaque hint stored after opt-in; never for a restricted session | `remembered.test.tsx` (3 tests); `web/src/test/setup.ts` allows only the two documented storage keys | Component | PASS |
| Picker starts real WebAuthn and only signs in the chosen account | `TestRememberedAccountPickerSignsInOnlyTheChosenAccount` | Go HTTP, software authenticator | PASS |
| Origin, RP ID, replay, user verification, inactive account | `TestPasskeyOriginAndRPBinding`, `TestPasskeyChallengeIsSingleUse`, `TestPasskeyRequiresUserVerification`, `TestPasskeyCompletionRequiresAnActiveAccount` | Go | PASS |
| Password fallback, use another account, forget, storage failure, cap of 10 | `remembered.test.tsx` (5 tests) | Component | PASS |
| Stale names refreshed after the next sign-in; deleted or suspended accounts handled | Refresh on sign-in covered in `remembered.test.tsx`; suspended accounts are refused by the passkey tests above | Component, Go | PASS |
| Physical passkey on a real device | A software or virtual authenticator is not physical-device evidence | — | BLOCKED (needs a real device) |
| Screens | [picker](images/review/remembered-picker.jpg) | Screenshot | PASS |

### Geography (spec §7)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| Seven-step precedence, overlapping rules, IPv6 | `TestEvaluatePrecedence`, `TestNormalizeRules` (`internal/network/policy_test.go`) | Go | PASS |
| Forged forwarding headers ignored; malformed trusted chains rejected | `TestResolveClientIPIgnoresSpoofedHeadersFromUntrustedPeer`, `TestResolveClientIPRejectsUnparseableTrustedChains`, `TestGateUsesResolvedProxyAddressAndOnlyTrustedXFF` | Go | PASS |
| Missing, corrupt or unknown database follows the unknown-country rule | `TestGateFailsClosedOnUnknownCountryAndUnavailablePolicy`, `TestCountryDatabaseRejectsMissingCorruptAndWrongKindFiles` | Go | PASS |
| Temporary allowances: start inclusive, end exclusive, automatic expiry | `TestAllowanceWindowIsStartInclusiveEndExclusive` | Go | PASS |
| Safe apply with 120-second rollback, confirmation must pass the new policy, restart and concurrent admins | `TestNetworkPolicyApplyConfirmRollbackAndUndo`, `TestNetworkPolicyConfirmMustPassTheNewPolicy`, `TestPolicyStoreRollbackSurvivesRestart`, `TestPolicyStoreConcurrentApplyAllowsOne` | Go, Go HTTP | PASS |
| Earlier settings preserved on upgrade; environment settings shown read-only | `TestPolicyStoreSeedsFromEarlierSettings`, `TestNetworkPolicyStateShowsConnectionDatabaseAndHostSettings` | Go | PASS |
| CLI recovery | `TestNetworkResetGeoRestoresDefaultsAndAuditsRecovery` (`network reset-geo`) | Go CLI | PASS |
| Screens | [policy editor](images/review/geo-policy-editor.jpg) | Screenshot | PASS |
| Country rules against real outside clients | Needs a real GeoLite database on the live server and clients in other countries | — | BLOCKED |

### MaxMind updater (spec §7)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| Bad or oversized download or upload rejected; last good database kept; atomic install | `TestInstallValidatesAndPublishesAtomically`, `TestInstallRefusesOversizedFiles`, `TestDownloaderRejectsArchiveWithoutDatabase`, `TestUploadInstallsAndRecordsRejections`, `TestReloadingCountryDatabaseLoadsAfterMissingStartupAndKeepsLastValidFile` | Go | PASS |
| Checksum verified; redirects to other hosts refused; key never sent to the storage host | `TestDownloaderVerifiesChecksumAndKeepsKeyOffStorageHost`, `TestDownloaderRefusesRedirectsToOtherHosts` | Go | PASS |
| Key encrypted at rest; blank keeps, explicit clear, never returned | `TestSettingsKeepReplaceAndClearTheEncryptedKey`, `TestGeoIPSettingsNeverReturnTheLicenseKey` | Go, Go HTTP | PASS |
| Host-managed mode read-only | `TestHostModeIsReadOnly`, `TestGeoIPHostModeIsReadOnly` | Go | PASS |
| One run at a time; interrupted runs marked failed; Wednesday 03:00 Asia/Riyadh default | `internal/api/geoip_test.go` (409 `busy`), `TestInterruptedRunsAreMarkedFailed`, `TestNextRunDefaultsToWednesdayThreeAMRiyadh` | Go | PASS |
| Debian and Docker updater permissions | `scripts/debian/test-update-geoip.sh`, `scripts/docker/test-geoip-update.sh` | Fixture | PASS |
| Real MaxMind download with operator credentials | The live server was switched to app-managed mode on 2026-11-30; the owner still has to enter the account ID and licence key | — | BLOCKED (owner input) |
| Screens | [country database](images/review/geo-database.jpg) | Screenshot | PASS |

### Protection, audit and analytics (spec §8)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| Source attribution through trusted proxies; IPv6 grouped per /64 | `TestEnforceBlocksEveryRouteThroughTrustedProxyAndManagementNetworks`, `TestIPv6IsGroupedPerSlash64` | Go | PASS |
| 20 failures in 60 minutes gives a 60-minute block; expiry; restart | `TestDefaultsMatchSpec`, `TestThresholdBlocksAddressAndBlockExpires`, `TestBlocksSurviveRestartAndCountersDoNot` | Go | PASS |
| Real sign-in path to block to admin unblock | `TestFailedLoginsBlockAddressUntilAdminUnblocks`, `TestManualBlocksAndSelfBlockGuard`, `TestNetworkBlocksAndUnblockRecoverLockedOutAddresses` (CLI) | Go HTTP, CLI | PASS |
| Shared NAT and victim lockout resistance | `TestVictimLockoutResistanceAndSharedNAT`, `TestPeerFailureThresholdBlocksEveryUsername` | Go | PASS |
| Bounded state | `TestFailureStateIsBounded`, `TestFailureAuditIsRateLimitedButStillBlocks` | Go | PASS |
| Redacted audit and retention, with a warning that 0 keeps entries forever | `TestAuditIsRedactedAndRetained`, `TestAuditLogsExcludeSecrets`; `security-admin.test.tsx` retention warning | Go, component | PASS |
| Low-cardinality traffic aggregates, no raw paths | `TestTrafficAggregatesAreLowCardinality`; `security-admin.test.tsx` "summarizes traffic without exposing paths" | Go, component | PASS |
| Background overhead measured | Recorder counters are exposed in the traffic view; no separate benchmark was run | — | NOT RUN |
| Protected audit and traffic exports | `GET /api/v1/admin/security/audit/export` and `/traffic/export`: admin with recent sign-in, audited as `audit_exported`/`traffic_exported` before data is sent, `no-store` attachment, formula-safe CSV cells. `TestSecurityExportsAreProtectedAuditedAndRedacted`, `TestCSVCellNeutralizesFormulas`; two cases in `security-admin.test.tsx`; [exports screen](images/review/activity-exports.jpg) | Go HTTP, component, screenshot | PASS |
| Screens | [sign-in protection](images/review/signin-protection.jpg) | Screenshot | PASS |

### Notifications (spec §9)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| Right recipient and channel; users cannot read others' alerts or set admin types | `TestUserCannotSetAdminTypesOrReadOthersAlerts`, `TestBlockAlertReachesAdminInboxOnly`, `TestInactiveUsersReceiveNothing` | Go, Go HTTP | PASS |
| Verified channels only; disabled preferences honoured | `TestRemovedChannelAndDisabledPreferenceSkipDelivery`, `TestUserNotificationBindingIsHashedExpiringSingleUseAndIsolated` | Go | PASS |
| Deduplication and cooldown | `TestCooldownFoldsRepeats` | Go | PASS |
| Bounded retries; provider outage never blocks sign-in or sync | `TestRetriesAreBoundedAndOutageDoesNotBlock`, `TestRetrySucceedsAfterBackoff`, `TestUnconfiguredProviderIsSkippedNotRetried` | Go | PASS |
| No leaked data; fixed templates only | `TestMessagesContainOnlyTemplatedText`, `TestAdminSettingsRedactSecretsAndBlankUpdatePreservesThem` | Go | PASS |
| No first-seen flood on upgrade | `TestHistoricalAuditRowsDoNotRaiseAlerts`, `TestNewLoginCountryBaselineAndAlert` | Go | PASS |
| Temporary-access sign-in alert | `TestTemporaryPasswordSignInAlertsAdmins` | Go HTTP | PASS |
| Policy changes confirmed or rolled back | `access_policy_changed`: `TestAccessPolicyConfirmAndRollbackAlertAdmins` | Go | PASS |
| Temporary allowance or expiring CIDR rule ended, once each across restarts | `access_rule_expired` with a cursor (migration 0024): `TestAccessRuleExpiryAlerts`, `TestCheckExpiriesReportsEachEndOnceAcrossRestarts` | Go | PASS |
| GeoIP update and analytics failures | `geoip_update_failed`, `analytics_failure`: `TestGeoIPUpdateFailureAlertsAdminsAndOps`, `TestAnalyticsFailureAlertIsQueuedOnce` | Go | PASS |
| Real SMTP and Telegram delivery | Tests use fake senders | — | BLOCKED (needs real provider settings) |
| Screens | [alert inbox](images/review/alert-inbox.jpg) | Screenshot | PASS |

### Tags (spec §10)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| Counts only visible bookmarks; search and paging | `TestSearchTagsCountsOnlyVisibleBookmarksAndPages` | Go | PASS |
| Rename, merge, delete and bulk assign, all or nothing; deleting a tag never deletes bookmarks | `TestRenameTagIsExactCaseSensitiveAndRefusesCollisions`, `TestMergeAndDeleteTagsNeverDeleteBookmarks`, `TestAssignTagsIsAllOrNothingAndCountsRealChanges`, `TestTagManagerRoutes` | Go, Go HTTP | PASS |
| Viewers and read-only tokens refused, previews too; hidden records never counted or changed | `TestViewersCannotChangeOrPreviewTags`, `TestShareScopeTagChangesStayInsideTheSubtree`, `TestTagAssignInEditShareRejectsHiddenIDs` | Go | PASS |
| Revoked grants rechecked inside the transaction | `TestTagChangesRevalidateRevokedGrants` | Go | PASS |
| Floccus locks honoured; hashes unchanged | `TestTagChangesHonorFloccusLocksAndKeepHashes` | Go | PASS |
| Real client round trip and preservation | Case 2b in `tests/browser/server-sync.mjs`, stock Floccus 5.13.0 and 5.14.0, Chromium on Linux, 2026-11-29: all checks passed. Matrix in [floccus-compatibility.md](floccus-compatibility.md#tags-and-keyword-shortcuts) | Real browser | PASS (Chromium) |
| Same round trip in Edge, Brave, branded Chrome and native Firefox | Needs the owner's Windows PC | — | NOT RUN |
| Screens | [tags](images/review/tags.jpg) | Screenshot | PASS |

### Keywords and shortcuts (spec §11)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| Alias format and per-user case-insensitive uniqueness | `TestShortcutAliasRules`, `TestShortcutCRUDAndPerUserAliasNamespace` | Go | PASS |
| Template validation and query encoding | `TestSearchTemplateValidationAndEncoding` | Go | PASS |
| Current access checked on every read and launch; never relinked by URL | `TestShortcutAccessIsCheckedAtEveryReadAndLaunch`, `TestShortcutLaunch` | Go | PASS |
| CRUD over HTTP | `TestShortcutRoutes`; `shortcuts.test.tsx` | Go HTTP, component | PASS |
| Backup and additive recovery with alias conflicts reported | `TestRestoreUserMergesOnlySelectedUserAndIsRepeatSafe`, `TestMergeUserRestoreIsIdempotentAndScoped` | Go | PASS |
| Sync metadata unchanged | `TestShortcutsAreSeparateFromSyncState`; case 2b real-browser run | Go, real browser | PASS |
| Native address-bar keywords | Browser bookmark APIs have no keyword field; not claimed | — | Not supported (documented) |
| Screens | [shortcuts](images/review/shortcuts.jpg) | Screenshot | PASS |

### Site icons (spec §12)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| SSRF: DNS rebinding, every redirect, private targets, environment proxy ignored | `TestFetchResistsDNSRebinding`, `TestFetchValidatesEveryRedirect`, `TestFetchBlocksNonPublicOriginsWithoutDialing`, `TestFetchIgnoresEnvironmentProxy`, `TestOriginStripsPrivateParts` | Go | PASS |
| Malicious images: polyglots, hostile sizes, SVG and HTML | `TestSanitizeRejectsUnsafeOrHostileInput`, `TestSanitizeDropsTrailingPolyglotData`, `TestFetchBoundsRedirectsAndSizes` | Go | PASS |
| Cache, fallback, privacy, origin deduplication | `TestBackfillDedupesOriginsAndCachesIcons`, `TestStatsExposeNoOrigins`, `TestBookmarkIconIsAuthorizedAndSafelyServed`, `TestCacheSurvivesReopenAndRebuildsWhenCorrupt` | Go | PASS |
| Sync state unchanged; enqueue after commit and never blocking | `TestIconsNeverChangeSyncState`, `TestBookmarkWritesEnqueueIconsAfterCommit`, `TestEnqueueReachesQueueWithoutBlocking` | Go | PASS |
| Measured concurrent backfill | `BOOKMARKSYNC_ICON_LOADTEST=1 go test ./internal/siteicons -run Load -v` (recorded with PR #8: 5,000 bookmarks, 4 CPUs, two runs each): write p95 6.1 to 9.3 ms with icons off and 9.9 to 11.1 ms with icons on; 172 to 181 against 143 to 152 writes per second | Go, synthetic | PASS (synthetic) |
| Real Floccus sync with icons on | Not run | — | NOT RUN |

### Recovery and deployment (spec §13, §16)

| Requirement | Evidence | Kind | Status |
| --- | --- | --- | --- |
| `run --no-build` defect, restore helper unreadable by UID 65532, swallowed stdin: regression tests | `scripts/docker/test-maintain.sh`, `test-restore-volume.sh` (fail on the old script, pass now) | Fixture | PASS |
| Real Compose: backup, verify, restore, rollback, failed-upgrade recovery, recovery key kept | Docker Engine 29.9.3, Compose v5.7.1, disposable project and volumes, root-private checkout, 2026-11-29. Stand-in image with the same base, UID and entrypoint (the real `Dockerfile` build could not reach the module proxy from that sandbox) | Real Docker | PASS (stand-in image) |
| Compose 2.26 one-off runs | PR #7; `test-maintain.sh` | Fixture | PASS |
| Consistent backups include new entities, photos and secrets; destination keys kept separately | `TestCreateAndInspectFullSystemArchive`, `TestCreateIncludesReferencedProfilePhotosOnly`, `TestManagerEncryptsOnlyConfiguredDestinationAndKeepsRecoveryKeyOutsideArchive` | Go | PASS |
| Additive user recovery never restores sessions or admin roles | `TestRestoreUserMergesOnlySelectedUserAndIsRepeatSafe` | Go | PASS |
| Exact build identity published | GHCR and prerelease `build-a3567e7…` from CI run 46473355725 | CI | PASS |
| Live deployment of `a3567e7` | Existing LXC instance, 2026-11-30 17:30 UTC: fresh verified backup and rollback test first, migrations 0019 to 0023 applied, database integrity check passed, bookmark count unchanged, public `/readyz` ready, `/api/v1/version` reports `0.0.0-a3567e70aea7`, a real browser sync completed after the deploy. Private host details and aggregates are kept in the owner's deployment notes, not in Git | Live | PASS |
| Real attested `maintain.sh upgrade` from a published GHCR digest, including a replacement that starts and then fails readiness | Not run against a real registry digest | — | NOT RUN |

## 4. Earlier evidence still relied on

These were not rerun for this record. They are listed so a reviewer can see what is carried forward.

- Stock Floccus sync matrix, 72 of 72 checks per browser in Chrome, Edge, Brave and Firefox, and offline acceptance: [verification-2026-11-25.md](verification-2026-11-25.md), [offline-acceptance.md](offline-acceptance.md). Both predate the enhancement work. The adapter changes since then (tags case 2b) were retested in Chromium only.
- Connection naming and complete stock wizard in Chrome 5.13.0: [verification-2026-11-26.md](verification-2026-11-26.md).
- Real Docker maintenance run: section 3 above, recorded in the PR #2 thread on 2026-11-29.

## 5. Spec-gap follow-up (PR #21)

PR #21 merged into `main` as `3af27c8` on 2026-11-30 with all CI jobs green on its head. It added the four alert types above, the protected exports, phone-friendly alert tables, the `/alerts` reload fix and migration `0024_access_rule_expiry` (schema 24). The new tests were rerun locally on `3af27c8` (`go test -count=1 ./internal/{alerts,network,api,security,webui,database}`: PASS). The section 2 suite results refer to `a3567e7`; hosted CI covers the full suite on `3af27c8`. The §4 pages it was asked to check (Favorites, Shared, Trash, Link Checks, Connections, last-used workspace) were already on `main`.

## 6. Screenshots

Screenshots for the 2026-12-01 follow-up are in [docs/screenshots](screenshots/README.md) (section 7). All screenshots use synthetic accounts and data on disposable databases. Reduced copies of the earlier set are in [`docs/images/review/`](images/review/). Full-resolution originals, including phone and dark-mode variants for every feature, are kept in the project's review files.

| Screen | File |
| --- | --- |
| Administration overview (Hybrid, light) | [admin-overview-hybrid.jpg](images/review/admin-overview-hybrid.jpg) |
| My Bookmarks dashboard | [user-dashboard-hybrid.jpg](images/review/user-dashboard-hybrid.jpg) |
| Organizer | [organizer-hybrid.jpg](images/review/organizer-hybrid.jpg) |
| Three styles, light and dark | [styles-grid.jpg](images/review/styles-grid.jpg) |
| Phone navigation | [phone-navigation.jpg](images/review/phone-navigation.jpg) |
| Users list | [users-list.jpg](images/review/users-list.jpg) |
| New account with temporary password | [user-create-temporary-password.jpg](images/review/user-create-temporary-password.jpg) |
| Profile photo crop | [profile-photo-crop.jpg](images/review/profile-photo-crop.jpg) |
| Remembered account picker | [remembered-picker.jpg](images/review/remembered-picker.jpg) |
| Geographic and IP policy | [geo-policy-editor.jpg](images/review/geo-policy-editor.jpg) |
| Country database | [geo-database.jpg](images/review/geo-database.jpg) |
| Sign-in protection | [signin-protection.jpg](images/review/signin-protection.jpg) |
| Alert inbox | [alert-inbox.jpg](images/review/alert-inbox.jpg) |
| Tag manager | [tags.jpg](images/review/tags.jpg) |
| Shortcuts | [shortcuts.jpg](images/review/shortcuts.jpg) |
| Activity & Traffic with protected exports | [activity-exports.jpg](images/review/activity-exports.jpg) |

## 7. Follow-up enhancement (2026-12-01): performance, refinement, privacy and Help & Guides

This section covers the follow-up specification: measured performance with a cached view, interface refinement, the Users table, the profile summary, a privacy clean-up and bundled Help & Guides. It was built on branch `claude/project-thread-6d9jhi` from `main` at `e76e7fe` and merged through one pull request.

### 7.1 Source and checks

| Item | Value |
| --- | --- |
| Commits | `10af5ca` (folder listings), `8e91593` (cached view), `f3cc893` (selection states, Users, profile), `7285f8c` (privacy), `5f9323c` (Help & Guides), `566f4c2` (layout fixes, screenshot script), `8be766e` (screenshots), then evidence, Docker context and UI smoke fixes |
| Schema | Unchanged (24). No migration was added |
| Host | Disposable cloud container, 4-core Xeon 2.30 GHz, Go 1.27.4, Node 22, Chromium 158.0.8127.36 (Playwright build 1243) |

Checks run on `8be766e` on 2026-12-01 (the last three rows on `a9d6cd5`, after CI found the two gaps they fix):

| Check | Result |
| --- | --- |
| `gofmt -l cmd internal` | Clean |
| `go vet ./...` | PASS |
| `go test -count=1 ./...` | PASS, 26 packages (3 without tests) |
| `go test -race -count=1 ./internal/help ./internal/api ./internal/database` | PASS |
| `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/bookmarksync` | PASS |
| `npm run typecheck` and `npx vitest run` in `web/` | PASS, 21 files, 198 tests |
| `npm run build` in `web/`, embedded build committed | PASS |
| `npm test` in `tests/browser/` (harness unit tests) | PASS, 100 tests |
| `python3 -I scripts/privacy_check.py` | PASS, 643 tracked files clean |
| `node server-sync.mjs --browser=brave` with stock Floccus 5.13.0 (zip SHA-256 matches) on unbranded Chromium 158 | PASS, 20 of 20 checks |
| `node screenshots.mjs` | PASS, 27 screenshots from build `566f4c2` |
| `npm run ui` (real-browser sign-in and account-security smoke), after opening the Sessions tab in the test | PASS, 35 checks |
| `npm run connect` (Login Flow consent and one-time credential) | PASS |
| Docker build context includes the bundled guides (`.dockerignore`), checked by exporting the filtered context and building from it | PASS |

### 7.2 Performance, before and after

Measured with `tests/perf` (method in [tests/perf/README.md](../tests/perf/README.md)) on 10,000 synthetic bookmarks in about 300 folders, old and new builds side by side on loopback.

| Request or interaction | Before | After |
| --- | --- | --- |
| Folder tree API, median (p95) | 13.6 ms (15.0) | 1.6 ms (1.7) |
| Folder listing API, median (p95) | 14.9 ms (16.0) | 2.3 ms (2.5) |
| Search and tags API | about 23 ms | unchanged |
| Cold page load to first row, median (p95) | 139 ms (161) | 112 ms (128) |
| Cold load with 150 ms simulated latency | 669 ms | 545 ms |
| Warm return to Bookmarks, median | 91 ms, network needed 9 of 9 runs | 30 ms (p95 42), network needed 0 of 9 runs |
| Folder switch | Previous folder's rows shown under the new heading | 16 ms, correct rows only |
| Search, including 250 ms debounce | about 260 ms | about 260 ms |

Search and tag lookups were not changed; they were already within budget at this size.

### 7.3 Acceptance by area

| Area | Evidence | Kind | Status |
| --- | --- | --- | --- |
| PERF: measure first | Baseline captured before any change; scripts committed under `tests/perf` | Local benchmark | PASS |
| PERF: cached return with background refresh | `web/src/viewCache.ts`, `OrganizerPage.tsx`; `viewCache.test.tsx` | Vitest, real browser timing | PASS |
| Cache safety | Cache is keyed by user, server session and role; cleared on sign-out, account switch, 401 and revoked shares; late responses discarded (`viewCache.test.tsx`) | Vitest | PASS |
| Sync order kept by reordering | `sort=position`, `/folders?bookmarks=true`; `folder_order_test.go`, `folder_listing_test.go`. Fixes bookmarks moving behind folders on reorder | Go HTTP tests | PASS |
| UI: selection states and controls | `refine.css`; screenshots `theme-*.png` | Screenshots | PASS |
| USERS: aligned table, cards on phones | `AdminUsers.tsx`; `adminUsers.test.tsx`; [users-desktop](screenshots/users-desktop.png), [users-mobile](screenshots/users-mobile.png) | Vitest, screenshots | PASS |
| PROFILE: summary above Security, Sessions, Appearance | `SecurityPage.tsx`, `Profile.tsx`; `security.test.tsx`; [profile-admin](screenshots/profile-admin.png), [profile-readonly](screenshots/profile-readonly.png) | Vitest, screenshots | PASS |
| PROFILE: edits admin-only in UI and API | Read-only summary for users (`enrollment.test.tsx`, `profilePhoto.test.tsx`); API routes `/admin/users/{id}/profile` and `/photo` are admin and recent-auth only (`TestEveryRouteEnforcesItsAuthRules`, `TestProfilePhotoOnlyAdministratorsChangePhotos`) | Vitest, Go HTTP tests | PASS |
| SYNC: stock Floccus only | Real server sync with official Floccus 5.13.0, 20 of 20 checks, Chromium only | Real browser | PASS (Chromium). Edge, Brave, branded Chrome, Firefox: NOT RUN |
| PRIVACY: current tree | Host-specific addresses, workstation details and proxy detail replaced; `scripts/privacy_check.py` runs in CI | Script, CI | PASS |
| PRIVACY: history audit | All branches, tags and pull-request heads scanned. No credentials, tokens, keys or image metadata found. Some low-sensitivity private network details remain in old commits. History was not rewritten, by rule. The detailed audit is private and not in Git | Script | PASS |
| DOCS: real screenshots | 27 screenshots from a disposable server with the Atik Ansari demo identity (initials MAA) and synthetic data: [docs/screenshots](screenshots/README.md) | Real browser | PASS |
| HELP: bundled, searchable guides | `docs/guides` (12 user, 8 admin), `internal/help`, `/api/v1/help*`; `content_test.go`, `help_test.go`, `help.test.tsx` | Go, Vitest | PASS |
| HELP: role safety | Admin guides, images and search hits need a fresh active-admin check; users get 404 (`help_test.go`) | Go HTTP tests | PASS |
| HELP: tooltips, popups, walkthroughs | `InfoTip`, `HelpDialog`, `PageHelp`, `Tour`; six read-only walkthroughs; Escape, navigation and modal close them | Vitest, screenshots | PASS |
| Overlay placement | Flip and shift inside the viewport, resize and scroll tracking, fixed z-index scale; checked at 1280×800 and 390×844 | Screenshots | PASS |
| Full keyboard and screen-reader audit | Not performed | — | NOT RUN |
| Live deployment | See [IMPLEMENTATION_REVIEW.md](../IMPLEMENTATION_REVIEW.md) section 9 | Live | See there |

## 8. SMB and NFS shares from the web interface (2026-12-10)

Backup destinations can be SMB / Windows shares (reached directly by the bundled rclone SMB client) and NFS shares mounted from the destination list through an optional root host helper (`scripts/share-helper/setup.sh`, `bookmarksync share-helper`). Migration `0025_backup_share_destinations` (schema 25) adds the two kinds, the share settings and the sealed SMB password.

| Area | Evidence | Kind | Status |
| --- | --- | --- | --- |
| SMB: real share | Disposable server, rclone v1.76.0 built from its release source, Samba on loopback: wrong password refused, test passed, encrypted manual backup written into the share folder | Local real run | PASS |
| SMB: password secrecy | Sealed with the instance key and bound to the destination id; absent from snapshot JSON, server log and database files; passed only in the child environment in rclone's obscured form (`share_test.go`) | Go tests, real run | PASS |
| NFS helper: requests and safety | Strict request parsing, allowlisted options, fixed mount points, symlink and unknown-file rejection, boot remount, fixed error codes only (`sharehelper_test.go`) | Go tests | PASS |
| NFS helper: real mount(8) | Real `mount.nfs` failures classified (unresolvable server, no NFS kernel support); this sandbox has no NFS kernel module, so no successful mount was made | Local real run | PARTIAL |
| NFS: real NAS, Docker propagation, Proxmox LXC | Not available in the build environment | — | NOT RUN |
| API and OpenAPI | Mount, unmount and status routes are admin-only (recent sign-in for changes); 503 without the helper (`TestAdminBackupShareMountRoutes`, OpenAPI parity tests) | Go HTTP tests | PASS |
| UI | `AdminBackups.tsx`; `admin.test.tsx` (write-only password, mount button, helper-missing notice) | Vitest, screenshots | PASS |

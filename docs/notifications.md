# Notifications

Email and Telegram delivery is optional. Configure providers under **Administration → Notifications**. Saving credentials and sending provider tests require recent administrator authentication. Passwords and bot tokens are stored in the private `runtime.json`; blank secret fields preserve saved values, and the clear buttons remove them. Full-system backups include this file, so protect backup archives as credentials. User-only recovery does not copy notification channels or preferences.

## Email (SMTP)

Enter the SMTP host, port, sender address, and TLS mode. Choose implicit TLS when the server expects TLS at connection start, or STARTTLS when it upgrades the SMTP connection. TLS certificate verification is always enabled. Username and password are optional only when the SMTP server allows unauthenticated mail. The administrator alert recipient is required to test and receive administrator notices; user email verification can use the same SMTP server without an admin recipient.

## Telegram

Create a bot with Telegram's BotFather and copy its token into the Bot token field. To verify a personal chat, start the bot in Telegram, find that chat's numeric ID using a trusted method, then enter the ID in Account security. The server sends an eight-digit code through the HTTPS Bot API; enter it in the account page within ten minutes. BookmarksSync does not poll Telegram updates and does not expose a webhook.

## User channels and preferences

In **Account security → Security and sharing alerts**, add an email address or Telegram chat ID and confirm the code delivered there. Verification codes expire after ten minutes, allow at most five confirmation attempts, and can be requested once per account/channel and once per destination each minute. Destination limits are stored as hashes. Channels are private to the signed-in account. Security and sharing alert preferences default off and require at least one verified channel to deliver anything. Removing a channel cancels its pending verification.

Messages summarize only that an account-security or sharing setting changed. Security notices follow password, passkey, authenticator/recovery-code, session, linked sign-in identity, API token, Floccus-connection, notification-channel, and administrator reset changes. Sharing notices follow share creation, permission updates, and removal. They never include passwords, recovery codes, passkey challenges, API credentials, bookmark titles, or URLs. Delivery runs outside the request that caused an alert; provider outages do not reverse the account action. A bounded queue drops excess notices during sustained outages. Admin shows aggregate delivery failures since the current process start without recipient or message details.

## Administrator alerts and troubleshooting

Select backup success, backup failure, and account-security changes separately. Backup alerts are generated after each scheduled or manual run. Admin activity alerts cover account administration actions. The test buttons send neutral test messages. A failed test returns a generic message; check the mail server or Telegram bot configuration on the host without copying secrets into logs or support requests.

## In-app alerts and per-type choices

Every account has an alert inbox (`GET /api/v1/me/alerts`, paged newest first, with an unread count). Alerts can be marked read one by one or all at once, and deleted. They are kept for the inbox retention period (default 90 days) and then removed automatically.

Alert types:

| Type | Who receives it | Default |
| --- | --- | --- |
| `failed_login_block` | Administrators | In-app, plus the operational email/Telegram recipients |
| `ip_block_changed` | Other administrators | In-app |
| `security_settings_changed` | Other administrators | In-app |
| `new_login_country` | The account | In-app, email and Telegram (when a verified channel exists) |
| `new_login_ip` | The account | Off (mobile networks change addresses often) |
| `temporary_access_login` | Administrators | In-app |
| `account_security` | The account | In-app; email/Telegram follow the "security alerts" switch |
| `sharing` | The account | In-app; email/Telegram follow the "sharing alerts" switch |
| `admin_account_change` | Other administrators | In-app |
| `backup_failure` / `backup_success` | Administrators | Failure in-app; success off in-app |
| `access_policy_changed` | Other administrators (all of them for an automatic rollback) | In-app |
| `access_rule_expired` | Administrators | In-app |
| `geoip_update_failed` | Administrators | In-app, plus the operational email/Telegram recipients |
| `analytics_failure` | Administrators | In-app |

Access policy alerts: `access_policy_changed` is raised when an administrator's geographic or network access policy change (or undo) is confirmed and takes effect, and when an unconfirmed change is rolled back automatically at the end of its confirmation window. Applying a change that is then cancelled raises nothing. `access_rule_expired` is raised once when a temporary country allowance reaches its end time, or when a trusted or blocked IP/CIDR rule with an expiry time stops applying. The server checks once a minute and remembers how far it has checked, so a restart neither repeats nor loses an expiry; allowances that ended before the upgrade that added this alert are not announced. Rules an administrator removes before their end raise nothing. Each expiry is also written to the security audit log as `network_access_rule_expired`.

Operational failures: `geoip_update_failed` follows every failed scheduled, manual or uploaded GeoIP database update (the previous database stays in use). `analytics_failure` follows a failed write of the traffic aggregates; repeats fold into one alert during the cooldown.

Administrators set the defaults per type, can turn a type off for everyone, and choose which types also go to the operational recipients (**`PUT /api/v1/admin/alerts`**, recent sign-in required). Backup and account-administration notices keep reaching those recipients through the existing administrator alert switches above, so they are never sent twice. Each user chooses in-app, email and Telegram per type (`PUT /api/v1/me/alerts/preferences`); email and Telegram still need a verified channel. The older "security alerts" and "sharing alerts" switches stay in step with the `account_security` and `sharing` types.

New-location alerts: the server remembers the countries and addresses (IPv6 per /64) each account has signed in from. Sign-ins recorded before the upgrade count as already seen, and an account's first location is recorded silently, so upgrading does not produce a burst of false alerts. Routine Floccus sync requests are not interactive sign-ins and never raise these alerts.

Delivery: alerts are raised after the change that caused them is committed, from the security audit trail or from the feature itself. Email and Telegram copies go through a persistent outbox and are sent in the background; a provider outage never fails a sign-in, a sync or a settings change. Failed sends retry after 1, 4, 16 and 64 minutes, up to the configured attempts (default 5). When a provider is not configured the copy is skipped, not retried. Repeats of the same alert within the cooldown (default 30 minutes) are folded into one inbox entry with a count and send nothing new. Administrators see outbox counts per channel and status without recipients or content.

Content: titles and messages come from fixed templates filled only with validated values (an IP address or network prefix, a country code, a count, an account number). Names, block notes, reasons, bookmark titles, URLs, tags, shortcut queries and secrets never appear in an alert. Telegram messages are sent as plain text without a parse mode.

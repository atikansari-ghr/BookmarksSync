-- In-app alerts, per-type channel preferences and queued email/Telegram delivery
-- (spec section 9). Version 0019 depends on 0018 (security_audit): most alerts are
-- derived from audit rows after they are committed, read through alert_cursor.

-- Single-row alert settings. inbox_retention_days bounds how long in-app alerts are
-- kept; cooldown_minutes folds repeats of the same alert into one entry and one
-- message; max_attempts bounds email/Telegram retries.
CREATE TABLE alert_settings (
    id                   INTEGER PRIMARY KEY CHECK (id = 1),
    inbox_retention_days INTEGER NOT NULL DEFAULT 90 CHECK (inbox_retention_days BETWEEN 1 AND 3650),
    cooldown_minutes     INTEGER NOT NULL DEFAULT 30 CHECK (cooldown_minutes BETWEEN 0 AND 1440),
    max_attempts         INTEGER NOT NULL DEFAULT 5 CHECK (max_attempts BETWEEN 1 AND 10),
    updated_at           INTEGER NOT NULL DEFAULT 0
) STRICT;
INSERT INTO alert_settings(id) VALUES (1);

-- Administrator defaults per alert type. The set of types is fixed by the application;
-- a missing row means the built-in default. enabled = 0 turns the type off for
-- everyone. ops sends the alert to the operational recipients configured under
-- Administration -> Notifications.
CREATE TABLE alert_type_defaults (
    alert_type TEXT PRIMARY KEY CHECK (length(alert_type) BETWEEN 3 AND 64 AND alert_type NOT GLOB '*[^a-z_]*'),
    enabled    INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    in_app     INTEGER NOT NULL CHECK (in_app IN (0, 1)),
    email      INTEGER NOT NULL CHECK (email IN (0, 1)),
    telegram   INTEGER NOT NULL CHECK (telegram IN (0, 1)),
    ops        INTEGER NOT NULL CHECK (ops IN (0, 1)),
    updated_at INTEGER NOT NULL
) STRICT;

-- A user's own choice per alert type. Email and Telegram still require a verified
-- channel (notification_channels) at delivery time.
CREATE TABLE alert_preferences (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    alert_type TEXT NOT NULL CHECK (length(alert_type) BETWEEN 3 AND 64 AND alert_type NOT GLOB '*[^a-z_]*'),
    in_app     INTEGER NOT NULL CHECK (in_app IN (0, 1)),
    email      INTEGER NOT NULL CHECK (email IN (0, 1)),
    telegram   INTEGER NOT NULL CHECK (telegram IN (0, 1)),
    PRIMARY KEY (user_id, alert_type)
) STRICT;

-- Keep the existing opt-ins: account-security and sharing notices were sent to every
-- verified channel when enabled.
INSERT INTO alert_preferences(user_id, alert_type, in_app, email, telegram)
    SELECT user_id, 'account_security', 1, security_alerts, security_alerts FROM notification_preferences;
INSERT INTO alert_preferences(user_id, alert_type, in_app, email, telegram)
    SELECT user_id, 'sharing', 1, sharing_alerts, sharing_alerts FROM notification_preferences;

-- Durable per-user alerts. params holds only validated values (addresses, country
-- codes, counts) as a small JSON object; titles and messages are rendered from fixed
-- templates, so no user-supplied text or bookmark data is ever stored here.
-- occurrences counts repeats folded into this entry during the cooldown.
CREATE TABLE alerts (
    id           INTEGER PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    alert_type   TEXT NOT NULL CHECK (length(alert_type) BETWEEN 3 AND 64 AND alert_type NOT GLOB '*[^a-z_]*'),
    severity     TEXT NOT NULL CHECK (severity IN ('info', 'warning', 'critical')),
    dedupe_key   TEXT NOT NULL CHECK (length(dedupe_key) <= 80),
    params       TEXT NOT NULL CHECK (length(params) <= 1000 AND json_valid(params)),
    in_app       INTEGER NOT NULL CHECK (in_app IN (0, 1)),
    occurrences  INTEGER NOT NULL DEFAULT 1 CHECK (occurrences >= 1),
    created_at   INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    read_at      INTEGER
) STRICT;
CREATE INDEX alerts_inbox ON alerts(user_id, id DESC) WHERE in_app = 1;
CREATE INDEX alerts_unread ON alerts(user_id) WHERE in_app = 1 AND read_at IS NULL;
CREATE INDEX alerts_dedupe ON alerts(user_id, alert_type, dedupe_key, last_seen_at);
CREATE INDEX alerts_created ON alerts(created_at);

-- Email/Telegram outbox. The destination is resolved when sending, so a channel
-- removed before delivery is skipped and no extra copy of an address is kept.
-- user_id is NULL for operational recipients (channel ops_email / ops_telegram).
CREATE TABLE alert_deliveries (
    id              INTEGER PRIMARY KEY,
    alert_id        INTEGER REFERENCES alerts(id) ON DELETE CASCADE,
    user_id         INTEGER REFERENCES users(id) ON DELETE CASCADE,
    alert_type      TEXT NOT NULL,
    dedupe_key      TEXT NOT NULL DEFAULT '' CHECK (length(dedupe_key) <= 80),
    params          TEXT NOT NULL CHECK (length(params) <= 1000 AND json_valid(params)),
    channel         TEXT NOT NULL CHECK (channel IN ('email', 'telegram', 'ops_email', 'ops_telegram')),
    status          TEXT NOT NULL CHECK (status IN ('pending', 'sent', 'failed', 'skipped')),
    attempts        INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at INTEGER NOT NULL,
    last_error      TEXT CHECK (last_error IS NULL OR last_error IN ('provider_unavailable', 'provider_failed', 'no_channel', 'inactive', 'disabled')),
    created_at      INTEGER NOT NULL,
    finished_at     INTEGER,
    CHECK ((channel IN ('email', 'telegram')) = (user_id IS NOT NULL))
) STRICT;
CREATE INDEX alert_deliveries_due ON alert_deliveries(next_attempt_at) WHERE status = 'pending';
CREATE INDEX alert_deliveries_created ON alert_deliveries(created_at);
CREATE INDEX alert_deliveries_ops ON alert_deliveries(alert_type, dedupe_key, created_at) WHERE user_id IS NULL;

-- Sign-in locations already seen per user, for new-country / new-address alerts.
-- kind 'ip' stores the same key used for blocking (IPv4 address or IPv6 /64).
CREATE TABLE login_locations (
    user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL CHECK (kind IN ('country', 'ip')),
    value         TEXT NOT NULL CHECK (length(value) BETWEEN 2 AND 64),
    first_seen_at INTEGER NOT NULL,
    last_seen_at  INTEGER NOT NULL,
    PRIMARY KEY (user_id, kind, value)
) STRICT, WITHOUT ROWID;

-- Baseline: sign-ins recorded before this migration count as already seen, so the
-- first sign-in after upgrading does not raise a false "new location" alert. Only IPv4
-- addresses are baselined: the application keys IPv6 per /64, which SQL cannot derive.
-- A user's first address of a kind is always recorded silently.
INSERT OR IGNORE INTO login_locations(user_id, kind, value, first_seen_at, last_seen_at)
    SELECT actor_id, 'country', country, MIN(created_at), MAX(created_at) FROM security_audit
    WHERE event = 'login_succeeded' AND actor_id IS NOT NULL AND country IS NOT NULL GROUP BY actor_id, country;
INSERT OR IGNORE INTO login_locations(user_id, kind, value, first_seen_at, last_seen_at)
    SELECT actor_id, 'ip', client_ip, MIN(created_at), MAX(created_at) FROM security_audit
    WHERE event = 'login_succeeded' AND actor_id IS NOT NULL AND client_ip IS NOT NULL AND instr(client_ip, ':') = 0 GROUP BY actor_id, client_ip;

-- Read position in security_audit. Starting at the current end means audit rows from
-- before the upgrade never raise alerts.
CREATE TABLE alert_cursor (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    last_audit_id INTEGER NOT NULL CHECK (last_audit_id >= 0)
) STRICT;
INSERT INTO alert_cursor(id, last_audit_id) SELECT 1, COALESCE(MAX(id), 0) FROM security_audit;

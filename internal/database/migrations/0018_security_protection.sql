-- Abuse protection, security audit and traffic aggregates (spec section 8).
-- Version 0018: 0016 (tags/shortcuts) and 0017 (account enrollment) are reserved by
-- parallel work and must be merged before this file.

-- Client-address blocks. address is a normalized IPv4 address or an IPv6 /64 prefix
-- ("2001:db8:1:2::/64"); it is never a hostname or a header value. Automatic blocks
-- always expire; a manual block without expires_at lasts until it is lifted.
CREATE TABLE ip_blocks (
    id          INTEGER PRIMARY KEY,
    address     TEXT NOT NULL CHECK (length(address) BETWEEN 2 AND 64),
    reason      TEXT NOT NULL CHECK (reason IN ('failed_logins', 'manual')),
    failures    INTEGER NOT NULL DEFAULT 0 CHECK (failures >= 0),
    note        TEXT CHECK (note IS NULL OR length(note) <= 200),
    created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER,
    lifted_at   INTEGER,
    lifted_by   INTEGER REFERENCES users(id) ON DELETE SET NULL,
    CHECK (reason = 'manual' OR expires_at IS NOT NULL),
    CHECK (expires_at IS NULL OR expires_at > created_at),
    CHECK (lifted_at IS NULL OR lifted_at >= created_at)
) STRICT;
CREATE INDEX ip_blocks_open ON ip_blocks(address) WHERE lifted_at IS NULL;
CREATE INDEX ip_blocks_created ON ip_blocks(created_at DESC, id DESC);

-- Security audit trail. Only fixed codes, numeric identifiers and sanitized network
-- metadata (resolved client IP and country code) are stored: never usernames typed at
-- sign-in, secrets, request bodies, paths, bookmark metadata or shortcut queries.
-- Event names are validated by the application so later features can add events
-- without rebuilding this table.
CREATE TABLE security_audit (
    id          INTEGER PRIMARY KEY,
    created_at  INTEGER NOT NULL,
    event       TEXT NOT NULL CHECK (length(event) BETWEEN 3 AND 64 AND event NOT GLOB '*[^a-z_]*'),
    outcome     TEXT NOT NULL CHECK (outcome IN ('success', 'failure', 'denied')),
    method      TEXT CHECK (method IS NULL OR method IN ('password', 'reauth', 'second_factor', 'app_credential', 'passkey', 'oidc')),
    actor_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    target_type TEXT CHECK (target_type IS NULL OR target_type IN ('user', 'ip_block', 'system')),
    target_id   INTEGER CHECK (target_id IS NULL OR target_id > 0),
    client_ip   TEXT CHECK (client_ip IS NULL OR length(client_ip) BETWEEN 2 AND 64),
    country     TEXT CHECK (country IS NULL OR (length(country) = 2 AND country NOT GLOB '*[^A-Z]*'))
) STRICT;
CREATE INDEX security_audit_created ON security_audit(created_at);
CREATE INDEX security_audit_event ON security_audit(event, id DESC);

-- Hourly traffic aggregates. Only low-cardinality dimensions: a fixed route category,
-- the status class, the country code ('--' when unknown) and the access decision.
CREATE TABLE traffic_hourly (
    hour         INTEGER NOT NULL,
    category     TEXT NOT NULL CHECK (category IN ('ui', 'auth', 'api', 'admin', 'sync', 'health', 'other')),
    status_class TEXT NOT NULL CHECK (status_class IN ('2xx', '3xx', '4xx', '5xx', 'other')),
    country      TEXT NOT NULL CHECK (country = '--' OR (length(country) = 2 AND country NOT GLOB '*[^A-Z]*')),
    decision     TEXT NOT NULL CHECK (decision IN ('allowed', 'denied_network', 'denied_block')),
    requests     INTEGER NOT NULL CHECK (requests >= 0),
    PRIMARY KEY (hour, category, status_class, country, decision)
) STRICT, WITHOUT ROWID;

-- Single-row protection settings with the spec's proposed defaults.
-- audit_retention_days = 0 keeps audit entries forever.
CREATE TABLE security_settings (
    id                     INTEGER PRIMARY KEY CHECK (id = 1),
    failure_threshold      INTEGER NOT NULL DEFAULT 20 CHECK (failure_threshold BETWEEN 3 AND 1000),
    failure_window_minutes INTEGER NOT NULL DEFAULT 60 CHECK (failure_window_minutes BETWEEN 1 AND 1440),
    block_minutes          INTEGER NOT NULL DEFAULT 60 CHECK (block_minutes BETWEEN 1 AND 43200),
    audit_retention_days   INTEGER NOT NULL DEFAULT 365 CHECK (audit_retention_days BETWEEN 0 AND 3650),
    traffic_enabled        INTEGER NOT NULL DEFAULT 1 CHECK (traffic_enabled IN (0, 1)),
    traffic_retention_days INTEGER NOT NULL DEFAULT 90 CHECK (traffic_retention_days BETWEEN 1 AND 730),
    updated_at             INTEGER NOT NULL DEFAULT 0
) STRICT;
INSERT INTO security_settings(id) VALUES (1);

-- Administrator-managed MaxMind country database (spec section 7, credentials and
-- updater). Only used when the server manages its own database file
-- (BOOKMARKSYNC_GEOIP_UPDATES=app); a host-managed database keeps its credentials
-- and schedule outside BookmarksSync and ignores these rows.
--
-- The license key is stored only as AES-256-GCM ciphertext under the instance key
-- (instance.key, which full backups already include). It is never returned by the API.
-- Times are Unix milliseconds (UTC). The schedule is a weekly day and minute of day
-- in time_zone; the default is Wednesday 03:00 Asia/Riyadh.
CREATE TABLE geoip_settings (
    id               INTEGER PRIMARY KEY CHECK (id = 1),
    account_id       TEXT NOT NULL DEFAULT '' CHECK (length(account_id) <= 20),
    license_key      BLOB CHECK (license_key IS NULL OR length(license_key) <= 512),
    edition          TEXT NOT NULL DEFAULT 'GeoLite2-Country' CHECK (edition IN ('GeoLite2-Country', 'GeoIP2-Country')),
    schedule_enabled INTEGER NOT NULL DEFAULT 1 CHECK (schedule_enabled IN (0, 1)),
    schedule_weekday INTEGER NOT NULL DEFAULT 3 CHECK (schedule_weekday BETWEEN 0 AND 6),
    schedule_minute  INTEGER NOT NULL DEFAULT 180 CHECK (schedule_minute BETWEEN 0 AND 1439),
    time_zone        TEXT NOT NULL DEFAULT 'Asia/Riyadh' CHECK (length(time_zone) BETWEEN 1 AND 64),
    remote_build     INTEGER,
    updated_at       INTEGER NOT NULL DEFAULT 0,
    updated_by       INTEGER REFERENCES users(id) ON DELETE SET NULL
) STRICT;
INSERT INTO geoip_settings(id) VALUES (1);

-- Update attempts: downloads (manual or scheduled) and administrator uploads.
-- error_code is a fixed code; no URLs, headers or credentials are stored.
CREATE TABLE geoip_update_runs (
    id          INTEGER PRIMARY KEY,
    trigger     TEXT NOT NULL CHECK (trigger IN ('manual', 'scheduled', 'upload')),
    state       TEXT NOT NULL CHECK (state IN ('queued', 'running', 'succeeded', 'unchanged', 'failed')),
    error_code  TEXT NOT NULL DEFAULT '' CHECK (length(error_code) <= 40),
    edition     TEXT NOT NULL DEFAULT '' CHECK (length(edition) <= 40),
    build_time  INTEGER,
    actor_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    queued_at   INTEGER NOT NULL,
    started_at  INTEGER,
    finished_at INTEGER,
    CHECK (state IN ('queued', 'running') OR finished_at IS NOT NULL)
) STRICT;
-- Runs are serialized: at most one queued or running attempt exists at a time.
CREATE UNIQUE INDEX geoip_one_active_run ON geoip_update_runs(trigger IS NOT NULL) WHERE state IN ('queued', 'running');
CREATE INDEX geoip_runs_recent ON geoip_update_runs(id DESC);

-- Expiry alerts for temporary access rules (spec sections 7 and 9).
--
-- One row remembers the moment up to which temporary country allowances and expiring
-- IP/CIDR rules were checked, so each expiry is announced once, including across
-- restarts. The row is created on the first check with the current time: allowances
-- that ended before the upgrade are not announced.
CREATE TABLE access_expiry_cursor (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    checked_at INTEGER NOT NULL CHECK (checked_at >= 0)
);

-- Versioned administrator client-access policy (spec section 7).
--
-- Each row is one complete policy document (geographic filtering switch, country
-- allow/block list, unknown-country policy, temporary country allowances and
-- administrator IP/CIDR rules). The effective policy is the single pending revision
-- while its confirmation deadline has not passed, otherwise the newest confirmed
-- revision. A pending revision that is not confirmed in time is rolled back, so a
-- policy that locks the administrator out undoes itself even across restarts.
--
-- The first revision is seeded by the application from the earlier
-- network.geo-mode / network.geo-countries settings so an upgrade keeps exactly the
-- access that was effective before it. Host-owned settings (trusted proxies,
-- management CIDRs, database path) stay in the environment and are never copied here.
CREATE TABLE network_policy_revisions (
    id          INTEGER PRIMARY KEY,
    policy      TEXT NOT NULL CHECK (json_valid(policy) AND length(policy) <= 262144),
    state       TEXT NOT NULL CHECK (state IN ('pending', 'confirmed', 'rolled_back', 'canceled')),
    kind        TEXT NOT NULL CHECK (kind IN ('migrated', 'apply', 'undo', 'reset')),
    base_id     INTEGER REFERENCES network_policy_revisions(id),
    actor_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    confirm_by  INTEGER,
    resolved_at INTEGER,
    resolved_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    CHECK (state <> 'pending' OR (confirm_by IS NOT NULL AND resolved_at IS NULL)),
    CHECK (state = 'pending' OR resolved_at IS NOT NULL),
    CHECK (confirm_by IS NULL OR confirm_by > created_at)
) STRICT;
-- At most one revision can wait for confirmation; a concurrent second apply fails.
CREATE UNIQUE INDEX network_policy_one_pending ON network_policy_revisions(state) WHERE state = 'pending';
CREATE INDEX network_policy_confirmed ON network_policy_revisions(id DESC) WHERE state = 'confirmed';

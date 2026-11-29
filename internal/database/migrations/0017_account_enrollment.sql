-- Account foundations: administrator-managed profile fields, pending (invited)
-- accounts, temporary passwords with a restricted enrollment session, and email
-- invitations. Numbered 0017 because 0016 is reserved by the parallel tag/shortcut
-- work (0016_shortcuts.sql); apply that branch first so 0016 is never skipped.
--
-- Existing accounts are unchanged: they stay active, keep their password hash and
-- are never forced through enrollment (password_must_change defaults to 0).

ALTER TABLE users ADD COLUMN full_name TEXT NOT NULL DEFAULT '';
-- email is set only when an invitation is redeemed (which proves address control);
-- an address typed by an administrator stays on the invitation until then.
ALTER TABLE users ADD COLUMN email TEXT;
ALTER TABLE users ADD COLUMN email_verified_at INTEGER;
-- A pending account has never set a password. It is always inactive, so every
-- existing active-user guard (sessions, API tokens, app credentials, shares) refuses it.
ALTER TABLE users ADD COLUMN pending INTEGER NOT NULL DEFAULT 0
    CHECK (pending IN (0, 1) AND (pending = 0 OR active = 0));
-- A temporary password must be replaced at first sign-in; it stops working at
-- password_expires_at.
ALTER TABLE users ADD COLUMN password_must_change INTEGER NOT NULL DEFAULT 0
    CHECK (password_must_change IN (0, 1));
ALTER TABLE users ADD COLUMN password_expires_at INTEGER;
-- Measured time of the last successful interactive sign-in (session creation).
ALTER TABLE users ADD COLUMN last_sign_in_at INTEGER;

-- A restricted session may only read its own state, sign out and set a new password.
ALTER TABLE web_sessions ADD COLUMN restricted INTEGER NOT NULL DEFAULT 0
    CHECK (restricted IN (0, 1));

-- Email invitations. Only the SHA-256 of the single-use token is stored. At most one
-- open invitation per account; resending supersedes the earlier one. Expiry is
-- derived from expires_at, not stored as a state.
CREATE TABLE user_invitations (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email       TEXT    NOT NULL,
    token_hash  TEXT    NOT NULL UNIQUE,
    created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    state       TEXT    NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'accepted', 'superseded', 'canceled')),
    closed_at   INTEGER,
    delivery    TEXT    NOT NULL DEFAULT 'pending' CHECK (delivery IN ('pending', 'sent', 'failed')),
    delivery_at INTEGER,
    CHECK ((state = 'open') = (closed_at IS NULL))
) STRICT;
CREATE UNIQUE INDEX user_invitations_open ON user_invitations(user_id) WHERE state = 'open';

-- Extend administrator activity with the account enrollment and profile actions.
ALTER TABLE admin_activity RENAME TO admin_activity_old;
CREATE TABLE admin_activity (
    id          INTEGER PRIMARY KEY,
    actor_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    action      TEXT NOT NULL CHECK (action IN ('user_created', 'user_updated', 'user_settings_updated', 'system_settings_updated', 'branding_asset_uploaded', 'connection_revoked', 'password_reset', 'factor_reset', 'backup_schedule_updated', 'backup_run_started', 'backup_destination_created', 'backup_destination_updated', 'backup_destination_deleted', 'software_update_approved', 'user_invited', 'invitation_resent', 'invitation_canceled', 'temporary_password_issued', 'profile_updated')),
    target_type TEXT NOT NULL CHECK (target_type IN ('user', 'system', 'asset', 'backup', 'backup_destination')),
    target_id   INTEGER,
    created_at  INTEGER NOT NULL,
    CHECK (
        (action IN ('user_created', 'user_updated', 'user_settings_updated', 'connection_revoked', 'password_reset', 'factor_reset', 'user_invited', 'invitation_resent', 'invitation_canceled', 'temporary_password_issued', 'profile_updated') AND target_type='user' AND target_id > 0) OR
        (action IN ('system_settings_updated', 'software_update_approved') AND target_type='system' AND target_id IS NULL) OR
        (action='branding_asset_uploaded' AND target_type='system' AND target_id IS NULL) OR
        (action='branding_asset_uploaded' AND target_type='asset' AND target_id > 0) OR
        (action IN ('backup_schedule_updated', 'backup_run_started') AND target_type='backup' AND target_id IS NULL) OR
        (action IN ('backup_destination_created', 'backup_destination_updated', 'backup_destination_deleted') AND target_type='backup_destination' AND target_id IS NULL)
    )
) STRICT;
INSERT INTO admin_activity(id, actor_id, action, target_type, target_id, created_at)
SELECT id, actor_id, action, target_type, target_id, created_at FROM admin_activity_old;
DROP TABLE admin_activity_old;
CREATE INDEX admin_activity_created ON admin_activity(created_at DESC, id DESC);

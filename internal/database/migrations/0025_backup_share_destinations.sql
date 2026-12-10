-- Network share destinations entered in the web UI: SMB/CIFS shares reached by
-- rclone and NFS exports mounted by the optional host share helper. Share
-- settings hold no secrets; an SMB password is sealed with the instance key.
CREATE TABLE backup_destinations_next (
    id             TEXT PRIMARY KEY CHECK (length(id) BETWEEN 16 AND 64),
    label          TEXT NOT NULL CHECK (length(label) BETWEEN 1 AND 80),
    kind           TEXT NOT NULL CHECK (kind IN ('local', 'nfs', 'rclone', 'smb', 'nfs_share')),
    reference      TEXT NOT NULL CHECK (length(reference) BETWEEN 1 AND 1024),
    enabled        INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    encrypted      INTEGER NOT NULL DEFAULT 0 CHECK (encrypted IN (0, 1)),
    share_settings TEXT NOT NULL DEFAULT '' CHECK (length(share_settings) <= 4096),
    share_secret   BLOB CHECK (share_secret IS NULL OR length(share_secret) <= 1024),
    UNIQUE (kind, reference)
) STRICT;
INSERT INTO backup_destinations_next(id,label,kind,reference,enabled,created_at,updated_at,encrypted)
    SELECT id,label,kind,reference,enabled,created_at,updated_at,encrypted FROM backup_destinations;
DROP TABLE backup_destinations;
ALTER TABLE backup_destinations_next RENAME TO backup_destinations;
CREATE INDEX backup_destinations_enabled ON backup_destinations(enabled, label, id);

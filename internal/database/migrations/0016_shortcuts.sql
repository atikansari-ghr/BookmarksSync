-- Personal keyword shortcuts. Purely additive: no existing table is altered.
--
-- A shortcut belongs to one user and has its own alias namespace, separate from tags.
-- kind 'bookmark' is a fixed alias bound to an immutable bookmark id: it always opens
-- the bookmark's current URL, and access is re-checked on every read and launch (a
-- trashed, purged, unshared or otherwise invisible bookmark disables it; it is never
-- relinked by URL). Purging the bookmark leaves the shortcut with bookmark_id NULL,
-- permanently unavailable until the user edits or deletes it. kind 'search' holds a
-- URL template with exactly one {query} placeholder.
--
-- Shortcuts are web/API metadata only: they never enter the Floccus wire format,
-- revisions or folder hashes. Aliases are 1-64 ASCII letters, digits, '-' or '_'
-- starting with a letter, unique case-insensitively per user (NOCASE folds ASCII,
-- which is all an alias may hold). Timestamps are unix milliseconds (UTC).
CREATE TABLE shortcuts (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id     INTEGER NOT NULL REFERENCES users(id),
    alias       TEXT    NOT NULL COLLATE NOCASE,
    name        TEXT    NOT NULL,
    kind        TEXT    NOT NULL CHECK (kind IN ('bookmark', 'search')),
    bookmark_id INTEGER REFERENCES bookmarks(id) ON DELETE SET NULL,
    template    TEXT,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    UNIQUE (user_id, alias),
    CHECK ((kind = 'search') = (template IS NOT NULL)),
    CHECK (kind = 'bookmark' OR bookmark_id IS NULL)
) STRICT;
CREATE INDEX shortcuts_bookmark ON shortcuts(bookmark_id);

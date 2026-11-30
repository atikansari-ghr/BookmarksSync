package siteicons

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/atikansari-ghr/BookmarksSync/internal/securefile"
)

// The icon cache lives in its own SQLite file, not in bookmarksync.db:
//
//   - icon writes never contend with, lengthen or roll back bookmark transactions;
//   - no migration in the main schema is needed (and none can collide with other work);
//   - full backups copy bookmarksync.db and named files only, so the cache is excluded
//     from backups automatically. It is disposable: delete the file and it is rebuilt by
//     the background backfill.
//
// Icons are stored as BLOBs under an opaque key (see Key), inside the private data
// directory, and are only ever served re-encoded as PNG.
const (
	CacheDirName  = "cache"
	CacheFileName = "site-icons.db"
	schemaVersion = "1"
)

const cacheSchema = `
CREATE TABLE IF NOT EXISTS meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS icons (
    key        TEXT    PRIMARY KEY,
    origin     TEXT    NOT NULL,
    state      TEXT    NOT NULL CHECK (state IN ('pending', 'ok', 'missing', 'blocked', 'error')),
    png        BLOB,
    failures   INTEGER NOT NULL DEFAULT 0,
    fetched_at INTEGER,
    next_at    INTEGER NOT NULL,
    seen_at    INTEGER NOT NULL
) STRICT;
CREATE INDEX IF NOT EXISTS icons_due ON icons(next_at);
CREATE INDEX IF NOT EXISTS icons_seen ON icons(seen_at);
`

// CachePath returns the cache database path inside dataDir.
func CachePath(dataDir string) string {
	return filepath.Join(dataDir, CacheDirName, CacheFileName)
}

// OpenCache opens (creating if needed) the icon cache database at path. A cache written by
// a different schema version, or one that cannot be opened, is discarded and recreated.
func OpenCache(ctx context.Context, path string) (*sql.DB, error) {
	db, err := openCache(ctx, path)
	if err == nil {
		return db, nil
	}
	// The cache is disposable: start over rather than refusing to run.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(path + suffix)
	}
	return openCache(ctx, path)
}

func openCache(ctx context.Context, path string) (*sql.DB, error) {
	if err := securefile.MkdirAll(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("create icon cache directory: %w", err)
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		f, err := securefile.Create(path)
		if err != nil {
			return nil, fmt.Errorf("create icon cache: %w", err)
		}
		_ = f.Close()
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, errors.New("icon cache must be a regular file")
	}
	q := url.Values{}
	q.Add("_txlock", "immediate")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: p, RawQuery: q.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if err := initSchema(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func initSchema(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, cacheSchema); err != nil {
		return err
	}
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = db.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES ('schema', ?)`, schemaVersion)
		return err
	}
	if err != nil {
		return err
	}
	if v != schemaVersion {
		return fmt.Errorf("icon cache schema %q, want %q", v, schemaVersion)
	}
	return nil
}

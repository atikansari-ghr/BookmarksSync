package database

import (
	"context"
	"testing"
)

// TestInterfaceStylesMigrationCarriesOverOldThemes upgrades a 0022 database with
// personal and administrator-default themes. Migration 0023 must map each old theme
// to a style and accent, keep the old rows, keep explicit newer choices, and leave
// accounts without a theme on the Hybrid default (no rows).
func TestInterfaceStylesMigrationCarriesOverOldThemes(t *testing.T) {
	ctx := context.Background()
	db := rawDB(t)
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	ms, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	at := -1
	for i, m := range ms {
		if m.version == 23 {
			at = i
		}
	}
	if at < 0 {
		t.Fatal("migration 0023 missing")
	}
	if err := applyMigrations(ctx, db, ms[:at]); err != nil {
		t.Fatalf("0022 schema: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO users(id, username, password_hash, is_admin, active, created_at) VALUES (1, 'classic', 'h', 0, 1, 1), (2, 'ocean', 'h', 0, 1, 1), (3, 'midnight', 'h', 0, 1, 1), (4, 'warm', 'h', 0, 1, 1), (5, 'none', 'h', 0, 1, 1), (6, 'chosen', 'h', 0, 1, 1)`,
		`INSERT INTO user_settings(user_id, key, value, updated_at) VALUES (1, 'ui.theme', 'classic', 5), (2, 'ui.theme', 'ocean-glass', 5), (3, 'ui.theme', 'midnight-glass', 5), (3, 'ui.color-scheme', 'dark', 5), (6, 'ui.theme', 'warm-glass', 5), (6, 'ui.style', 'hybrid', 6)`,
		`INSERT INTO user_setting_defaults(user_id, key, value, updated_at) VALUES (4, 'ui.theme', 'warm-glass', 5)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("fixture %q: %v", q, err)
		}
	}
	if err := applyMigrations(ctx, db, ms); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	for _, check := range [][2]string{
		{`SELECT group_concat(user_id || ':' || key || '=' || value, ',') FROM (SELECT * FROM user_settings ORDER BY user_id, key)`,
			"1:ui.accent=slate,1:ui.style=clean,1:ui.theme=classic," +
				"2:ui.accent=ocean,2:ui.style=glass,2:ui.theme=ocean-glass," +
				"3:ui.accent=midnight,3:ui.color-scheme=dark,3:ui.style=glass,3:ui.theme=midnight-glass," +
				"6:ui.accent=warm,6:ui.style=hybrid,6:ui.theme=warm-glass"},
		{`SELECT group_concat(user_id || ':' || key || '=' || value, ',') FROM (SELECT * FROM user_setting_defaults ORDER BY user_id, key)`,
			"4:ui.accent=warm,4:ui.style=glass,4:ui.theme=warm-glass"},
	} {
		var got string
		if err := db.QueryRow(check[0]).Scan(&got); err != nil || got != check[1] {
			t.Errorf("%s\n got  %q (%v)\n want %q", check[0], got, err, check[1])
		}
	}
}

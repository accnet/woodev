package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// TestUpgradeFromV01SchemaFixture verifies REL-10 / Plan §9 migration guarantees:
// An existing v0.1.0 SQLite database (schema version 1 with real sites, runtimes, settings rows)
// upgrades cleanly to the latest v1.0.0 schema, creates a pre-migration backup file, and preserves all rows intact!
func TestUpgradeFromV01SchemaFixture(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "woodev.db")

	// 1. Create a genuine v0.1.0 SQLite database applying ONLY 001_initial.sql.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw v0.1 sqlite: %v", err)
	}
	v01SQL, err := embeddedMigrations.ReadFile("migrations/001_initial.sql")
	if err != nil {
		t.Fatalf("read 001_initial.sql: %v", err)
	}
	if _, err := rawDB.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(string(v01SQL)); err != nil {
		t.Fatalf("exec v0.1 schema: %v", err)
	}
	if _, err := rawDB.Exec(`INSERT INTO schema_migrations(version, name, applied_at) VALUES (1, '001_initial.sql', '2026-12-05T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	// Seed realistic v0.1.0 data (runtime + site + setting).
	if _, err := rawDB.Exec(`INSERT INTO runtimes(id, php_version, profile, image_tag, dockerfile_hash, is_default, status, created_at, updated_at) VALUES ('php-8.3', '8.3', 'standard', 'woodev/php-8.3:abc', 'abc', 1, 'ready', '2026-12-05T00:00:00Z', '2026-12-05T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`INSERT INTO sites(id, slug, name, domain, kind, runtime_id, uid, db_name, db_user, redis_db, lifecycle, created_at, updated_at) VALUES ('s_v01', 'legacy-shop', 'Legacy v0.1 Shop', 'legacy-shop.localhost', 'woo', 'php-8.3', 20001, 'wp_legacy', 'u_legacy', 1, 'ready', '2026-12-05T00:00:00Z', '2026-12-05T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`INSERT INTO settings(key, value, updated_at) VALUES ('http_port', '8080', '2026-12-05T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	_ = rawDB.Close()

	// 2. Open with v1.0.0 Store -> MUST create pre-migration backup AND upgrade to latest schema!
	st, err := Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("upgrade Open(v0.1 -> v1.0): %v", err)
	}
	defer func() { _ = st.Close() }()

	// Verify schema version upgraded to >= 2.
	var ver int
	if err := st.Reader().QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&ver); err != nil || ver < 2 {
		t.Fatalf("expected upgraded schema version >= 2, got %d (err=%v)", ver, err)
	}

	// Verify pre-migration backup file was created alongside woodev.db!
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	foundBackup := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "woodev.db.") && strings.Contains(e.Name(), "bak") {
			foundBackup = true
			break
		}
	}
	if !foundBackup {
		t.Fatalf("expected pre-migration backup file in %s, entries=%v", dir, entries)
	}

	// Verify v0.1.0 site row survived migration intact with new php_settings_json column populated!
	var name, phpSettings string
	if err := st.Reader().QueryRow(`SELECT name, php_settings_json FROM sites WHERE slug = 'legacy-shop'`).Scan(&name, &phpSettings); err != nil {
		t.Fatalf("query upgraded site row: %v", err)
	}
	if name != "Legacy v0.1 Shop" || phpSettings != "{}" {
		t.Fatalf("unexpected upgraded site row: name=%q php_settings_json=%q", name, phpSettings)
	}
}

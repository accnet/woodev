//go:build integration

package database

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
)

func TestSafeSQLImportBrokenRollbackAndAtomicSwap(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	secretDir := filepath.Join(paths.StateDir(), "secrets")
	_ = os.MkdirAll(secretDir, 0o700)
	rootPass := "RootPassImportDB11Test99"
	_ = os.WriteFile(filepath.Join(secretDir, "mariadb_root_password"), []byte(rootPass), 0o600)

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-db11-" + hex.EncodeToString(rnd[:])
	cname := project + "-mariadb"

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanCancel()
		_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "rm", "-f", cname)
	})

	if _, err := execx.Run(ctx, execx.Options{}, "docker", "run", "-d",
		"--name", cname,
		"--label", "dev.woodev.managed=true",
		"--label", "com.docker.compose.project="+project,
		"--label", "com.docker.compose.service=mariadb",
		"-e", "MARIADB_ROOT_PASSWORD="+rootPass,
		"mariadb:11.4",
	); err != nil {
		t.Fatalf("start mariadb: %v", err)
	}

	mgr := NewManager(paths, project, dock)
	deadline := time.Now().Add(45 * time.Second)
	for {
		if err := mgr.ProvisionSiteDB(ctx, "wp_import_shop", "u_import_shop", "SitePassImport12345678"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("mariadb did not become ready in time")
		}
		time.Sleep(500 * time.Millisecond)
	}

	// Seed original production data in wp_import_shop.
	if _, err := mgr.execRootSQL(ctx,
		"USE `wp_import_shop`; CREATE TABLE posts (id INT PRIMARY KEY, title VARCHAR(200)); INSERT INTO posts VALUES (1, 'Original Production V1');",
	); err != nil {
		t.Fatalf("seed original data: %v", err)
	}

	// 1. MANDATORY AC: Import broken SQL dump (syntax error on line 3) -> MUST fail with line error AND leave Original Production V1 intact!
	brokenSQL := filepath.Join(ws, "broken.sql")
	if err := os.WriteFile(brokenSQL, []byte(
		"CREATE TABLE posts (id INT PRIMARY KEY, title VARCHAR(200));\n"+
			"INSERT INTO posts VALUES (1, 'Partial Corrupt');\n"+
			"THIS IS BROKEN SQL SYNTAX ON LINE 3;\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	safety1 := filepath.Join(ws, "backups", "safety-1.sql.gz")
	_, err := mgr.ImportSQLSafe(ctx, "wp_import_shop", "u_import_shop", brokenSQL, safety1, nil)
	if err == nil {
		t.Fatal("expected error importing broken SQL dump")
	}
	if !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("expected error message mentioning 'line 3', got: %v", err)
	}
	// Safety backup must exist, and original DB must still contain 'Original Production V1'!
	if _, err := os.Stat(safety1); err != nil {
		t.Fatalf("expected safety backup created before broken import: %v", err)
	}
	out1, err := mgr.execRootSQL(ctx, "SELECT title FROM `wp_import_shop`.posts WHERE id = 1;")
	if err != nil || !strings.Contains(out1, "Original Production V1") {
		t.Fatalf("original DB damaged by failed import! err=%v out=%q", err, out1)
	}
	// Verify zero leftover wp_imp_* temp DBs!
	dbsOut, _ := mgr.execRootSQL(ctx, "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME LIKE 'wp\\_imp\\_%';")
	for _, line := range strings.Split(strings.TrimSpace(dbsOut), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "wp_imp_") {
			t.Fatalf("leftover temporary import database found: %q", line)
		}
	}

	// 2. Valid `.sql.gz` import with Vietnamese + emoji utf8mb4 -> atomic RENAME TABLE swap!
	goodGZ := filepath.Join(ws, "good.sql.gz")
	gf, err := os.Create(goodGZ)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(gf)
	_, _ = gw.Write([]byte(
		"CREATE TABLE posts (id INT PRIMARY KEY, title VARCHAR(200)) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\n" +
			"INSERT INTO posts VALUES (1, 'Cửa hàng Tiếng Việt 🚀 Imported V2');\n",
	))
	_ = gw.Close()
	_ = gf.Close()

	safety2 := filepath.Join(ws, "backups", "safety-2.sql.gz")
	sum2, err := mgr.ImportSQLSafe(ctx, "wp_import_shop", "u_import_shop", goodGZ, safety2, nil)
	if err != nil {
		t.Fatalf("ImportSQLSafe(good.sql.gz): %v", err)
	}
	if sum2.Strategy != "atomic_rename" || sum2.TablesImported != 1 {
		t.Fatalf("unexpected import summary: %+v", sum2)
	}
	out2, err := mgr.execRootSQL(ctx, "SELECT title FROM `wp_import_shop`.posts WHERE id = 1;")
	if err != nil || !strings.Contains(out2, "Cửa hàng Tiếng Việt 🚀 Imported V2") {
		t.Fatalf("expected imported utf8mb4 row, err=%v out=%q", err, out2)
	}

	// 3. Valid SQL dump containing a VIEW -> fallback strategy preserves view cleanly!
	viewSQL := filepath.Join(ws, "with-view.sql")
	if err := os.WriteFile(viewSQL, []byte(
		"CREATE TABLE posts (id INT PRIMARY KEY, title VARCHAR(200));\n"+
			"INSERT INTO posts VALUES (1, 'View Import V3');\n"+
			"CREATE VIEW v_posts AS SELECT id, title FROM posts;\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	safety3 := filepath.Join(ws, "backups", "safety-3.sql.gz")
	sum3, err := mgr.ImportSQLSafe(ctx, "wp_import_shop", "u_import_shop", viewSQL, safety3, nil)
	if err != nil {
		t.Fatalf("ImportSQLSafe(with-view.sql): %v", err)
	}
	if sum3.Strategy != "backup_and_reimport" {
		t.Fatalf("expected backup_and_reimport for dump with VIEW, got %+v", sum3)
	}
	out3, err := mgr.execRootSQL(ctx, "SELECT title FROM `wp_import_shop`.v_posts WHERE id = 1;")
	if err != nil || !strings.Contains(out3, "View Import V3") {
		t.Fatalf("expected imported VIEW query to return View Import V3, err=%v out=%q", err, out3)
	}
}

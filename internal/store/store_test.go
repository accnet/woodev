package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/accnet/woodev/internal/core"
)

func TestOpenMigrateIdempotentAndPermissions(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "state", "woodev.db")

	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 1: %v", err)
	}
	ver, err := st.SchemaVersion(ctx)
	if err != nil || ver != 2 {
		t.Fatalf("SchemaVersion = %d, err=%v, want 2", ver, err)
	}
	info, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("DB mode = %o, want 0600", perm)
	}
	var journalMode string
	if err := st.Writer().QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Second open must not re-run migration 1 or create unnecessary backup.
	st2, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 2: %v", err)
	}
	defer func() { _ = st2.Close() }()
	ver2, err := st2.SchemaVersion(ctx)
	if err != nil || ver2 != 2 {
		t.Fatalf("SchemaVersion after reopen = %d, err=%v", ver2, err)
	}
	backups, _ := filepath.Glob(dbPath + ".bak-*")
	if len(backups) != 0 {
		t.Errorf("unexpected backup created when no migrations pending: %v", backups)
	}
}

func TestPreMigrationBackupCreatedOnUpgrade(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "state", "woodev.db")

	// Initial v1 open
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open v1: %v", err)
	}
	if _, err := st.Writer().ExecContext(ctx, "INSERT INTO settings(key, value, updated_at) VALUES ('k', 'v', 'now')"); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	// Upgrade with a future v999 migration in a test FS -> must create backup file!
	v1Raw, err := embeddedMigrations.ReadFile("migrations/001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	v2Raw, err := embeddedMigrations.ReadFile("migrations/002_site_php_settings.sql")
	if err != nil {
		t.Fatal(err)
	}
	testFS := fstest.MapFS{
		"migrations/001_initial.sql":           {Data: v1Raw},
		"migrations/002_site_php_settings.sql": {Data: v2Raw},
		"migrations/999_extra.sql":             {Data: []byte("ALTER TABLE settings ADD COLUMN note TEXT NOT NULL DEFAULT '';")},
	}
	st2, err := openWithMigrations(ctx, dbPath, testFS, "migrations")
	if err != nil {
		t.Fatalf("Open v999: %v", err)
	}
	defer func() { _ = st2.Close() }()

	ver, _ := st2.SchemaVersion(ctx)
	if ver != 999 {
		t.Fatalf("SchemaVersion = %d, want 999", ver)
	}
	backups, _ := filepath.Glob(dbPath + ".bak-*")
	if len(backups) != 1 {
		t.Fatalf("expected 1 pre-migration backup, found %d: %v", len(backups), backups)
	}
	bInfo, _ := os.Stat(backups[0])
	if bInfo.Mode().Perm() != 0o600 {
		t.Errorf("backup perm = %o, want 0600", bInfo.Mode().Perm())
	}
}

func TestCorruptDatabaseReportsClearError(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "state", "woodev.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath, []byte("THIS IS NOT A VALID SQLITE FILE 1234567890"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Open(ctx, dbPath)
	if err == nil {
		t.Fatal("expected error opening corrupt DB")
	}
	if !errors.Is(err, core.ErrExternal) {
		t.Errorf("expected ErrExternal, got %v", err)
	}
	payload := core.ToErrorPayload(err)
	if !strings.Contains(strings.ToLower(payload.Message), "corrupt") || !strings.Contains(payload.Hint, ".bak-") {
		t.Errorf("expected clear corrupt message + backup restore hint, got %+v", payload)
	}
}

func TestConcurrentReadsDuringWrites(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "state", "woodev.db")

	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	var wg sync.WaitGroup
	errCh := make(chan error, 20)

	// Writer goroutine performing 50 inserts
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 50 {
			_, err := st.Writer().ExecContext(ctx,
				"INSERT INTO activity(actor, action, summary, created_at) VALUES (?, ?, ?, ?)",
				"test", "write", fmt.Sprintf("item-%d", i), time.Now().UTC().Format(time.RFC3339Nano),
			)
			if err != nil {
				errCh <- fmt.Errorf("write %d: %w", i, err)
				return
			}
		}
	}()

	// 4 concurrent reader goroutines polling while writes happen
	for r := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 50 {
				var count int
				if err := st.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM activity").Scan(&count); err != nil {
					errCh <- fmt.Errorf("reader %d: %w", id, err)
					return
				}
			}
		}(r)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrency error: %v", err)
	}

	var finalCount int
	if err := st.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM activity").Scan(&finalCount); err != nil {
		t.Fatal(err)
	}
	if finalCount != 50 {
		t.Errorf("finalCount = %d, want 50", finalCount)
	}
}

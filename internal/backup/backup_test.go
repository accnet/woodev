package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/store"
)

type fakeDBExporter struct {
	payload string
	delay   time.Duration
}

func (f *fakeDBExporter) ExportSQLGzip(ctx context.Context, _ string, dstPath string) error {
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	out, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	gz := gzip.NewWriter(out)
	if _, err := gz.Write([]byte(f.payload)); err != nil {
		return err
	}
	return gz.Close()
}

func openTestBackupManager(t *testing.T, exp DBExporter) (*Manager, *Repository, string) {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(root, "woodev.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	backupsDir := filepath.Join(root, "backups")
	repo := NewRepository(st)
	return NewManager(backupsDir, repo, exp), repo, root
}

func TestCreateVerifyTamperAndExternalMountExclusion(t *testing.T) {
	mgr, _, root := openTestBackupManager(t, &fakeDBExporter{payload: "CREATE TABLE wp_options(id INT);\n"})

	// Create a fake external host repo outside the site's public dir.
	extRepo := filepath.Join(root, "external-plugin-repo")
	if err := os.MkdirAll(extRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extRepo, "secret-ext.php"), []byte("<?php // external repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create site public dir with normal WP files, ephemeral cache, and symlink to external repo.
	pubDir := filepath.Join(root, "sites", "shop", "public")
	if err := os.MkdirAll(filepath.Join(pubDir, "wp-content", "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pubDir, "wp-content", "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pubDir, "index.php"), []byte("<?php echo 'hello';\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pubDir, "wp-content", "cache", "ephemeral.html"), []byte("cached"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(extRepo, filepath.Join(pubDir, "wp-content", "plugins", "my-ext")); err != nil {
		t.Fatal(err)
	}

	rec, err := mgr.CreateArchive(context.Background(), CreateOptions{
		Site: SiteSnapshot{
			Slug:       "shop",
			Domain:     "shop.localhost",
			Kind:       "woo",
			RuntimeID:  "php-8.3",
			PHPVersion: "8.3",
		},
		SitePublicDir: pubDir,
		DBName:        "wp_shop",
		Kind:          KindFull,
		WooDevVersion: "0.1.0-test",
	})
	if err != nil {
		t.Fatalf("CreateArchive: %v", err)
	}
	if !rec.Verified || !strings.HasSuffix(rec.FileName, ArchiveExtension) {
		t.Fatalf("unexpected record: %+v", rec)
	}
	if len(rec.Manifest.ExcludedExternalMounts) != 1 || rec.Manifest.ExcludedExternalMounts[0].TargetRel != "wp-content/plugins/my-ext" {
		t.Fatalf("expected external mount recorded in manifest, got %+v", rec.Manifest.ExcludedExternalMounts)
	}

	// VerifyArchive succeeds.
	vr, err := mgr.VerifyRecord(context.Background(), rec.ID)
	if err != nil || !vr.Valid {
		t.Fatalf("VerifyRecord: err=%v vr=%+v", err, vr)
	}

	// Extract and confirm index.php IS present, while cache and external repo are NOT copied!
	extractDir := filepath.Join(root, "extracted")
	parts, err := mgr.ExtractPartsToDir(context.Background(), rec.FilePath, extractDir)
	if err != nil {
		t.Fatalf("ExtractPartsToDir: %v", err)
	}
	restoredPub := filepath.Join(root, "restored-pub")
	if err := ExtractFilesTarGzSafe(context.Background(), parts.FilesTarGz, restoredPub); err != nil {
		t.Fatalf("ExtractFilesTarGzSafe: %v", err)
	}
	if _, err := os.Stat(filepath.Join(restoredPub, "index.php")); err != nil {
		t.Fatalf("expected index.php restored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(restoredPub, "wp-content", "cache", "ephemeral.html")); !os.IsNotExist(err) {
		t.Fatal("expected wp-content/cache excluded from backup")
	}
	if _, err := os.Lstat(filepath.Join(restoredPub, "wp-content", "plugins", "my-ext")); !os.IsNotExist(err) {
		t.Fatal("expected external mount NOT copied into backup archive")
	}

	// Tamper with archive bytes -> VerifyArchive MUST fail!
	raw, err := os.ReadFile(rec.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 0xFF
	if err := os.WriteFile(rec.FilePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyArchive(rec.FilePath); err == nil {
		t.Fatal("expected VerifyArchive to reject tampered archive")
	}
}

func TestCancelMidBackupLeavesZeroCorruptArchives(t *testing.T) {
	mgr, _, root := openTestBackupManager(t, &fakeDBExporter{payload: "SELECT 1;", delay: 2 * time.Second})
	pubDir := filepath.Join(root, "pub")
	_ = os.MkdirAll(pubDir, 0o755)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	if _, err := mgr.CreateArchive(ctx, CreateOptions{
		Site:          SiteSnapshot{Slug: "cancel-site", Domain: "cancel-site.localhost", Kind: "wp", RuntimeID: "php-8.3"},
		SitePublicDir: pubDir,
		DBName:        "wp_cancel",
		Kind:          KindFull,
	}); err == nil {
		t.Fatal("expected cancelled backup to return error")
	}

	// Verify zero .woodev.tar.gz AND zero .tmp-* files exist in backups/cancel-site!
	siteDir := filepath.Join(mgr.BackupsDir(), "cancel-site")
	entries, _ := os.ReadDir(siteDir)
	for _, e := range entries {
		t.Fatalf("unexpected leftover file after cancelled backup: %s", e.Name())
	}
}

func TestRetentionAndSafeManifestDelete(t *testing.T) {
	mgr, repo, root := openTestBackupManager(t, &fakeDBExporter{payload: "SELECT 1;\n"})
	pubDir := filepath.Join(root, "pub")
	_ = os.MkdirAll(pubDir, 0o755)
	_ = os.WriteFile(filepath.Join(pubDir, "a.txt"), []byte("hello"), 0o644)

	for i := 0; i < 4; i++ {
		_, err := mgr.CreateArchive(context.Background(), CreateOptions{
			Site:          SiteSnapshot{Slug: "ret-site", Domain: "ret-site.localhost", Kind: "wp", RuntimeID: "php-8.3"},
			SitePublicDir: pubDir,
			DBName:        "wp_ret",
			Kind:          KindDB,
		})
		if err != nil {
			t.Fatalf("CreateArchive %d: %v", i, err)
		}
		time.Sleep(15 * time.Millisecond)
	}

	pruned, err := mgr.EnforceRetention(context.Background(), "ret-site", 2)
	if err != nil {
		t.Fatalf("EnforceRetention: %v", err)
	}
	if pruned != 2 {
		t.Fatalf("expected 2 pruned, got %d", pruned)
	}
	remaining, err := repo.List(context.Background(), "ret-site")
	if err != nil || len(remaining) != 2 {
		t.Fatalf("expected 2 remaining, got %d (err=%v)", len(remaining), err)
	}

	// Safety test (BKP-04): refuse to delete a non-WooDev file inside backups/!
	userFile := filepath.Join(mgr.BackupsDir(), "ret-site", "important-user-notes.txt")
	if err := os.WriteFile(userFile, []byte("do not delete"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.safeDeleteArchiveFile(userFile); err == nil {
		t.Fatal("expected safeDeleteArchiveFile to refuse deleting file without WooDev manifest.json")
	}
	if _, err := os.Stat(userFile); err != nil {
		t.Fatal("user file should still exist on disk")
	}

	// Safety test: refuse to delete file outside backupsDir!
	outsideFile := filepath.Join(root, "outside.tar.gz")
	_ = os.WriteFile(outsideFile, []byte("nope"), 0o644)
	if err := mgr.safeDeleteArchiveFile(outsideFile); err == nil {
		t.Fatal("expected safeDeleteArchiveFile to refuse path outside backupsDir")
	}
}

func TestExtractFilesTarGzRejectsTarSlip(t *testing.T) {
	dir := t.TempDir()
	evilTar := filepath.Join(dir, "evil.tar.gz")
	f, err := os.Create(evilTar)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "../escaped.txt", Mode: 0o644, Size: 4})
	_, _ = tw.Write([]byte("evil"))
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()

	if err := ExtractFilesTarGzSafe(context.Background(), evilTar, filepath.Join(dir, "dest")); err == nil {
		t.Fatal("expected ExtractFilesTarGzSafe to reject ../escaped.txt TarSlip")
	}
}

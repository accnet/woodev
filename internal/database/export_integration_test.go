//go:build integration

package database

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
)

func TestStreamingExportSQLGzipAndCancelCleanup(t *testing.T) {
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
	rootPass := "RootPassStreamDB10Test99"
	_ = os.WriteFile(filepath.Join(secretDir, "mariadb_root_password"), []byte(rootPass), 0o600)

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-db10-" + hex.EncodeToString(rnd[:])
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

	// Wait for MariaDB readiness.
	deadline := time.Now().Add(45 * time.Second)
	for {
		if err := mgr.ProvisionSiteDB(ctx, "wp_stream_shop", "u_stream_shop", "SitePassStream12345678"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("mariadb did not become ready in time")
		}
		time.Sleep(500 * time.Millisecond)
	}

	// Insert sample data.
	if _, err := mgr.execRootSQL(ctx,
		"USE `wp_stream_shop`; CREATE TABLE items (id INT PRIMARY KEY, title VARCHAR(120)); INSERT INTO items VALUES (1, 'WooDev Streaming Export Row');",
	); err != nil {
		t.Fatalf("seed sample table: %v", err)
	}

	// 1. Stream export to file with progress callback.
	outDir, err := mgr.SiteDBBackupsDir("stream-shop")
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(outDir, "stream-shop-db-test.sql.gz")
	var progressCalls int
	sum, err := mgr.ExportSQLGzipToFile(ctx, "wp_stream_shop", dst, func(raw int64) {
		if raw > 0 {
			progressCalls++
		}
	})
	if err != nil {
		t.Fatalf("ExportSQLGzipToFile: %v", err)
	}
	if sum.RawBytes == 0 || sum.CompressedBytes == 0 || progressCalls == 0 {
		t.Fatalf("unexpected export summary: %+v progressCalls=%d", sum, progressCalls)
	}

	// Verify gzip decompresses cleanly and contains seeded SQL row.
	f, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	raw, err := io.ReadAll(gz)
	_ = gz.Close()
	_ = f.Close()
	if err != nil || !strings.Contains(string(raw), "WooDev Streaming Export Row") {
		t.Fatalf("decompressed SQL missing expected row (err=%v len=%d)", err, len(raw))
	}

	// Verify ListSiteDBExports sees the file.
	listed, err := mgr.ListSiteDBExports("stream-shop")
	if err != nil || len(listed) != 1 || listed[0].FileName != "stream-shop-db-test.sql.gz" {
		t.Fatalf("ListSiteDBExports unexpected: %+v err=%v", listed, err)
	}

	// 2. Cancelled context leaves zero partial or .tmp files!
	cancelCtx, cancelNow := context.WithCancel(ctx)
	cancelNow()
	cancelDst := filepath.Join(outDir, "cancelled.sql.gz")
	if _, err := mgr.ExportSQLGzipToFile(cancelCtx, "wp_stream_shop", cancelDst, nil); err == nil {
		t.Fatal("expected error on cancelled export")
	}
	if _, err := os.Stat(cancelDst); !os.IsNotExist(err) {
		t.Fatalf("expected cancelled export file not created, stat err=%v", err)
	}
	tmps, _ := filepath.Glob(filepath.Join(outDir, "*.tmp-*"))
	if len(tmps) != 0 {
		t.Fatalf("expected zero leftover .tmp files after cancel, found %v", tmps)
	}
}

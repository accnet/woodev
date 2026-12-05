//go:build integration

package database

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
)

func TestDBStatsAndResetWithSafetyBackup(t *testing.T) {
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
	rootPass := "RootPassOpsDB12Test999"
	_ = os.WriteFile(filepath.Join(secretDir, "mariadb_root_password"), []byte(rootPass), 0o600)

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-db12-" + hex.EncodeToString(rnd[:])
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
		if err := mgr.ProvisionSiteDB(ctx, "wp_reset_shop", "u_reset_shop", "SitePassReset123456789"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("mariadb did not become ready")
		}
		time.Sleep(500 * time.Millisecond)
	}

	// Seed 2 tables.
	if _, err := mgr.execRootSQL(ctx,
		"USE `wp_reset_shop`; CREATE TABLE t1 (id INT PRIMARY KEY, v VARCHAR(100)); CREATE TABLE t2 (id INT PRIMARY KEY); INSERT INTO t1 VALUES (1, 'hello');",
	); err != nil {
		t.Fatal(err)
	}

	stBefore, err := mgr.Stats(ctx, "wp_reset_shop")
	if err != nil || stBefore.TableCount != 2 || stBefore.SizeBytes <= 0 {
		t.Fatalf("Stats before reset unexpected: %+v err=%v", stBefore, err)
	}

	// Reset DB -> creates safety backup and drops all tables!
	safetyPath := filepath.Join(ws, "backups", "pre-reset.sql.gz")
	if err := mgr.ResetSiteDB(ctx, "wp_reset_shop", "u_reset_shop", safetyPath); err != nil {
		t.Fatalf("ResetSiteDB: %v", err)
	}
	if _, err := os.Stat(safetyPath); err != nil {
		t.Fatalf("expected pre-reset safety backup at %s: %v", safetyPath, err)
	}
	stAfter, err := mgr.Stats(ctx, "wp_reset_shop")
	if err != nil || stAfter.TableCount != 0 {
		t.Fatalf("expected 0 tables after reset, got %+v err=%v", stAfter, err)
	}
}

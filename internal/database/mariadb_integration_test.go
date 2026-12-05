//go:build integration

package database

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
)

func randHex3() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func TestMariaDBProvisioningIsolationAndDropRealContainer(t *testing.T) {
	ctx := context.Background()
	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}
	comp := docker.NewComposeRunner()

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	project := "woodev-test-gemini-db01-" + randHex3()

	secretsDir := filepath.Join(paths.StateDir(), "secrets")
	_ = os.MkdirAll(secretsDir, 0o700)
	_ = os.MkdirAll(paths.ComposeDir(), 0o750)
	_ = os.WriteFile(filepath.Join(secretsDir, "mariadb_root_password"), []byte("rootsecretpass123456\n"), 0o644)

	composeYAML := fmt.Sprintf(`name: %q
services:
  mariadb:
    image: "mariadb:11.4"
    labels:
      dev.woodev.managed: "true"
      dev.woodev.project: %q
      dev.woodev.service: "mariadb"
    environment:
      MARIADB_ROOT_PASSWORD_FILE: "/run/woodev-secrets/mariadb_root_password"
    volumes:
      - "%s:/run/woodev-secrets:ro"
    healthcheck:
      test: ["CMD", "healthcheck.sh", "--connect", "--innodb_initialized"]
      interval: 2s
      timeout: 3s
      retries: 30
`, project, project, secretsDir)
	_ = os.WriteFile(paths.ComposeFile(), []byte(composeYAML), 0o640)
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = comp.Down(cleanCtx, project, paths.ComposeFile(), true)
	})

	if err := comp.Up(ctx, project, paths.ComposeFile(), true); err != nil {
		t.Fatalf("compose up mariadb: %v", err)
	}

	mgr := NewManager(paths, project, dock)
	passA := "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4"
	passB := "99887766554433221100aabbccddeeff"

	// 1. Provision Site A (twice -> idempotent!) and Site B
	if err := mgr.ProvisionSiteDB(ctx, "wp_site_a", "u_site_a", passA); err != nil {
		t.Fatalf("ProvisionSiteDB site_a #1: %v", err)
	}
	if err := mgr.ProvisionSiteDB(ctx, "wp_site_a", "u_site_a", passA); err != nil {
		t.Fatalf("ProvisionSiteDB site_a #2 (idempotent): %v", err)
	}
	if err := mgr.ProvisionSiteDB(ctx, "wp_site_b", "u_site_b", passB); err != nil {
		t.Fatalf("ProvisionSiteDB site_b: %v", err)
	}

	// Find container ID to test user isolation directly as u_site_a
	list, err := dock.ListContainers(ctx, project)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListContainers: %+v err=%v", list, err)
	}
	cid := list[0].ID

	// 2. u_site_a CAN create & query its own table in wp_site_a
	resOwn, err := dock.Exec(ctx, cid, docker.ExecConfig{
		User:  "0:0",
		Env:   []string{"MYSQL_PWD=" + passA},
		Cmd:   []string{"mariadb", "-u", "u_site_a", "wp_site_a", "-N", "-B"},
		Stdin: strings.NewReader("CREATE TABLE t1 (v VARCHAR(32)); INSERT INTO t1 VALUES ('hello-a'); SELECT v FROM t1;\n"),
	})
	if err != nil || resOwn.ExitCode != 0 || strings.TrimSpace(resOwn.Stdout) != "hello-a" {
		t.Fatalf("u_site_a own DB failed: res=%+v err=%v", resOwn, err)
	}

	// 3. u_site_a MUST BE DENIED access to wp_site_b!
	resCross, err := dock.Exec(ctx, cid, docker.ExecConfig{
		User:  "0:0",
		Env:   []string{"MYSQL_PWD=" + passA},
		Cmd:   []string{"mariadb", "-u", "u_site_a", "wp_site_b", "-e", "SELECT 1;"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resCross.ExitCode == 0 {
		t.Fatalf("CROSS-SITE DB ISOLATION BREACH: u_site_a accessed wp_site_b! stdout=%s", resCross.Stdout)
	}

	// 4. ExportSQLGzip produces valid gzipped SQL containing 'hello-a'
	exportPath := filepath.Join(paths.BackupsDir(), "site-a-predelete.sql.gz")
	if err := mgr.ExportSQLGzip(ctx, "wp_site_a", exportPath); err != nil {
		t.Fatalf("ExportSQLGzip: %v", err)
	}
	f, err := os.Open(exportPath)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	sqlDump, _ := io.ReadAll(gz)
	_ = gz.Close()
	_ = f.Close()
	if !strings.Contains(string(sqlDump), "hello-a") {
		t.Errorf("exported gzip SQL missing row 'hello-a'")
	}

	// 5. DropSiteDB cleanly drops wp_site_a and u_site_a (and is idempotent on 2nd call)
	if err := mgr.DropSiteDB(ctx, "wp_site_a", "u_site_a"); err != nil {
		t.Fatalf("DropSiteDB #1: %v", err)
	}
	if err := mgr.DropSiteDB(ctx, "wp_site_a", "u_site_a"); err != nil {
		t.Fatalf("DropSiteDB #2 (idempotent): %v", err)
	}
}

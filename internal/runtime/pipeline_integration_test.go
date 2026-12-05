//go:build integration

package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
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

func TestPoolApplyPipelineAndRollbackRealFPMContainer(t *testing.T) {
	ctx := context.Background()
	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}
	comp := docker.NewComposeRunner()

	art, err := RenderBuildContext("8.3")
	if err != nil {
		t.Fatal(err)
	}
	img := art.ImageTag
	if ok, _ := dock.ImageExists(ctx, img); !ok {
		img = "php:8.3-fpm"
	}

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	project := "woodev-test-gemini-rt03-" + randHex3()

	poolsDir := filepath.Join(paths.PHPDir(), "php-8.3", "pools")
	confDir := filepath.Join(paths.PHPDir(), "php-8.3", "conf")
	for _, d := range []string{
		paths.ComposeDir(), poolsDir, confDir,
		filepath.Join(paths.SitesDir(), "site-a", "public"),
		filepath.Join(paths.SitesDir(), "site-a", "logs"),
		filepath.Join(paths.SitesDir(), "site-a", "tmp"),
	} {
		_ = os.MkdirAll(d, 0o755)
	}
	_ = os.WriteFile(filepath.Join(poolsDir, "00-global.conf"), []byte("[global]\ndaemonize = no\nerror_log = /proc/self/fd/2\n"), 0o644)
	_ = os.WriteFile(filepath.Join(poolsDir, "01-default.conf"), []byte("[default]\nuser = www-data\ngroup = www-data\nlisten = /run/woodev-fpm/default.sock\npm = ondemand\npm.max_children = 2\n"), 0o644)

	composeYAML := fmt.Sprintf(`name: %q
services:
  php-8.3:
    image: %q
    command: ["php-fpm", "-F"]
    labels:
      dev.woodev.managed: "true"
      dev.woodev.project: %q
      dev.woodev.service: "php-8.3"
    volumes:
      - "%s:/srv/sites"
      - "%s:/usr/local/etc/php-fpm.d:ro"
      - "%s:/etc/woodev-php:ro"
      - "fpm_socks:/run/woodev-fpm"
volumes:
  fpm_socks:
    labels:
      dev.woodev.managed: "true"
      dev.woodev.project: %q
`, project, img, project, paths.SitesDir(), poolsDir, confDir, project)
	_ = os.WriteFile(paths.ComposeFile(), []byte(composeYAML), 0o640)
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = comp.Down(cleanCtx, project, paths.ComposeFile(), true)
	})

	if err := comp.Up(ctx, project, paths.ComposeFile(), false); err != nil {
		t.Fatalf("compose up: %v", err)
	}

	mgr := NewPoolManager(paths, project, dock)

	// 1. Apply valid Site A pool -> USR2 reloads cleanly and Unix socket appears!
	if err := mgr.ApplyPool(ctx, PoolSpec{Slug: "site-a", RuntimeID: "php-8.3", UID: 20001}); err != nil {
		t.Fatalf("ApplyPool site-a: %v", err)
	}
	origA, _ := os.ReadFile(filepath.Join(poolsDir, "site-a.conf"))

	// 2. Apply intentionally broken Site B pool -> php-fpm -t rejects it, rolls back (removes site-b.conf), Site A stays intact!
	if err := mgr.applyPoolBytes(ctx, "php-8.3", "site-b", 20002, []byte("[site_b]\nnot_a_valid_directive = boom\n")); err == nil {
		t.Fatal("expected broken pool for site-b to fail")
	}
	if mgr.PoolExists("php-8.3", "site-b") {
		t.Error("broken site-b.conf was not removed on rollback")
	}

	// Verify Site A pool config & socket still healthy after site-b failure!
	if err := mgr.applyPoolBytes(ctx, "php-8.3", "site-a", 20001, []byte("[site_a]\nbroken_override = true\n")); err == nil {
		t.Fatal("expected broken update to site-a to fail")
	}
	afterRollbackA, _ := os.ReadFile(filepath.Join(poolsDir, "site-a.conf"))
	if string(afterRollbackA) != string(origA) {
		t.Fatal("site-a.conf was NOT restored after broken update")
	}
	cid, err := mgr.findRunningContainer(ctx, "php-8.3")
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.waitForSocket(ctx, cid, SocketPath("php-8.3", "site-a")); err != nil {
		t.Fatalf("site-a socket disrupted after bad config rollback: %v", err)
	}

	// 3. RemovePool cleans up site-a cleanly
	if err := mgr.RemovePool(ctx, "php-8.3", "site-a"); err != nil {
		t.Fatalf("RemovePool site-a: %v", err)
	}
	if mgr.PoolExists("php-8.3", "site-a") {
		t.Error("site-a.conf still exists after RemovePool")
	}
}

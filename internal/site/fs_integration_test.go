//go:build integration

package site

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
)

func TestSitePermissionsAndCrossSiteIsolationRealFPMContainer(t *testing.T) {
	ctx := context.Background()
	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}
	comp := docker.NewComposeRunner()

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	if err := os.MkdirAll(paths.SitesDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.ComposeDir(), 0o750); err != nil {
		t.Fatal(err)
	}

	// Prepare Site A (UID 20001) and Site B (UID 20002)
	dirA, err := PrepareSiteDir(ctx, paths, "site-a", 20001)
	if err != nil {
		t.Fatal(err)
	}
	dirB, err := PrepareSiteDir(ctx, paths, "site-b", 20002)
	if err != nil {
		t.Fatal(err)
	}
	secretB := filepath.Join(dirB, "public", "wp-config.php")
	if err := os.WriteFile(secretB, []byte("<?php define('DB_PASSWORD','secret-b');"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := FixPermissions(ctx, paths, "site-b", 20002, nil, ""); err != nil {
		t.Fatal(err)
	}

	// Create an external directory outside workspace and place a symlink inside site-a/public pointing to it (safety test!)
	externalDir := t.TempDir()
	externalFile := filepath.Join(externalDir, "keep-me.txt")
	if err := os.WriteFile(externalFile, []byte("external-repo-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(externalDir, filepath.Join(dirA, "public", "ext-link")); err != nil {
		t.Fatal(err)
	}

	// Start isolated php:8.3-fpm container mounting paths.SitesDir() -> /srv/sites
	project := "woodev-test-gemini-fs01-" + randomHex(3)
	composeYAML := fmt.Sprintf(`name: %q
services:
  php:
    image: "php:8.3-fpm"
    command: ["php-fpm", "-F"]
    labels:
      dev.woodev.managed: "true"
      dev.woodev.project: %q
      dev.woodev.service: "php"
    volumes:
      - "%s:/srv/sites"
`, project, project, paths.SitesDir())
	if err := os.WriteFile(paths.ComposeFile(), []byte(composeYAML), 0o640); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = comp.Down(cleanCtx, project, paths.ComposeFile(), true)
	})

	if err := comp.Up(ctx, project, paths.ComposeFile(), false); err != nil {
		t.Fatalf("compose up: %v", err)
	}
	list, err := dock.ListContainers(ctx, project)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListContainers: %+v err=%v", list, err)
	}
	cid := list[0].ID

	// 1. Inside PHP container as Site A (20001:20001): simulate WP plugin install with chmod 0755/0664
	res, err := dock.Exec(ctx, cid, docker.ExecConfig{
		User: "20001:20001",
		Cmd: []string{
			"php", "-r",
			`mkdir('/srv/sites/site-a/public/wp-content/plugins/woo-demo', 0775, true);
			 file_put_contents('/srv/sites/site-a/public/wp-content/plugins/woo-demo/init.php', '<?php // wp');
			 chmod('/srv/sites/site-a/public/wp-content/plugins/woo-demo/init.php', 0664);`,
		},
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("PHP site-a file creation failed: res=%+v err=%v", res, err)
	}

	// 2. Host user MUST be able to edit the file created by PHP UID 20001 (ADR-004 default ACL inheritance!)
	pluginFile := filepath.Join(dirA, "public", "wp-content", "plugins", "woo-demo", "init.php")
	if err := os.WriteFile(pluginFile, []byte("<?php // edited from host IDE!\n"), 0o664); err != nil {
		t.Fatalf("host user could not edit PHP-created file: %v", err)
	}

	// 3. Cross-site isolation: Site A (20001:20001) MUST NOT be able to read OR write Site B (20002)!
	readB, err := dock.Exec(ctx, cid, docker.ExecConfig{
		User: "20001:20001",
		Cmd:  []string{"php", "-r", `echo @file_get_contents('/srv/sites/site-b/public/wp-config.php') === false ? 'DENIED' : 'LEAKED';`},
	})
	if err != nil || strings.TrimSpace(readB.Stdout) != "DENIED" {
		t.Fatalf("cross-site read was NOT blocked! res=%+v err=%v", readB, err)
	}
	writeB, err := dock.Exec(ctx, cid, docker.ExecConfig{
		User: "20001:20001",
		Cmd:  []string{"php", "-r", `echo @file_put_contents('/srv/sites/site-b/public/pwn.php', 'x') === false ? 'DENIED' : 'LEAKED';`},
	})
	if err != nil || strings.TrimSpace(writeB.Stdout) != "DENIED" {
		t.Fatalf("cross-site write was NOT blocked! res=%+v err=%v", writeB, err)
	}

	// 4. UnlockAndRemoveSiteDir deletes Site A (including PHP-owned subdirs) WITHOUT touching external symlink target!
	if err := UnlockAndRemoveSiteDir(ctx, paths, "site-a", dock, cid); err != nil {
		t.Fatalf("UnlockAndRemoveSiteDir failed: %v", err)
	}
	if _, err := os.Stat(dirA); !os.IsNotExist(err) {
		t.Fatalf("expected site-a removed, stat err=%v", err)
	}
	if raw, err := os.ReadFile(externalFile); err != nil || string(raw) != "external-repo-data" {
		t.Fatalf("external symlink target was modified or deleted! err=%v data=%q", err, string(raw))
	}
}

//go:build integration

package app

import (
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
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web"
)

// TestRedisObjectCacheAndCrossSiteFlushIsolation verifies RDS-02 (object cache enable/disable/flush/stats)
// and RDS-03 mandatory isolation scenario (clearing cache via Panel FLUSHDB or WP-CLI `wp cache flush`
// on site A NEVER affects site B's cached objects!).
func TestRedisObjectCacheAndCrossSiteFlushIsolation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)

	// Reuse cached WordPress archive when present on host.
	if st, err := os.Stat("/tmp/woodev-test-wp-latest.zip"); err == nil && st.Size() > 1000000 {
		dstDir := filepath.Join(ws, "cache", "wp", "latest")
		_ = os.MkdirAll(dstDir, 0o755)
		if in, err := os.Open("/tmp/woodev-test-wp-latest.zip"); err == nil {
			if out, err := os.Create(filepath.Join(dstDir, "wordpress.zip")); err == nil {
				_, _ = io.Copy(out, in)
				_ = out.Close()
			}
			_ = in.Close()
		}
	}

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-rds02-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "rds02-tok",
		Version:        "v0.1-rds02",
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	dCtx, dCancel := context.WithCancel(ctx)
	defer dCancel()
	doneCh := make(chan error, 1)
	go func() { doneCh <- d.Run(dCtx) }()
	t.Cleanup(func() {
		dCancel()
		<-doneCh
		d.Close()
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanCancel()
		composePath := filepath.Join(ws, "generated", "compose", "compose.yaml")
		if _, err := os.Stat(composePath); err == nil {
			_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "compose", "-p", project, "-f", composePath, "down", "-v", "--remove-orphans")
		}
	})
	time.Sleep(250 * time.Millisecond)

	// 1. Start full shared LEMP stack (with Valkey 8 ACLs).
	initID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
		AutoStart:        false,
	}, "rds02")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	waitJobDone(t, ctx, d, initID, 3*time.Minute)

	// 2. Provision two independent WordPress websites: rds-a & rds-b.
	for _, slug := range []string{"rds-a", "rds-b"} {
		jid, _, err := d.siteOrch.Create(ctx, site.CreateRequest{
			Name:         "Redis " + strings.ToUpper(slug),
			Slug:         slug,
			Kind:         site.KindWordPress,
			DomainSuffix: ".localhost",
			RuntimeID:    "php-8.3",
		}, "rds02")
		if err != nil {
			t.Fatalf("Create(%s): %v", slug, err)
		}
		waitJobDone(t, ctx, d, jobs.JobID(jid), 2*time.Minute)
	}

	// 3. Enable Redis Object Cache on BOTH sites!
	for _, slug := range []string{"rds-a", "rds-b"} {
		enID, err := d.EnableSiteRedis(ctx, slug, "rds02")
		if err != nil {
			t.Fatalf("EnableSiteRedis(%s): %v", slug, err)
		}
		waitJobDone(t, ctx, d, enID, 3*time.Minute)
	}

	// Helper to run `wp eval` inside site container strictly as site UID and capture stdout.
	wpEval := func(slug, phpExpr string) string {
		t.Helper()
		s, err := d.siteRepo.GetBySlug(ctx, slug)
		if err != nil {
			t.Fatal(err)
		}
		list, err := dock.ListContainers(ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		var cid string
		for _, c := range list {
			if c.Labels[docker.ServiceLabelKey] == s.RuntimeID && c.State == "running" {
				cid = c.ID
				break
			}
		}
		home := fmt.Sprintf("/srv/sites/%s/tmp", slug)
		res, err := dock.Exec(ctx, cid, docker.ExecConfig{
			User:       fmt.Sprintf("%d:%d", s.UID, s.UID),
			WorkingDir: fmt.Sprintf("/srv/sites/%s/public", slug),
			Env:        []string{"HOME=" + home, "WP_CLI_CACHE_DIR=" + home + "/.wp-cli/cache"},
			Cmd:        []string{"wp", "eval", phpExpr},
		})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("wp eval on %s failed: err=%v exit=%d stdout=%q stderr=%q", slug, err, res.ExitCode, res.Stdout, res.Stderr)
		}
		return strings.TrimSpace(res.Stdout)
	}

	// 4. Write distinct sentinel values into WP Object Cache of rds-a and rds-b.
	wpEval("rds-a", `wp_cache_set('woodev_sentinel', 'VAL_A', 'woodev_grp'); echo wp_cache_get('woodev_sentinel', 'woodev_grp');`)
	wpEval("rds-b", `wp_cache_set('woodev_sentinel', 'VAL_B', 'woodev_grp'); echo wp_cache_get('woodev_sentinel', 'woodev_grp');`)

	if got := wpEval("rds-a", `var_export(wp_cache_get('woodev_sentinel', 'woodev_grp'));`); got != "'VAL_A'" {
		t.Fatalf("rds-a sentinel = %s, want 'VAL_A'", got)
	}
	if got := wpEval("rds-b", `var_export(wp_cache_get('woodev_sentinel', 'woodev_grp'));`); got != "'VAL_B'" {
		t.Fatalf("rds-b sentinel = %s, want 'VAL_B'", got)
	}

	// Verify GetSiteRedisStats shows non-zero keys for both sites.
	stA, err := d.GetSiteRedisStats(ctx, "rds-a")
	if err != nil || !stA.Connected || stA.KeyCount == 0 {
		t.Fatalf("rds-a Redis stats unexpected: %+v err=%v", stA, err)
	}
	stB, err := d.GetSiteRedisStats(ctx, "rds-b")
	if err != nil || !stB.Connected || stB.KeyCount == 0 {
		t.Fatalf("rds-b Redis stats unexpected: %+v err=%v", stB, err)
	}

	// 5. MANDATORY RDS-03 ISOLATION CHECK #1: Panel FlushSiteRedis("rds-a") -> clears rds-a ONLY; rds-b MUST stay intact!
	if err := d.FlushSiteRedis(ctx, "rds-a"); err != nil {
		t.Fatalf("FlushSiteRedis(rds-a): %v", err)
	}
	if got := wpEval("rds-a", `var_export(wp_cache_get('woodev_sentinel', 'woodev_grp'));`); got != "false" {
		t.Fatalf("expected rds-a sentinel cleared after Panel flush, got %s", got)
	}
	if got := wpEval("rds-b", `var_export(wp_cache_get('woodev_sentinel', 'woodev_grp'));`); got != "'VAL_B'" {
		t.Fatalf("CROSS-SITE CACHE LEAK! rds-b lost its cached object after Panel flush of rds-a: got %s", got)
	}

	// 6. MANDATORY RDS-03 ISOLATION CHECK #2: WP-CLI `wp cache flush` (same path as WP Admin Flush Cache!) on rds-a -> rds-b MUST stay intact!
	wpEval("rds-a", `wp_cache_set('woodev_sentinel', 'VAL_A2', 'woodev_grp');`)
	sA, _ := d.siteRepo.GetBySlug(ctx, "rds-a")
	if err := d.runSiteWPCLI(ctx, sA, "cache", "flush"); err != nil {
		t.Fatalf("wp cache flush on rds-a: %v", err)
	}
	if got := wpEval("rds-a", `var_export(wp_cache_get('woodev_sentinel', 'woodev_grp'));`); got != "false" {
		t.Fatalf("expected rds-a sentinel cleared after `wp cache flush`, got %s", got)
	}
	if got := wpEval("rds-b", `var_export(wp_cache_get('woodev_sentinel', 'woodev_grp'));`); got != "'VAL_B'" {
		t.Fatalf("CROSS-SITE CACHE LEAK! rds-b lost its cached object after `wp cache flush` on rds-a: got %s", got)
	}

	// 7. Disable Redis Object Cache on rds-a -> object-cache.php removed, redis_enabled=false, rds-b unaffected!
	disID, err := d.DisableSiteRedis(ctx, "rds-a", "rds02")
	if err != nil {
		t.Fatalf("DisableSiteRedis(rds-a): %v", err)
	}
	waitJobDone(t, ctx, d, disID, 60*time.Second)

	sAAfter, _ := d.siteRepo.GetBySlug(ctx, "rds-a")
	if sAAfter.RedisEnabled {
		t.Fatalf("expected rds-a RedisEnabled=false after disable")
	}
	if _, err := os.Stat(filepath.Join(ws, "sites", "rds-a", "public", "wp-content", "object-cache.php")); !os.IsNotExist(err) {
		t.Fatalf("expected object-cache.php removed on disable, stat err=%v", err)
	}
	if got := wpEval("rds-b", `var_export(wp_cache_get('woodev_sentinel', 'woodev_grp'));`); got != "'VAL_B'" {
		t.Fatalf("rds-b affected when disabling Redis on rds-a: got %s", got)
	}
}

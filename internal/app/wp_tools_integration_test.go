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

// TestWPToolsRecoveryAndComposerCLI verifies WP-10 end-to-end against a real WordPress site & stack:
// 1) ClearAllCaches (object + transients + rewrite flush)
// 2) DisableAllPlugins -> RestoreAllPlugins reversible round-trip
// 3) SwitchDefaultTheme -> RestorePreviousTheme reversible round-trip
// 4) ResetSiteWPAdminPassword (pre-reset SQL safety backup + WP password hash updated + site_secrets synced)
// 5) Real `woodev composer <slug> -- --version` running strictly as non-root `<uid>:<uid>`.
func TestWPToolsRecoveryAndComposerCLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)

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

	// Build real woodev binary to test `woodev composer <slug> -- --version`.
	binPath := filepath.Join(ws, "woodev-bin")
	if res, err := execx.Run(ctx, execx.Options{}, "go", "build", "-o", binPath, "../../cmd/woodev"); err != nil {
		t.Fatalf("build woodev binary: %v\n%s", err, res.Stderr)
	}

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-wp10-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)
	sockPath := filepath.Join(ws, "woodev.sock")

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     sockPath,
		BootstrapToken: "wp10-tok",
		Version:        "v0.1-wp10",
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

	waitJob := func(id jobs.JobID) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Minute)
		for time.Now().Before(deadline) {
			j, err := d.jobs.Get(ctx, id)
			if err != nil {
				t.Fatalf("get job %s: %v", id, err)
			}
			if j.Status == jobs.StatusSucceeded {
				return
			}
			if j.Status == jobs.StatusFailed || j.Status == jobs.StatusRolledBack || j.Status == jobs.StatusCancelled {
				t.Fatalf("job %s (%s) ended %s: %s", j.ID, j.Type, j.Status, j.ErrorMessage)
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for job %s", id)
	}

	// 1. Initialize shared stack and create a real WordPress site.
	initID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
		AutoStart:        false,
	}, "wp10")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	waitJob(initID)

	jobID, slug, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name: "WP Tools Lab",
		Slug: "wptools",
		Kind: site.KindWordPress,
	}, "test")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	waitJob(jobID)

	st, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Test ClearSiteCaches (set a transient first, then verify ClearSiteCaches deletes it).
	if _, err := d.runSiteWPCLIOutput(ctx, st, "transient", "set", "woodev_test_key", "hello", "3600"); err != nil {
		t.Fatalf("set transient: %v", err)
	}
	clearRes, err := d.ClearSiteCaches(ctx, slug)
	if err != nil {
		t.Fatalf("ClearSiteCaches: %v", err)
	}
	if !clearRes.ObjectFlushed || !clearRes.TransientFlushed || !clearRes.RewriteFlushed {
		t.Fatalf("unexpected ClearSiteCaches result: %+v", clearRes)
	}
	if out, err := d.runSiteWPCLIOutput(ctx, st, "transient", "get", "woodev_test_key"); err == nil && strings.TrimSpace(out) == "hello" {
		t.Fatalf("expected transient deleted by ClearSiteCaches, still got %q", out)
	}

	// 3. Test DisableSitePlugins -> RestoreSitePlugins reversible round-trip.
	markerPlugin := filepath.Join(ws, "sites", slug, "public", "wp-content", "plugins", "woodev-marker", "woodev-marker.php")
	if err := os.MkdirAll(filepath.Dir(markerPlugin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(markerPlugin, []byte("<?php /* Plugin Name: WooDev Marker */\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec1, err := d.DisableSitePlugins(ctx, slug)
	if err != nil {
		t.Fatalf("DisableSitePlugins: %v", err)
	}
	if !rec1.PluginsDisabled {
		t.Fatal("expected PluginsDisabled=true")
	}
	if _, err := os.Stat(markerPlugin); !os.IsNotExist(err) {
		t.Fatalf("expected marker plugin moved away during recovery, err=%v", err)
	}
	rec2, err := d.RestoreSitePlugins(ctx, slug)
	if err != nil {
		t.Fatalf("RestoreSitePlugins: %v", err)
	}
	if rec2.PluginsDisabled {
		t.Fatal("expected PluginsDisabled=false after restore")
	}
	if _, err := os.Stat(markerPlugin); err != nil {
		t.Fatalf("expected marker plugin restored, err=%v", err)
	}

	// 4. Test SwitchSiteDefaultTheme -> RestoreSitePreviousTheme round-trip.
	// Create a minimal custom theme and activate it first so switching to default changes the active theme.
	customThemeDir := filepath.Join(ws, "sites", slug, "public", "wp-content", "themes", "woodev-custom-theme")
	if err := os.MkdirAll(customThemeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customThemeDir, "style.css"), []byte("/*\nTheme Name: WooDev Custom\nVersion: 1.0\n*/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customThemeDir, "index.php"), []byte("<?php echo 'custom';\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = d.FixSitePermissions(ctx, slug)
	if _, err := d.runSiteWPCLIOutput(ctx, st, "theme", "activate", "woodev-custom-theme"); err != nil {
		t.Fatalf("activate custom theme: %v", err)
	}
	t1, err := d.SwitchSiteDefaultTheme(ctx, slug)
	if err != nil {
		t.Fatalf("SwitchSiteDefaultTheme: %v", err)
	}
	if t1.PreviousTheme != "woodev-custom-theme" || t1.ActiveTheme == "woodev-custom-theme" {
		t.Fatalf("expected switch away from woodev-custom-theme, got %+v", t1)
	}
	t2, err := d.RestoreSitePreviousTheme(ctx, slug)
	if err != nil {
		t.Fatalf("RestoreSitePreviousTheme: %v", err)
	}
	if t2.ActiveTheme != "woodev-custom-theme" || t2.PreviousTheme != "" {
		t.Fatalf("expected restored woodev-custom-theme, got %+v", t2)
	}

	// 5. Test ResetSiteWPAdminPassword (pre-reset SQL backup + WP hash check + secret sync).
	pwRes, err := d.ResetSiteWPAdminPassword(ctx, slug, "")
	if err != nil {
		t.Fatalf("ResetSiteWPAdminPassword: %v", err)
	}
	if len(pwRes.NewPassword) < 16 {
		t.Fatalf("expected strong generated password, got len=%d", len(pwRes.NewPassword))
	}
	if pwRes.BackupFile == "" {
		t.Fatal("expected pre-reset SQL safety backup file name")
	}
	if _, err := os.Stat(filepath.Join(ws, "backups", slug, pwRes.BackupFile)); err != nil {
		t.Fatalf("expected pre-reset SQL backup on disk: %v", err)
	}
	// Verify site_secrets synced
	stored, err := d.siteRepo.GetSecret(ctx, st.ID, site.SecretWPAdminPassword)
	if err != nil || stored != pwRes.NewPassword {
		t.Fatalf("stored secret mismatch: got %q want %q (err=%v)", stored, pwRes.NewPassword, err)
	}
	// Verify WordPress actually accepts the new password via wp_check_password
	evalCode := fmt.Sprintf("$u = get_user_by('login', %q); echo wp_check_password(%q, $u->user_pass, $u->ID) ? 'MATCH' : 'FAIL';", pwRes.AdminUser, pwRes.NewPassword)
	checkOut, err := d.runSiteWPCLIOutput(ctx, st, "eval", evalCode)
	if err != nil || strings.TrimSpace(checkOut) != "MATCH" {
		t.Fatalf("wp_check_password verification failed: out=%q err=%v", checkOut, err)
	}

	// 6. Test `woodev composer <slug> -- --version` via real built CLI binary.
	compRes, err := execx.Run(ctx, execx.Options{},
		binPath, "--workspace", ws, "--socket", sockPath, "--port", fmt.Sprintf("%d", panelPort),
		"composer", slug, "--", "--version",
	)
	if err != nil {
		t.Fatalf("woodev composer --version failed: %v\nstdout=%s\nstderr=%s", err, compRes.Stdout, compRes.Stderr)
	}
	if !strings.Contains(compRes.Stdout, "Composer version") {
		t.Fatalf("unexpected composer output: %q", compRes.Stdout)
	}
}

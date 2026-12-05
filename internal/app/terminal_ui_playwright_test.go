//go:build integration

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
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

func TestTerminalUIPlaywrightWPCLIOptionGetHome(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	nodePath := resolvePlaywrightNodePathApp(t)

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)

	// Reuse cached WordPress archive when present on host to keep test fast.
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
	project := "woodev-test-gemini-term02-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "term02-pw-tok",
		Version:        "v0.1-test",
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

	// Wait for HTTP server readiness.
	time.Sleep(300 * time.Millisecond)

	// 1. Run onboarding init (builds/verifies php-8.3 image & starts full shared stack).
	initJobID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
		AutoStart:        false,
	}, "test")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	waitJobDone(t, ctx, d, initJobID, 3*time.Minute)

	// 2. Create a real WordPress site `term-shop`.
	createJobID, _, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name:         "Term Shop",
		Slug:         "term-shop",
		DomainSuffix: ".localhost",
		Kind:         site.KindWordPress,
		RuntimeID:    "php-8.3",
		WPVersion:    "latest",
		AdminUser:    "admin",
		AdminEmail:   "admin@term-shop.localhost",
	}, "test")
	if err != nil {
		t.Fatalf("siteOrch.Create: %v", err)
	}
	waitJobDone(t, ctx, d, jobs.JobID(createJobID), 2*time.Minute)

	outDir, _ := filepath.Abs(filepath.Join("..", "..", "test-results"))
	_ = os.MkdirAll(outDir, 0o750)
	lightShot := filepath.Join(outDir, "term02-light.png")
	darkShot := filepath.Join(outDir, "term02-dark.png")
	expectedHome := fmt.Sprintf("http://term-shop.localhost:%d", httpPort)

	script := fmt.Sprintf(`
const { chromium } = require("playwright");
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1366, height: 900 } });
  const errs = [];
  page.on("console", m => { if (m.type() === "error") errs.push(m.text()); });

  // 1. Open Site Details for term-shop
  await page.goto("http://127.0.0.1:%d/auth?token=term02-pw-tok&next=/sites/term-shop", { waitUntil: "networkidle" });
  await page.waitForSelector('[data-action-open-terminal="wp"]');

  // 2. Click "WP-CLI" button -> opens bottom drawer, loads terminal workspace, auto-opens WP-CLI tab
  await page.click('[data-action-open-terminal="wp"]');
  await page.waitForSelector('[data-terminal-workspace="true"]', { timeout: 8000 });
  await page.waitForSelector('.xterm-rows', { timeout: 10000 });

  // Wait for WP-CLI helper banner and interactive shell prompt to render
  await page.waitForFunction(() => {
    const rows = document.querySelector('.xterm-rows');
    return rows && rows.innerText.includes("WooDev WP-CLI");
  }, { timeout: 10000 });
  await page.waitForTimeout(300);

  // 3. Focus terminal and type "wp option get home" + Enter!
  await page.click('.xterm');
  await page.keyboard.type("wp option get home", { delay: 15 });
  await page.keyboard.press("Enter");

  await page.waitForFunction((expected) => {
    const rows = Array.from(document.querySelectorAll('.xterm-rows')).map(el => el.innerText).join("\n");
    return rows.includes(expected);
  }, %q, { timeout: 15000 });

  // 4. Open a second tab ("+ Terminal") to verify multi-tab works!
  await page.click('[data-term-open="shell"]');
  await page.waitForFunction(() => document.querySelectorAll('[data-term-tab-id]').length === 2, { timeout: 5000 });
  // Switch back to the first tab (WP-CLI) so screenshots show both tabs + WP-CLI hints + wp option get home output!
  await page.locator('[data-term-tab-id] button').first().click();
  await page.waitForTimeout(250);

  // 5. Capture Light screenshot, switch to Dark theme (syncs xterm palette!), capture Dark screenshot
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(150);
  await page.screenshot({ path: %q, fullPage: true });

  // 6. Close both tabs cleanly via their close buttons
  const closeBtns = page.locator('[data-term-tab-id] button[aria-label^="Close terminal tab"]');
  while (await closeBtns.count() > 0) {
    await closeBtns.first().click();
    await page.waitForTimeout(150);
  }
  await page.waitForFunction(() => document.querySelectorAll('[data-term-tab-id]').length === 0, { timeout: 5000 });

  await browser.close();
  if (errs.length) throw new Error("console errors: " + errs.join("; "));
})().catch(e => { console.error(e); process.exit(1); });
`, panelPort, expectedHome, lightShot, darkShot)

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright TERM-02 failed: %v\n%s", err, string(out))
	}

	// Verify 0 leaked interactive bash processes in php-8.3 container after closing tabs!
	time.Sleep(800 * time.Millisecond)
	psID, err := execx.Run(ctx, execx.Options{}, "docker", "ps", "-q",
		"--filter", "label=com.docker.compose.project="+project,
		"--filter", "label=com.docker.compose.service=php-8.3",
	)
	if err != nil || strings.TrimSpace(psID.Stdout) == "" {
		t.Fatalf("find php-8.3 container: err=%v out=%q", err, psID.Stdout)
	}
	cid := strings.TrimSpace(psID.Stdout)
	res, err := execx.Run(ctx, execx.Options{}, "docker", "exec", cid, "sh", "-c", "ps -eo user,comm | grep -c '[b]ash' || true")
	if err != nil {
		t.Fatalf("check bash procs: %v", err)
	}
	if strings.TrimSpace(res.Stdout) != "0" {
		t.Fatalf("expected 0 leaked bash processes after closing terminal tabs, got %q", strings.TrimSpace(res.Stdout))
	}
}

func waitJobDone(t *testing.T, ctx context.Context, d *Daemon, jobID jobs.JobID, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		j, err := d.jobs.Get(ctx, jobID)
		if err != nil {
			t.Fatalf("jobs.Get(%s): %v", jobID, err)
		}
		switch j.Status {
		case jobs.StatusSucceeded:
			return
		case jobs.StatusFailed, jobs.StatusCancelled, jobs.StatusRolledBack:
			t.Fatalf("job %s (%s) ended with %s: %s", j.ID, j.Type, j.Status, j.ErrorMessage)
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job %s", jobID)
}

func resolvePlaywrightNodePathApp(t *testing.T) string {
	t.Helper()
	candidates := []string{
		os.Getenv("NODE_PATH"),
		filepath.Join("..", "..", "e2e", "node_modules"),
		filepath.Join("..", "..", "..", "woodev", "e2e", "node_modules"),
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		abs, err := filepath.Abs(c)
		if err != nil {
			continue
		}
		if st, err := os.Stat(filepath.Join(abs, "playwright")); err == nil && st.IsDir() {
			return abs
		}
	}
	t.Skip("playwright not installed in e2e/node_modules")
	return ""
}

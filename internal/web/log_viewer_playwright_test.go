//go:build integration

package web

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
)

func TestLogViewerPlaywrightRealtimePHPErrorAndDrawer(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	logDir := filepath.Join(paths.SiteDir("shop-logs"), "logs")
	if err := os.MkdirAll(logDir, 0o750); err != nil {
		t.Fatal(err)
	}
	phpErrLog := filepath.Join(logDir, "php-error.log")
	if err := os.WriteFile(phpErrLog, []byte(
		"[05-Dec-2026 09:00:00 UTC] INFO PHP-FPM pool shop-logs initialized\n"+
			"[05-Dec-2026 09:00:01 UTC] PHP Warning: Undefined array key \"sku\" in /srv/sites/shop-logs/public/wp-content/themes/store/functions.php on line 18\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.sites["shop-logs"] = &site.Site{
		ID: "s_logs1", Slug: "shop-logs", Name: "Shop Logs", Domain: "shop-logs.localhost",
		Kind: site.KindWooCommerce, RuntimeID: "php-8.3", UID: 20001,
		DBName: "wp_shop_logs", DBUser: "u_shop_logs", RedisDB: 1,
		Enabled: true, Lifecycle: site.LifecycleReady,
	}

	logsSvc := logs.NewService(paths, "woodev-log02-test", nil, func(context.Context) ([]string, error) {
		return []string{"shop-logs"}, nil
	})

	srv := NewServer(port, "log02-pw-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
	srv.SiteExtras = &stubSiteExtras{wsRoot: ws, mailpitPort: 8025}
	srv.Logs = logsSvc
	srv.Stack = &stubStackService{
		initialized: true,
		jobSvc:      fakeJobs,
		snap: stack.Snapshot{
			DockerReachable: true,
			StackHealth:     "healthy",
			Services: []stack.ServiceStatus{
				{Name: "nginx", Observed: "running", Health: "healthy"},
				{Name: "php-8.3", Observed: "running", Health: "healthy"},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.ListenAndServe(ctx) }()
	time.Sleep(150 * time.Millisecond)

	// Schedule a live PHP Fatal error append 1.2s after browser opens the Logs tab!
	go func() {
		time.Sleep(1200 * time.Millisecond)
		f, err := os.OpenFile(phpErrLog, os.O_WRONLY|os.O_APPEND, 0)
		if err == nil {
			_, _ = f.WriteString("[05-Dec-2026 09:00:05 UTC] PHP Fatal error: Uncaught Error: Call to undefined function woodev_realtime_boom() in /srv/sites/shop-logs/public/index.php on line 42\n")
			_ = f.Close()
		}
	}()

	outDir, _ := filepath.Abs(filepath.Join("..", "..", "test-results"))
	_ = os.MkdirAll(outDir, 0o750)

	script := fmt.Sprintf(`
const { chromium } = require("playwright");
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1366, height: 900 } });
  const errs = [];
  page.on("console", m => { if (m.type() === "error") errs.push(m.text()); });

  // 1. Open Site Details -> Logs tab
  await page.goto("http://127.0.0.1:%d/auth?token=log02-pw-tok&next=/sites/shop-logs?tab=logs", { waitUntil: "networkidle" });
  await page.waitForSelector('[data-log-viewer="true"]');

  // 2. Wait for the live PHP Fatal error appended while the viewer is open!
  await page.waitForFunction(() => document.body.innerText.includes("woodev_realtime_boom"), { timeout: 8000 });
  const errLines = await page.locator('[data-log-level="error"]').count();
  if (errLines < 1) throw new Error("expected highlighted error line");

  // Capture Light & Dark screenshots with info/warn/error highlighted lines
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(80);
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("light"));

  // 3. Filter to Errors only -> hides info and warn lines, keeps Fatal error!
  await page.selectOption('[data-lv-level]', 'error');
  await page.waitForFunction(() => {
    const lines = Array.from(document.querySelectorAll('[data-log-line="true"]'));
    return lines.length === 1 && lines[0].innerText.includes("woodev_realtime_boom");
  }, { timeout: 5000 });

  // 4. Pause/Follow toggle works
  await page.click('[data-lv-follow]');
  if ((await page.getAttribute('[data-lv-follow]', 'data-lv-follow')) !== 'false') {
    throw new Error("expected paused state");
  }

  // 5. Bottom Drawer Logs tab loads shared LogViewer
  await page.click('[data-drawer-tab="logs"]');
  await page.waitForSelector('#drawer-log-viewer', { timeout: 5000 });

  await browser.close();
  if (errs.length) throw new Error("console errors: " + errs.join("; "));
})().catch(e => { console.error(e); process.exit(1); });
`, port, filepath.Join(outDir, "log02-light.png"), filepath.Join(outDir, "log02-dark.png"))

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright LOG-02 failed: %v\n%s", err, string(out))
	}
}

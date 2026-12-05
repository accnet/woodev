//go:build integration

package web

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
)

type stubSiteExtras struct {
	mu          sync.Mutex
	wpCfg       site.WPConfigState
	fixCalls    int
	wsRoot      string
	mailpitPort int
}

func (e *stubSiteExtras) GetSiteWPConfig(context.Context, string) (site.WPConfigState, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.wpCfg, nil
}
func (e *stubSiteExtras) SetSiteWPConfig(_ context.Context, _ string, desired site.WPConfigState) (site.WPConfigState, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.wpCfg = desired
	return desired, nil
}
func (e *stubSiteExtras) FixSitePermissions(context.Context, string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.fixCalls++
	return nil
}
func (e *stubSiteExtras) OpenSiteFolder(_ context.Context, slug string) (string, error) {
	return filepath.Join(e.wsRoot, "sites", slug), nil
}
func (e *stubSiteExtras) OpenSiteIDE(_ context.Context, slug string) (string, error) {
	return filepath.Join(e.wsRoot, "sites", slug, "public"), nil
}
func (e *stubSiteExtras) WorkspaceRoot() string        { return e.wsRoot }
func (e *stubSiteExtras) MailpitPort(context.Context) int { return e.mailpitPort }

func TestSiteDetailsOverviewPlaywrightAndScreenshots(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.sites["woo-flagship"] = &site.Site{
		ID: "s_woo1", Slug: "woo-flagship", Name: "Woo Flagship", Domain: "woo-flagship.localhost",
		Kind: site.KindWooCommerce, RuntimeID: "php-8.3", UID: 20001,
		DBName: "wp_woo_flagship", DBUser: "u_woo_flagship", RedisDB: 1,
		Enabled: true, Lifecycle: site.LifecycleReady, WPVersion: "latest", WPEnvType: "local",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	stubSites.secrets["woo-flagship"] = map[site.SecretKind]string{
		site.SecretWPAdminUser:     "shopadmin",
		site.SecretWPAdminPassword: "super-secret-wp-pass",
		site.SecretDBPassword:      "super-secret-db-pass",
	}

	extras := &stubSiteExtras{
		wpCfg:       site.WPConfigState{WPDebug: false, WPDebugLog: false, WPDebugDisplay: false, WPEnvType: "local"},
		wsRoot:      "/home/dev/WooDev",
		mailpitPort: 8025,
	}

	srv := NewServer(port, "site06-pw-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
	srv.SiteExtras = extras
	srv.Stack = &stubStackService{
		initialized: true,
		jobSvc:      fakeJobs,
		snap: stack.Snapshot{
			DockerReachable: true,
			StackHealth:     "healthy",
			Services: []stack.ServiceStatus{
				{Name: "nginx", Observed: "running", Health: "healthy"},
				{Name: "mariadb", Observed: "running", Health: "healthy"},
				{Name: "php-8.3", Observed: "running", Health: "healthy"},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.ListenAndServe(ctx) }()
	time.Sleep(150 * time.Millisecond)

	outDir, _ := filepath.Abs(filepath.Join("..", "..", "test-results"))
	_ = os.MkdirAll(outDir, 0o750)

	script := fmt.Sprintf(`
const { chromium } = require("playwright");
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1366, height: 900 } });
  const errs = [];
  page.on("console", m => { if (m.type() === "error") errs.push(m.text()); });

  await page.goto("http://127.0.0.1:%d/auth?token=site06-pw-tok&next=/sites/woo-flagship", { waitUntil: "networkidle" });
  await page.waitForSelector("#site-detail-container");

  // 1. Initial HTML must NOT leak plaintext passwords before clicking Reveal!
  const initialHTML = await page.content();
  if (initialHTML.includes("super-secret-wp-pass") || initialHTML.includes("super-secret-db-pass")) {
    throw new Error("plaintext password leaked in initial HTML before reveal!");
  }

  // Screenshots Light & Dark
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(100);
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("light"));

  // 2. Audit-logged Reveal for WP Admin Password & DB Password
  await page.click('[data-reveal-secret="wp_admin_password"]');
  await page.waitForSelector('[data-revealed-secret="wp_admin_password"]', { timeout: 5000 });
  if ((await page.textContent('[data-revealed-secret="wp_admin_password"]')) !== "super-secret-wp-pass") {
    throw new Error("WP admin secret reveal mismatch");
  }
  await page.click('[data-reveal-secret="db_password"]');
  await page.waitForSelector('[data-revealed-secret="db_password"]', { timeout: 5000 });

  // 3. Toggle WP_DEBUG + WP_DEBUG_LOG + development & Save
  await page.check('#wp-debug-card input[name="wp_debug"]');
  await page.check('#wp-debug-card input[name="wp_debug_log"]');
  await page.selectOption('#wp-env-type', 'development');
  await page.click('#save-wp-debug-btn');
  await page.waitForFunction(() => document.getElementById("wp-debug-card").innerText.includes("Updated wp-config.php"), { timeout: 5000 });

  // 4. Fix Permissions button
  await page.click('#fix-permissions-btn');
  await page.waitForFunction(() => document.getElementById("fix-permissions-status").innerText.includes("ADR-004"), { timeout: 5000 });

  // 5. Tab switching -> honest v1.0 / Phase P4 notices (no fake data!)
  await page.click('[data-site-tab="mounts"]');
  await page.waitForFunction(() => document.getElementById("site-tab-panel").innerText.includes("Available in v1.0"), { timeout: 5000 });
  await page.click('[data-site-tab="settings"]');
  await page.waitForFunction(() => document.getElementById("site-tab-panel").innerText.includes("Danger Zone"), { timeout: 5000 });

  await browser.close();
  if (errs.length) throw new Error("console errors: " + errs.join("; "));
})().catch(e => { console.error(e); process.exit(1); });
`, port, filepath.Join(outDir, "site06-light.png"), filepath.Join(outDir, "site06-dark.png"))

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright SITE-06 failed: %v\n%s", err, string(out))
	}

	extras.mu.Lock()
	defer extras.mu.Unlock()
	if !extras.wpCfg.WPDebug || !extras.wpCfg.WPDebugLog || extras.wpCfg.WPEnvType != "development" {
		t.Fatalf("expected WP config updated via form, got %+v", extras.wpCfg)
	}
	if extras.fixCalls != 1 {
		t.Fatalf("expected FixSitePermissions called once, got %d", extras.fixCalls)
	}
}

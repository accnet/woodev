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

	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
)

func TestWebsitesListPlaywright0And1And20SitesAndKeyboard(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubStack := &stubStackService{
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

	srv := NewServer(port, "site05-pw-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
	srv.Stack = stubStack

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.ListenAndServe(ctx) }()
	time.Sleep(150 * time.Millisecond)

	outDir, _ := filepath.Abs(filepath.Join("..", "..", "test-results"))
	_ = os.MkdirAll(outDir, 0o750)

	runPW := func(name, js string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "node", "-e", js)
		cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Playwright %s failed: %v\n%s", name, err, string(out))
		}
	}

	// Phase 1: 0 sites -> Empty state + CTA to /sites/new
	runPW("0_sites", fmt.Sprintf(`
const { chromium } = require("playwright");
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1366, height: 900 } });
  const errs = [];
  page.on("console", m => { if (m.type() === "error") errs.push(m.text()); });
  await page.goto("http://127.0.0.1:%d/auth?token=site05-pw-tok&next=/sites", { waitUntil: "networkidle" });
  const text = await page.textContent("body");
  if (!text.includes("No websites yet")) throw new Error("expected empty state");
  await page.screenshot({ path: %q, fullPage: true });
  await browser.close();
  if (errs.length) throw new Error(errs.join("; "));
})().catch(e => { console.error(e); process.exit(1); });
`, port, filepath.Join(outDir, "site05-empty.png")))

	// Phase 2: 1 site with MariaDB stopped -> verifies separated "degraded: database service stopped" warning!
	stubSites.mu.Lock()
	stubSites.sites["solo-woo"] = &site.Site{
		ID: "s_solo", Slug: "solo-woo", Name: "Solo Woo Store", Domain: "solo-woo.localhost",
		Kind: site.KindWooCommerce, RuntimeID: "php-8.3", UID: 20001, DBName: "wp_solo_woo", DBUser: "u_solo_woo",
		Enabled: true, Lifecycle: site.LifecycleReady, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	stubSites.mu.Unlock()
	stubStack.snap.StackHealth = "degraded"
	stubStack.snap.Services[1].Observed = "stopped"

	runPW("1_site_degraded", fmt.Sprintf(`
const { chromium } = require("playwright");
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1366, height: 900 } });
  await page.goto("http://127.0.0.1:%d/auth?token=site05-pw-tok&next=/sites", { waitUntil: "networkidle" });
  await page.waitForSelector('[data-site-row="solo-woo"]');
  const warn = await page.textContent('[data-dependency-warning="solo-woo"]');
  if (!warn || !warn.includes("database service stopped")) throw new Error("expected degraded db warning, got: " + warn);
  await browser.close();
})().catch(e => { console.error(e); process.exit(1); });
`, port))

	// Phase 3: 20 sites -> search via "/" keyboard shortcut, filter status, sort, toggle, Delete ConfirmDestructive, Light & Dark screenshots!
	stubStack.snap.StackHealth = "healthy"
	stubStack.snap.Services[1].Observed = "running"
	stubSites.mu.Lock()
	delete(stubSites.sites, "solo-woo")
	for i := 1; i <= 20; i++ {
		slug := fmt.Sprintf("shop-%02d", i)
		lc := site.LifecycleReady
		en := true
		kind := site.KindWordPress
		if i%3 == 0 {
			kind = site.KindWooCommerce
		}
		if i%5 == 0 {
			lc = site.LifecycleDisabled
			en = false
		}
		if i == 7 {
			kind = site.KindBlank
		}
		stubSites.sites[slug] = &site.Site{
			ID:        fmt.Sprintf("s_%02d", i),
			Slug:      slug,
			Name:      fmt.Sprintf("Shop %02d", i),
			Domain:    slug + ".localhost",
			Kind:      kind,
			RuntimeID: "php-8.3",
			UID:       20000 + i,
			DBName:    fmt.Sprintf("wp_shop_%02d", i),
			DBUser:    fmt.Sprintf("u_shop_%02d", i),
			Enabled:   en,
			Lifecycle: lc,
			CreatedAt: time.Now().Add(-time.Duration(i) * time.Hour).UTC().Format(time.RFC3339Nano),
		}
	}
	stubSites.mu.Unlock()

	runPW("20_sites_flows", fmt.Sprintf(`
const { chromium } = require("playwright");
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1366, height: 900 } });
  const errs = [];
  page.on("console", m => { if (m.type() === "error") errs.push(m.text()); });
  await page.goto("http://127.0.0.1:%d/auth?token=site05-pw-tok&next=/sites", { waitUntil: "networkidle" });
  const count20 = await page.locator("[data-site-row]").count();
  if (count20 !== 20) throw new Error("expected 20 site rows, got " + count20);

  // Screenshots Light & Dark
  await page.screenshot({ path: %q, fullPage: false });
  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(100);
  await page.screenshot({ path: %q, fullPage: false });
  await page.evaluate(() => window.woodevSetTheme("light"));

  // Keyboard "/" focuses search input & filters to shop-15
  await page.keyboard.press("/");
  const focusedId = await page.evaluate(() => document.activeElement && document.activeElement.id);
  if (focusedId !== "sites-search") throw new Error("expected / to focus sites-search, got " + focusedId);
  await page.keyboard.type("shop-15");
  await page.waitForFunction(() => document.querySelectorAll("[data-site-row]").length === 1, { timeout: 5000 });

  // Clear search and filter status=disabled (4 sites: 05, 10, 15, 20)
  await page.fill("#sites-search", "");
  await page.selectOption("#sites-filter-status", "disabled");
  await page.waitForFunction(() => document.querySelectorAll("[data-site-row]").length === 4, { timeout: 5000 });

  // Open ConfirmDestructive modal for shop-05 and verify submit stays disabled until exact slug typed
  await page.click('[data-action-delete="shop-05"]');
  await page.waitForSelector('#delete-site-shop-05-input', { timeout: 5000 });
  const disabledBefore = await page.isDisabled('#delete-site-shop-05-submit');
  if (!disabledBefore) throw new Error("delete button must start disabled");
  await page.fill('#delete-site-shop-05-input', 'wrong-slug');
  if (!(await page.isDisabled('#delete-site-shop-05-submit'))) throw new Error("delete button must stay disabled on wrong slug");
  await page.fill('#delete-site-shop-05-input', 'shop-05');
  if (await page.isDisabled('#delete-site-shop-05-submit')) throw new Error("delete button must enable on exact slug");
  await page.keyboard.press("Escape");
  await page.waitForFunction(() => document.getElementById("modal-root").innerHTML.trim() === "", { timeout: 3000 });

  await browser.close();
  if (errs.length) throw new Error("console errors: " + errs.join("; "));
})().catch(e => { console.error(e); process.exit(1); });
`, port, filepath.Join(outDir, "site05-light.png"), filepath.Join(outDir, "site05-dark.png")))
}

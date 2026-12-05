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

	"github.com/accnet/woodev/internal/stack"
)

func TestSiteCreateFormPlaywrightFlowsAndScreenshots(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.failFor["fail-rollback-site"] = "database provisioning failed"

	srv := NewServer(port, "site04-pw-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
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
  const ctx = await browser.newContext({ viewport: { width: 1366, height: 900 } });
  const page = await ctx.newPage();
  const consoleErrs = [];
  const serverErrs = [];
  page.on("console", m => {
    if (m.type() === "error" && !m.text().includes("status of 422")) consoleErrs.push(m.text());
  });
  page.on("response", r => { if (r.status() >= 500) serverErrs.push(r.status() + " " + r.url()); });

  // 1. Open /sites/new in Light and Dark mode + screenshot
  await page.goto("http://127.0.0.1:%d/auth?token=site04-pw-tok&next=/sites/new", { waitUntil: "networkidle" });
  await page.waitForSelector("#create-site-form");
  await page.fill("#site-name", "Acme Woo Store");
  await page.waitForSelector('[data-domain-valid="true"]', { timeout: 5000 });
  const slugVal = await page.inputValue("#site-slug");
  if (slugVal !== "acme-woo-store") throw new Error("expected auto-slug acme-woo-store, got " + slugVal);
  await page.screenshot({ path: %q, fullPage: true });

  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(100);
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("light"));

  // 2. Validation failure (reserved slug "nginx") -> inline 422 error under Slug field
  await page.fill("#site-slug", "nginx");
  await page.waitForSelector('[data-domain-valid="false"]', { timeout: 5000 });
  await page.click("#create-site-submit");
  await page.waitForFunction(() => document.body.innerText.includes("reserved"), { timeout: 5000 });

  // 3. Happy path: WooCommerce + Advanced WP_DEBUG -> Success summary box + secret reveal
  await page.fill("#site-name", "Acme Woo Store");
  await page.fill("#site-slug", "acme-woo-store");
  await page.check('input[name="kind"][value="woo"]');
  await page.click("details summary");
  await page.check("#site-wp-debug");
  await page.click("#create-site-submit");
  await page.waitForSelector("#site-created-summary", { timeout: 5000 });
  await page.click('[data-reveal-target="created-admin-pass"]');
  const revealed = await page.textContent("#created-admin-pass");
  if (revealed !== "generated-secret-pass-99") throw new Error("secret reveal mismatch: " + revealed);
  await page.screenshot({ path: %q, fullPage: true });

  // 4. Job failure & rollback UI path
  await page.goto("http://127.0.0.1:%d/sites/new", { waitUntil: "networkidle" });
  await page.fill("#site-name", "Fail Rollback Site");
  await page.click("#create-site-submit");
  await page.waitForFunction(() => document.body.innerText.includes("rolled back cleanly") && document.body.innerText.includes("database provisioning failed"), { timeout: 5000 });

  await browser.close();
  if (consoleErrs.length) throw new Error("console errors: " + consoleErrs.join("; "));
  if (serverErrs.length) throw new Error("5xx errors: " + serverErrs.join("; "));
  console.log("SITE-04 PLAYWRIGHT OK");
})().catch(e => { console.error(e); process.exit(1); });
`, port,
		filepath.Join(outDir, "site04-light.png"),
		filepath.Join(outDir, "site04-dark.png"),
		filepath.Join(outDir, "site04-success.png"),
		port,
	)

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright SITE-04 failed: %v\n%s", err, string(out))
	}
}

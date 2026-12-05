//go:build integration

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/settings"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/store"
	"github.com/accnet/woodev/internal/web"
)

type delayedUpComposeRunner struct {
	delay time.Duration
}

func (d delayedUpComposeRunner) Version(context.Context) (string, error)      { return "v5.6.0", nil }
func (d delayedUpComposeRunner) Config(context.Context, string, string) error { return nil }
func (d delayedUpComposeRunner) Up(ctx context.Context, _, _ string, _ bool, _ ...string) error {
	select {
	case <-time.After(d.delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (d delayedUpComposeRunner) Down(context.Context, string, string, bool) error      { return nil }
func (d delayedUpComposeRunner) Stop(context.Context, string, string, ...string) error { return nil }
func (d delayedUpComposeRunner) Restart(context.Context, string, string, ...string) error {
	return nil
}
func (d delayedUpComposeRunner) Ps(context.Context, string, string) ([]docker.ComposeServiceStatus, error) {
	return nil, nil
}

func TestOnboardingPlaywrightBlockerMidJobRefreshAndSitesRedirect(t *testing.T) {
	nodePath := resolvePlaywrightPath(t)
	ctx := context.Background()

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	bus := events.NewBus(nil, 64)
	eng := jobs.NewEngine(st, bus, nil, 2, jobs.NewLockManager())
	defer eng.Close()

	// Start with Docker unreachable to verify blocker disables submit, then flip to healthy.
	fe := &docker.FakeEngine{
		PingErr: errors.New("permission denied on /var/run/docker.sock"),
		Ver:     docker.VersionInfo{Version: "29.9.1"},
	}
	comp := delayedUpComposeRunner{delay: 900 * time.Millisecond}
	watcher := stack.NewWatcher("woodev", fe, bus, nil)
	mgr := stack.NewManager(paths, fe, comp, eng, nil)
	mgr.Watcher = watcher

	port := freeLoopbackPort(t)
	srv := web.NewServer(port, "onb04-pw-tok", nil)
	srv.Bus = bus
	srv.Jobs = eng

	d := &Daemon{
		cfg:      DaemonConfig{Paths: paths, Port: port},
		store:    st,
		settings: settings.NewService(st),
		bus:      bus,
		jobs:     eng,
		docker:   fe,
		compose:  comp,
		stackMgr: mgr,
		watcher:  watcher,
		web:      srv,
	}
	srv.Stack = d
	srv.Onboarding = d

	srvCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _ = srv.ListenAndServe(srvCtx) }()
	time.Sleep(150 * time.Millisecond)

	unblockFile := filepath.Join(ws, "unblock.trigger")
	go func() {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(unblockFile); err == nil {
				fe.PingErr = nil
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
	}()

	outDir, _ := filepath.Abs(filepath.Join("..", "..", "test-results"))
	_ = os.MkdirAll(outDir, 0o750)
	formShot := filepath.Join(outDir, "onb04-light.png")
	darkShot := filepath.Join(outDir, "onb04-dark.png")

	script := fmt.Sprintf(`
const fs = require("fs");
const { chromium } = require("playwright");
(async () => {
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1366, height: 900 } });
  const page = await ctx.newPage();
  const consoleErrs = [];
  const failedReqs = [];
  page.on("console", m => { if (m.type() === "error") consoleErrs.push(m.text()); });
  page.on("response", r => { if (r.status() >= 400) failedReqs.push(r.status() + " " + r.url()); });

  // 1. Visiting "/" redirects to "/onboarding" when not initialized; Docker down -> blocker disables submit
  await page.goto("http://127.0.0.1:%d/auth?token=onb04-pw-tok&next=/", { waitUntil: "networkidle" });
  if (!page.url().endsWith("/onboarding")) throw new Error("expected redirect to /onboarding, got " + page.url());
  const isDisabled = await page.isDisabled("#onboarding-submit-btn");
  if (!isDisabled) throw new Error("expected submit disabled while Docker blocker present");

  // 2. Fix Docker blocker, reload /onboarding -> submit enabled
  fs.writeFileSync(%q, "ok");
  await page.waitForTimeout(120);
  await page.reload({ waitUntil: "networkidle" });
  const stillDisabled = await page.isDisabled("#onboarding-submit-btn");
  if (stillDisabled) throw new Error("expected submit enabled after Docker blocker resolved");

  await page.evaluate(() => window.woodevSetTheme("light"));
  await page.waitForTimeout(100);
  await page.screenshot({ path: %q, fullPage: true });

  // 3. Submit onboarding form -> starts real onboarding.init job
  await page.click("#onboarding-submit-btn");
  await page.waitForSelector("#onboarding-job-panel [data-job-progress-id]", { timeout: 5000 });

  // 4. Refresh mid-job -> must still show running onboarding job (no duplicate job, no blank form)
  await page.reload({ waitUntil: "networkidle" });
  await page.waitForSelector("#onboarding-job-panel [data-job-progress-id]", { timeout: 5000 });

  // 5. Wait for live SSE completion -> Continue to Websites CTA appears
  await page.waitForSelector("#onboarding-go-sites", { timeout: 10000 });

  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(150);
  await page.screenshot({ path: %q });

  // 6. Navigate to /sites -> empty state with Create Website CTA
  await page.click("#onboarding-go-sites");
  await page.waitForURL("**/sites", { timeout: 5000 });
  const sitesTxt = await page.textContent("main");
  if (!sitesTxt.includes("No websites yet") || !sitesTxt.includes("Create Website")) {
    throw new Error("unexpected /sites content: " + sitesTxt);
  }

  console.log("ONBOARDING_OK=true CONSOLE_ERRORS=" + JSON.stringify(consoleErrs) + " FAILED_REQS=" + JSON.stringify(failedReqs));
  await browser.close();
  if (consoleErrs.length || failedReqs.length) process.exit(1);
})();
`, port, unblockFile, formShot, darkShot)

	cmd := exec.Command("node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	t.Log(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("Playwright ONB-04 test failed: %v", err)
	}
}

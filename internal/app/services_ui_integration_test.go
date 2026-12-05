//go:build integration

package app

import (
	"context"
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

type fastComposeRunner struct{}

func (fastComposeRunner) Version(context.Context) (string, error)               { return "v5.6.0", nil }
func (fastComposeRunner) Config(context.Context, string, string) error          { return nil }
func (fastComposeRunner) Up(context.Context, string, string, bool, ...string) error { return nil }
func (fastComposeRunner) Down(context.Context, string, string, bool) error      { return nil }
func (fastComposeRunner) Stop(context.Context, string, string, ...string) error { return nil }
func (fastComposeRunner) Restart(context.Context, string, string, ...string) error {
	time.Sleep(250 * time.Millisecond)
	return nil
}
func (fastComposeRunner) Ps(context.Context, string, string) ([]docker.ComposeServiceStatus, error) {
	return nil, nil
}

func TestServicesPagePlaywrightImpactAndRestartJob(t *testing.T) {
	nodePath := resolvePlaywrightPath(t)
	ctx := context.Background()

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	if _, err := settings.InitWorkspace(ctx, st, settings.InitOptions{WorkspacePath: ws}); err != nil {
		t.Fatal(err)
	}
	// Seed a real site in SQLite so ImpactAnalysisDialog lists it for php-8.3!
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := st.Writer().ExecContext(ctx,
		`INSERT INTO sites(id, slug, name, domain, kind, runtime_id, uid, db_name, db_user, redis_db, enabled, lifecycle, created_at, updated_at)
		 VALUES('s_shop', 'my-shop', 'My Shop', 'my-shop.localhost:8080', 'woo', 'php-8.3', 20001, 'wp_my_shop', 'u_my_shop', 1, 1, 'ready', ?, ?)`,
		now, now,
	); err != nil {
		t.Fatal(err)
	}

	bus := events.NewBus(nil, 64)
	eng := jobs.NewEngine(st, bus, nil, 2, jobs.NewLockManager())
	defer eng.Close()

	// Seed 5 healthy managed containers in FakeEngine so Services page renders full realistic shared stack.
	fe := &docker.FakeEngine{Details: make(map[string]docker.ContainerDetail)}
	startedAt := time.Now().Add(-12 * time.Minute).UTC().Format(time.RFC3339Nano)
	for _, svc := range []struct{ name, img string }{
		{"nginx", "nginx:1.27-alpine"},
		{"php-8.3", "woodev/php-8.3:local"},
		{"mariadb", "mariadb:11.4"},
		{"redis", "valkey/valkey:8-alpine"},
		{"mailpit", "axllent/mailpit:v1.31.6"},
	} {
		id := "c_" + svc.name
		lbls := map[string]string{
			docker.ManagedLabelKey: docker.ManagedLabelValue,
			docker.ProjectLabelKey: "woodev",
			docker.ServiceLabelKey: svc.name,
		}
		fe.Containers = append(fe.Containers, docker.ContainerSummary{ID: id, Image: svc.img, State: "running", Labels: lbls})
		fe.Details[id] = docker.ContainerDetail{ID: id, Image: svc.img, Running: true, Status: "running", Health: "healthy", Started: startedAt, Labels: lbls}
	}

	watcher := stack.NewWatcher("woodev", fe, bus, nil)
	watcher.ConfigureFromSpec(stack.Spec{WorkspaceDir: ws}, "running")
	watcher.Refresh(ctx)

	mgr := stack.NewManager(paths, fe, fastComposeRunner{}, eng, nil)
	mgr.Watcher = watcher

	port := freeLoopbackPort(t)
	srv := web.NewServer(port, "stk04-pw-tok", nil)
	srv.Bus = bus
	srv.Jobs = eng

	d := &Daemon{
		cfg:      DaemonConfig{Paths: paths, Port: port},
		store:    st,
		settings: settings.NewService(st),
		bus:      bus,
		jobs:     eng,
		docker:   fe,
		compose:  fastComposeRunner{},
		stackMgr: mgr,
		watcher:  watcher,
		web:      srv,
	}
	srv.Stack = d

	srvCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _ = srv.ListenAndServe(srvCtx) }()
	time.Sleep(150 * time.Millisecond)

	outDir, _ := filepath.Abs(filepath.Join("..", "..", "test-results"))
	_ = os.MkdirAll(outDir, 0o750)
	lightShot := filepath.Join(outDir, "stk04-light.png")
	darkShot := filepath.Join(outDir, "stk04-dark.png")
	impactShot := filepath.Join(outDir, "stk04-impact.png")

	script := fmt.Sprintf(`
const { chromium } = require("playwright");
(async () => {
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1366, height: 900 } });
  const page = await ctx.newPage();
  const consoleErrs = [];
  const failedReqs = [];
  page.on("console", m => { if (m.type() === "error") consoleErrs.push(m.text()); });
  page.on("response", r => { if (r.status() >= 400) failedReqs.push(r.status() + " " + r.url()); });

  await page.goto("http://127.0.0.1:%d/auth?token=stk04-pw-tok&next=/services", { waitUntil: "networkidle" });
  await page.waitForSelector('[data-service-row="php-8.3"]');

  // Click Restart on php-8.3 -> opens ImpactAnalysisDialog listing My Shop
  await page.click('[data-action-restart="php-8.3"]');
  await page.waitForSelector('[role="dialog"]');
  const dialogTxt = await page.textContent('[role="dialog"]');
  if (!dialogTxt.includes("My Shop") || !dialogTxt.includes("my-shop.localhost:8080")) {
    throw new Error("ImpactAnalysisDialog missing dependent site: " + dialogTxt);
  }
  await page.evaluate(() => window.woodevSetTheme("light"));
  await page.waitForTimeout(100);
  await page.screenshot({ path: %q });

  // Confirm restart inside dialog -> dialog closes, JobProgress completes to 100%% succeeded
  await page.click('[role="dialog"] button:has-text("Restart php-8.3")');
  await page.waitForFunction(() => !document.querySelector('[role="dialog"]'), { timeout: 5000 });
  await page.waitForFunction(() => {
    const el = document.querySelector('#services-active-job [data-job-progress-id]');
    return el && el.getAttribute("data-job-status") === "succeeded" && el.getAttribute("data-job-percent") === "100";
  }, { timeout: 10000 });

  await page.evaluate(() => window.woodevSetTheme("light"));
  await page.waitForTimeout(150);
  await page.screenshot({ path: %q });

  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(150);
  await page.screenshot({ path: %q });

  console.log("CONSOLE_ERRORS=" + JSON.stringify(consoleErrs) + " FAILED_REQS=" + JSON.stringify(failedReqs));
  await browser.close();
  if (consoleErrs.length || failedReqs.length) process.exit(1);
})();
`, port, impactShot, lightShot, darkShot)

	cmd := exec.Command("node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	t.Log(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("Playwright STK-04 test failed: %v", err)
	}
}

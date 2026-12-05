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

func TestSettingsPagePlaywrightImpactAndReadOnlyPorts(t *testing.T) {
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

	bus := events.NewBus(nil, 64)
	eng := jobs.NewEngine(st, bus, nil, 2, jobs.NewLockManager())
	defer eng.Close()

	fe := &docker.FakeEngine{Ver: docker.VersionInfo{Version: "29.9.1"}}
	comp := fastComposeRunner{}
	watcher := stack.NewWatcher("woodev", fe, bus, nil)
	mgr := stack.NewManager(paths, fe, comp, eng, nil)
	mgr.Watcher = watcher
	mgr.PreStartCheck = func(context.Context, stack.Spec) error { return nil }

	port := freeLoopbackPort(t)
	srv := web.NewServer(port, "set01-pw-tok", nil)
	srv.Bus = bus
	srv.Jobs = eng

	d := &Daemon{
		cfg:      DaemonConfig{Paths: paths, Port: port, Version: "0.1.0-dev", Commit: "test"},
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
	srv.Settings = d

	srvCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _ = srv.ListenAndServe(srvCtx) }()
	time.Sleep(150 * time.Millisecond)

	outDir, _ := filepath.Abs(filepath.Join("..", "..", "test-results"))
	_ = os.MkdirAll(outDir, 0o750)
	lightShot := filepath.Join(outDir, "set01-light.png")
	darkShot := filepath.Join(outDir, "set01-dark.png")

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

  await page.goto("http://127.0.0.1:%d/auth?token=set01-pw-tok&next=/settings", { waitUntil: "networkidle" });
  await page.waitForSelector("#settings-diagnostics");

  // Workspace path must be read-only
  const wsReadOnly = await page.getAttribute("#set-workspace", "readonly");
  if (wsReadOnly === null) throw new Error("expected workspace_path read-only");

  // Changing HTTP port with 0 sites -> must show Shared Stack Restart Required modal before saving!
  await page.fill("#set-http-port", "8088");
  await page.click("#settings-save-btn");
  await page.waitForSelector("#settings-impact-modal", { timeout: 5000 });
  const modalTxt = await page.textContent("#settings-impact-modal");
  if (!modalTxt.includes("8080→8088")) throw new Error("modal missing port impact summary: " + modalTxt);

  // Confirm save & apply
  await page.click("#settings-confirm-restart-btn");
  await page.waitForSelector('#settings-container [role="status"]', { timeout: 5000 });
  const httpVal = await page.inputValue("#set-http-port");
  if (httpVal !== "8088") throw new Error("expected saved HTTP port 8088, got " + httpVal);

  await page.evaluate(() => window.woodevSetTheme("light"));
  await page.waitForTimeout(120);
  await page.screenshot({ path: %q, fullPage: true });

  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(120);
  await page.screenshot({ path: %q, fullPage: true });

  console.log("SETTINGS_OK=true CONSOLE_ERRORS=" + JSON.stringify(consoleErrs) + " FAILED_REQS=" + JSON.stringify(failedReqs));
  await browser.close();
  if (consoleErrs.length || failedReqs.length) process.exit(1);
})();
`, port, lightShot, darkShot)

	cmd := exec.Command("node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	t.Log(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("Playwright SET-01 test failed: %v", err)
	}

	// Verify persisted port in SQLite
	loaded, err := settings.NewService(st).Load(ctx, ws)
	if err != nil || loaded.HTTPPort != 8088 {
		t.Fatalf("expected persisted HTTPPort=8088, got %+v err=%v", loaded, err)
	}
}

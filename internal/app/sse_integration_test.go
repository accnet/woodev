//go:build integration

package app

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/store"
	"github.com/accnet/woodev/internal/web"
)

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func resolvePlaywrightPath(t *testing.T) string {
	t.Helper()
	for _, c := range []string{
		filepath.Join("..", "..", "e2e", "node_modules"),
		filepath.Join("..", "..", "..", "woodev", "e2e", "node_modules"),
	} {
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

func TestHTTPSSERealJobAndMultiClient(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "woodev.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	bus := events.NewBus(nil, 64)
	eng := jobs.NewEngine(st, bus, nil, 2, jobs.NewLockManager())
	defer eng.Close()

	port := freeLoopbackPort(t)
	srv := web.NewServer(port, "fnd11-int-tok", nil)
	srv.Bus = bus
	srv.Jobs = eng
	srv.SSEHeartbeat = 100 * time.Millisecond
	srv.RegisterDevRoutes()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.ListenAndServe(ctx) }()
	time.Sleep(120 * time.Millisecond)

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	noRedir := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	authResp, err := noRedir.Get(base + "/auth?token=fnd11-int-tok")
	if err != nil {
		t.Fatal(err)
	}
	_ = authResp.Body.Close()
	cookies := authResp.Cookies()

	// Open 3 concurrent SSE clients (simulating 3 browser tabs)
	const tabs = 3
	var wg sync.WaitGroup
	results := make([]string, tabs)
	ready := make(chan struct{}, tabs)
	streamCtx, streamCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer streamCancel()

	for i := range tabs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, base+"/events?topics=jobs", nil)
			for _, c := range cookies {
				req.AddCookie(c)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				results[idx] = "ERR:" + err.Error()
				return
			}
			defer func() { _ = resp.Body.Close() }()
			sc := bufio.NewScanner(resp.Body)
			var sb strings.Builder
			signaled := false
			for sc.Scan() {
				line := sc.Text()
				sb.WriteString(line + "\n")
				if !signaled && strings.Contains(line, "event: connected") {
					signaled = true
					ready <- struct{}{}
				}
				if strings.Contains(line, `"status":"succeeded"`) {
					break
				}
			}
			results[idx] = sb.String()
		}(i)
	}

	for range tabs {
		<-ready
	}

	// Submit a real persisted 3-step job on jobs.Engine
	id, err := eng.Submit(context.Background(), jobs.Spec{
		Type:       "test.multi_tab",
		TargetType: "demo",
		TargetID:   "shop",
		Steps: []jobs.Step{
			{Name: "s1", Weight: 30, Do: func(ctx context.Context, sc *jobs.StepContext) error { time.Sleep(40 * time.Millisecond); return nil }},
			{Name: "s2", Weight: 40, Do: func(ctx context.Context, sc *jobs.StepContext) error { time.Sleep(40 * time.Millisecond); return nil }},
			{Name: "s3", Weight: 30, Do: func(ctx context.Context, sc *jobs.StepContext) error { time.Sleep(40 * time.Millisecond); return nil }},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	wg.Wait()
	for i, res := range results {
		if !strings.Contains(res, string(id)) || !strings.Contains(res, `"status":"succeeded"`) {
			t.Errorf("tab %d did not receive succeeded JobUpdated for %s:\n%s", i, id, res)
		}
	}
}

func TestPlaywrightDemoJobAndSSEReconnect(t *testing.T) {
	nodePath := resolvePlaywrightPath(t)

	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "woodev.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	bus := events.NewBus(nil, 64)
	eng := jobs.NewEngine(st, bus, nil, 2, jobs.NewLockManager())
	defer eng.Close()

	port := freeLoopbackPort(t)
	startServer := func() (context.CancelFunc, <-chan struct{}) {
		srv := web.NewServer(port, "fnd11-pw-tok", nil)
		srv.Bus = bus
		srv.Jobs = eng
		srv.SSEHeartbeat = 1 * time.Second
		srv.RegisterDevRoutes()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = srv.ListenAndServe(ctx)
		}()
		time.Sleep(150 * time.Millisecond)
		return cancel, done
	}

	stop1, done1 := startServer()
	restartTrigger := filepath.Join(dir, "restart.trigger")
	restartDone := filepath.Join(dir, "restart.done")

	// Watcher goroutine restarts server on the exact same port when Playwright writes restart.trigger.
	stop2Ch := make(chan context.CancelFunc, 1)
	go func() {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(restartTrigger); err == nil {
				stop1()
				<-done1
				time.Sleep(200 * time.Millisecond)
				stop2, _ := startServer()
				stop2Ch <- stop2
				_ = os.WriteFile(restartDone, []byte("ok"), 0o600)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		stop1()
	}()
	defer func() {
		select {
		case s2 := <-stop2Ch:
			s2()
		default:
			stop1()
		}
	}()

	outDir, _ := filepath.Abs(filepath.Join("..", "..", "test-results"))
	_ = os.MkdirAll(outDir, 0o750)
	lightShot := filepath.Join(outDir, "fnd11-light.png")
	darkShot := filepath.Join(outDir, "fnd11-dark.png")

	script := fmt.Sprintf(`
const fs = require("fs");
const { chromium } = require("playwright");
(async () => {
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1366, height: 900 } });
  const page1 = await ctx.newPage();
  const page2 = await ctx.newPage();
  const consoleErrs = [];
  page1.on("console", m => { if (m.type() === "error") consoleErrs.push("p1:" + m.text()); });
  page2.on("console", m => { if (m.type() === "error") consoleErrs.push("p2:" + m.text()); });

  // Auth & open page1 + page2 simultaneously (multi-tab check)
  await page1.goto("http://127.0.0.1:%d/auth?token=fnd11-pw-tok&next=/_jobs-demo", { waitUntil: "networkidle" });
  await page1.waitForFunction(() => document.getElementById("sse-live-status")?.getAttribute("data-sse-state") === "connected");

  await page2.goto("http://127.0.0.1:%d/_jobs-demo", { waitUntil: "networkidle" });
  await page2.waitForFunction(() => document.getElementById("sse-live-status")?.getAttribute("data-sse-state") === "connected");

  // Start real demo job on page1 and watch realtime SSE progress to 100%% succeeded
  await page1.click("#start-demo-job-btn");
  await page1.waitForSelector('[data-job-progress-id]', { timeout: 5000 });
  await page1.waitForFunction(() => {
    const el = document.querySelector("#demo-job-panel [data-job-progress-id]");
    return el && el.getAttribute("data-job-status") === "succeeded" && el.getAttribute("data-job-percent") === "100";
  }, { timeout: 10000 });

  // Verify Activity drawer synced on page2 (other tab) via SSE
  await page2.waitForFunction(() => {
    const txt = document.getElementById("activity-drawer-panel")?.textContent || "";
    return txt.includes("dev.demo") && txt.includes("succeeded");
  }, { timeout: 5000 });

  // Take Light & Dark screenshots of live completed job + Activity drawer
  await page1.evaluate(() => window.woodevSetTheme("light"));
  await page1.waitForTimeout(150);
  await page1.screenshot({ path: %q });

  await page1.evaluate(() => window.woodevSetTheme("dark"));
  await page1.waitForTimeout(150);
  await page1.screenshot({ path: %q });

  // Trigger HTTP server restart and assert BOTH tabs reconnect SSE (#2) automatically
  fs.writeFileSync(%q, "restart");
  await page1.waitForFunction(() => Number(document.getElementById("sse-live-status")?.getAttribute("data-sse-reconnects") || 0) >= 2, { timeout: 10000 });
  await page2.waitForFunction(() => Number(document.getElementById("sse-live-status")?.getAttribute("data-sse-reconnects") || 0) >= 2, { timeout: 10000 });

  const bannerHidden = await page1.evaluate(() => document.getElementById("sse-disconnect-banner").classList.contains("hidden"));
  console.log("RECONNECT_OK=true BANNER_HIDDEN=" + bannerHidden + " CONSOLE_ERRORS=" + JSON.stringify(consoleErrs));
  await browser.close();
  if (!bannerHidden) process.exit(1);
})();
`, port, port, lightShot, darkShot, restartTrigger)

	cmd := exec.Command("node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	t.Log(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("Playwright FND-11 test failed: %v", err)
	}
}

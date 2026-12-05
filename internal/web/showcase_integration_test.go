//go:build integration

package web

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func resolvePlaywrightNodePath(t *testing.T) string {
	t.Helper()
	candidates := []string{
		filepath.Join("..", "..", "e2e", "node_modules"),
		filepath.Join("..", "..", "..", "woodev", "e2e", "node_modules"),
	}
	for _, c := range candidates {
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

func TestShowcasePlaywrightLightDarkAndA11y(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	srv := NewServer(port, "fnd10-tok", nil)
	srv.RegisterDevRoutes()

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
  const failedReqs = [];
  page.on("console", m => { if (m.type() === "error") consoleErrs.push(m.text()); });
  page.on("response", r => { if (r.status() >= 400) failedReqs.push(r.status() + " " + r.url()); });

  await page.goto("http://127.0.0.1:%d/auth?token=fnd10-tok&next=/_components", { waitUntil: "networkidle" });
  await page.waitForSelector("h1");

  const a11y = await page.evaluate(() => {
    const issues = [];
    if (!document.querySelector("header")) issues.push("missing <header>");
    if (!document.querySelector("nav[aria-label]")) issues.push("missing <nav aria-label>");
    if (!document.querySelector("main#main-content")) issues.push("missing <main#main-content>");
    if (!document.querySelector("h1")) issues.push("missing <h1>");
    document.querySelectorAll("button").forEach((b, i) => {
      if (!(b.textContent || "").trim() && !(b.getAttribute("aria-label") || "")) issues.push("unlabeled button #" + i);
    });
    document.querySelectorAll("input, select").forEach((el) => {
      if (el.id && !document.querySelector('label[for="' + el.id + '"]')) issues.push("missing label for #" + el.id);
    });
    return issues;
  });

  await page.evaluate(() => window.woodevSetTheme("light"));
  await page.waitForTimeout(150);
  await page.screenshot({ path: %q, fullPage: true });

  await page.evaluate(() => { window.woodevSetTheme("dark"); window.woodevToggleDrawer(true); });
  await page.waitForTimeout(150);
  await page.screenshot({ path: %q, fullPage: true });

  console.log("A11Y_ISSUES=" + JSON.stringify(a11y));
  console.log("CONSOLE_ERRORS=" + JSON.stringify(consoleErrs));
  console.log("FAILED_REQS=" + JSON.stringify(failedReqs));
  await browser.close();
  if (a11y.length || consoleErrs.length || failedReqs.length) process.exit(1);
})();
`, port, filepath.Join(outDir, "fnd10-light.png"), filepath.Join(outDir, "fnd10-dark.png"))

	cmd := exec.Command("node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	t.Log(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("Playwright smoke failed: %v", err)
	}
}

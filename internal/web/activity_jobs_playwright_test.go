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

	"github.com/accnet/woodev/internal/jobs"
)

type stubJobActions struct {
	jobsSvc *fakeJobService
	retried int
}

func (a *stubJobActions) RetryJob(_ context.Context, id jobs.JobID, _ string) (jobs.JobID, error) {
	a.retried++
	newID := jobs.JobID(fmt.Sprintf("%s_retry_%d", id, a.retried))
	a.jobsSvc.seed(&jobs.Job{
		ID:          newID,
		Type:        "site.create",
		TargetID:    "retry-shop",
		Status:      jobs.StatusSucceeded,
		ProgressPct: 100,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
		Steps: []jobs.JobStepView{
			{Seq: 0, Name: "validate_and_allocate", Status: jobs.StepDone, Output: "Allocated retry-shop"},
			{Seq: 1, Name: "provision_database", Status: jobs.StepDone, Output: "MariaDB DB wp_retry_shop ready"},
		},
	})
	return newID, nil
}
func (a *stubJobActions) ResumeJob(context.Context, jobs.JobID) error   { return nil }
func (a *stubJobActions) RollbackJob(context.Context, jobs.JobID) error { return nil }

func TestActivityJobsPagePlaywrightRetryFailedJob(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	fakeJobs := newFakeJobService()
	fakeJobs.seed(&jobs.Job{
		ID:           "j_fail_01",
		Type:         "site.create",
		TargetID:     "retry-shop",
		Status:       jobs.StatusFailed,
		ProgressPct:  40,
		ErrorMessage: "mariadb connection refused during provision_database",
		CreatedAt:    time.Now().UTC().Format(time.RFC3339),
		Steps: []jobs.JobStepView{
			{Seq: 0, Name: "validate_and_allocate", Status: jobs.StepDone, Output: "Allocated uid=20001"},
			{Seq: 1, Name: "provision_database", Status: jobs.StepFailed, ErrorMessage: "mariadb connection refused"},
		},
	})

	actions := &stubJobActions{jobsSvc: fakeJobs}
	srv := NewServer(port, "log03-pw-tok", nil)
	srv.Jobs = fakeJobs
	srv.JobActions = actions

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

  await page.goto("http://127.0.0.1:%d/auth?token=log03-pw-tok&next=/jobs", { waitUntil: "networkidle" });
  await page.waitForSelector('[data-job-row="j_fail_01"]');
  await page.waitForSelector('#retry-job-j_fail_01');

  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(80);
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("light"));

  // Click Retry -> swaps to succeeded retry job!
  await page.click('#retry-job-j_fail_01');
  await page.waitForSelector('[data-job-progress-id="j_fail_01_retry_1"][data-job-status="succeeded"]', { timeout: 5000 });

  await browser.close();
  if (errs.length) throw new Error("console errors: " + errs.join("; "));
})().catch(e => { console.error(e); process.exit(1); });
`, port, filepath.Join(outDir, "log03-light.png"), filepath.Join(outDir, "log03-dark.png"))

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright LOG-03 failed: %v\n%s", err, string(out))
	}
	if actions.retried != 1 {
		t.Fatalf("expected 1 retry call, got %d", actions.retried)
	}
}

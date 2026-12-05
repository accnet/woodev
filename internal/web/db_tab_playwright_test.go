//go:build integration

package web

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/cache"
	"github.com/accnet/woodev/internal/database"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
)

type stubDatabaseService struct {
	jobSvc *fakeJobService
	info   database.SiteDBInfo
}

func (s *stubDatabaseService) ExportSiteDB(_ context.Context, slug, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_db_exp_" + slug)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "db.export", TargetID: slug, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubDatabaseService) StreamSiteDBExport(_ context.Context, _ string, dst io.Writer) (string, error) {
	_, _ = dst.Write([]byte("fake-gzip"))
	return "shop.sql.gz", nil
}
func (s *stubDatabaseService) ListSiteDBExports(_ context.Context, _ string) ([]database.ExportFileEntry, error) {
	return s.info.Exports, nil
}
func (s *stubDatabaseService) ImportSiteDB(_ context.Context, slug, _, _ string, _ bool, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_db_imp_" + slug)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "db.import", TargetID: slug, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubDatabaseService) GetSiteDBInfo(_ context.Context, _ string) (database.SiteDBInfo, error) {
	return s.info, nil
}
func (s *stubDatabaseService) ResetSiteDB(_ context.Context, slug, confirm, _ string) (jobs.JobID, error) {
	if confirm != slug {
		return "", fmt.Errorf("mismatch")
	}
	id := jobs.JobID("j_db_rst_" + slug)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "db.reset", TargetID: slug, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubDatabaseService) SetPublishMariaDBPort(_ context.Context, _ int, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_db_pub")
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "stack.publish_mariadb", TargetID: "mariadb", Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubDatabaseService) OpenAdminerForSite(_ context.Context, _ string) (string, error) {
	return database.AdminerURL(8081, s.info.DBUser, s.info.DBName), nil
}
func (s *stubDatabaseService) StopAdminer(_ context.Context) error { return nil }
func (s *stubDatabaseService) EnableSiteRedis(_ context.Context, slug, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_rds_en_" + slug)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "site.redis_enable", TargetID: slug, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubDatabaseService) DisableSiteRedis(_ context.Context, slug, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_rds_dis_" + slug)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "site.redis_disable", TargetID: slug, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubDatabaseService) FlushSiteRedis(_ context.Context, _ string) error { return nil }
func (s *stubDatabaseService) GetSiteRedisStats(_ context.Context, _ string) (cache.DBStats, error) {
	return cache.DBStats{RedisDB: 1, KeyCount: 42, UsedMemoryText: "1.20M", Connected: true}, nil
}

func TestDatabaseTabUIPlaywright(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.sites["woo-db"] = &site.Site{
		ID: "s1", Slug: "woo-db", Name: "Woo DB Store", Domain: "woo-db.localhost",
		Kind: site.KindWooCommerce, RuntimeID: "php-8.3", UID: 20001,
		DBName: "wp_woo_db", DBUser: "u_woo_db", RedisDB: 1,
		Enabled: true, Lifecycle: site.LifecycleReady,
	}

	stubDB := &stubDatabaseService{
		jobSvc: fakeJobs,
		info: database.SiteDBInfo{
			DBName:        "wp_woo_db",
			DBUser:        "u_woo_db",
			InternalHost:  "mariadb",
			InternalPort:  3306,
			HostPublished: false,
			HostAddr:      "127.0.0.1",
			Stats:         database.DBStats{DBName: "wp_woo_db", TableCount: 38, SizeBytes: 14 * 1024 * 1024, HumanSize: "14.00 MiB"},
			Exports: []database.ExportFileEntry{
				{FileName: "woo-db-db-20261205-090000.sql.gz", SizeBytes: 1843200, CreatedAt: "2026-12-05T09:00:00Z"},
			},
		},
	}

	srv := NewServer(port, "db14-pw-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
	srv.Database = stubDB
	srv.SiteExtras = &stubSiteExtras{wsRoot: t.TempDir(), mailpitPort: 8025}
	srv.Stack = &stubStackService{
		initialized: true,
		jobSvc:      fakeJobs,
		snap:        stack.Snapshot{DockerReachable: true, StackHealth: "healthy"},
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

  await page.goto("http://127.0.0.1:%d/auth?token=db14-pw-tok&next=/sites/woo-db?tab=database", { waitUntil: "networkidle" });
  await page.waitForSelector('[data-site-db-tab="true"]');

  // 1. Verify stats & saved export dropdown rendered
  const txt = await page.locator('[data-site-db-tab="true"]').innerText();
  if (!txt.includes("38") || !txt.includes("14.00 MiB")) {
    throw new Error("missing DB stats in tab: " + txt);
  }

  // 2. Click Open Adminer -> renders localhost Adminer link WITHOUT password in URL!
  await page.click('#open-adminer-btn');
  await page.waitForSelector('[data-adminer-ready="true"]', { timeout: 5000 });
  const adminerURL = await page.getAttribute('[data-adminer-url]', 'data-adminer-url');
  if (!adminerURL.includes("server=mariadb") || !adminerURL.includes("username=u_woo_db") || adminerURL.toLowerCase().includes("pass")) {
    throw new Error("invalid Adminer URL: " + adminerURL);
  }

  // Capture Light & Dark screenshots with Adminer active!
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(80);
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("light"));

  // 3. Reset button starts disabled, unlocks ONLY on exact slug match!
  if (!(await page.isDisabled('#reset-db-submit-btn'))) {
    throw new Error("expected Reset Database button disabled initially");
  }
  await page.fill('input[name="confirm_slug"]', 'woo-db');
  if (await page.isDisabled('#reset-db-submit-btn')) {
    throw new Error("expected Reset Database button enabled after typing slug");
  }
  await page.click('#reset-db-submit-btn');
  await page.waitForSelector('[data-job-progress-id="j_db_rst_woo-db"]', { timeout: 5000 });

  await browser.close();
  if (errs.length) throw new Error("console errors: " + errs.join("; "));
})().catch(e => { console.error(e); process.exit(1); });
`, port, filepath.Join(outDir, "db14-light.png"), filepath.Join(outDir, "db14-dark.png"))

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright DB-14 failed: %v\n%s", err, string(out))
	}
}

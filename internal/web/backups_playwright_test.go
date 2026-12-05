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

	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
)

type stubBackupsService struct {
	jobSvc  *fakeJobService
	records []backup.Record
}

func (s *stubBackupsService) ListBackups(_ context.Context, siteSlug string) ([]backup.Record, error) {
	if siteSlug == "" {
		return s.records, nil
	}
	var out []backup.Record
	for _, r := range s.records {
		if r.SiteSlug == siteSlug {
			out = append(out, r)
		}
	}
	return out, nil
}
func (s *stubBackupsService) GetBackup(_ context.Context, id string) (*backup.Record, error) {
	for _, r := range s.records {
		if r.ID == id {
			cp := r
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("not found")
}
func (s *stubBackupsService) BackupStorageStats(_ context.Context) (backup.StorageStats, error) {
	var total int64
	for _, r := range s.records {
		total += r.SizeBytes
	}
	return backup.StorageStats{
		TotalCount:     len(s.records),
		TotalBytes:     total,
		RetentionCount: 5,
	}, nil
}
func (s *stubBackupsService) CreateSiteBackup(_ context.Context, slug string, _ backup.Kind, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_bkp_" + slug)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "backup.create", TargetID: slug, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubBackupsService) VerifyBackup(_ context.Context, id string) (*backup.VerifyResult, error) {
	return &backup.VerifyResult{
		Valid:         true,
		ArchiveSHA256: "sha256:0123456789abcdef0123456789abcdef",
		SizeBytes:     24 * 1024 * 1024,
		Manifest:      backup.Manifest{BackupID: id},
		FilesChecked:  142,
	}, nil
}
func (s *stubBackupsService) RestoreBackup(_ context.Context, req backup.RestoreRequest, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_rst_" + req.BackupID)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "backup.restore", TargetID: req.TargetSlug, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubBackupsService) DeleteBackup(_ context.Context, id string) error {
	var next []backup.Record
	for _, r := range s.records {
		if r.ID != id {
			next = append(next, r)
		}
	}
	s.records = next
	return nil
}

func TestBackupsPagePlaywright(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.sites["woo-main"] = &site.Site{
		ID: "s1", Slug: "woo-main", Name: "Woo Main Store", Domain: "woo-main.localhost",
		Kind: site.KindWooCommerce, RuntimeID: "php-8.3", UID: 20001, Enabled: true, Lifecycle: site.LifecycleReady,
	}
	stubSites.sites["wp-blog"] = &site.Site{
		ID: "s2", Slug: "wp-blog", Name: "WP Blog", Domain: "wp-blog.localhost",
		Kind: site.KindWordPress, RuntimeID: "php-8.3", UID: 20002, Enabled: true, Lifecycle: site.LifecycleReady,
	}

	stubBkp := &stubBackupsService{
		jobSvc: fakeJobs,
		records: []backup.Record{
			{
				ID: "bkp_001", SiteSlug: "woo-main", Kind: backup.KindFull,
				FileName: "woo-main-full-20261205-110000-a1b2.woodev.tar.gz",
				SizeBytes: 24 * 1024 * 1024, Verified: true, CreatedAt: "2026-12-05T11:00:00Z",
				Manifest: backup.Manifest{BackupID: "bkp_001", BackupKind: backup.KindFull, Site: backup.SiteSnapshot{Slug: "woo-main", Domain: "woo-main.localhost"}},
			},
			{
				ID: "bkp_002", SiteSlug: "wp-blog", Kind: backup.KindDB,
				FileName: "wp-blog-db-20261205-103000-c3d4.woodev.tar.gz",
				SizeBytes: 1850 * 1024, Verified: true, CreatedAt: "2026-12-05T10:30:00Z",
				Manifest: backup.Manifest{BackupID: "bkp_002", BackupKind: backup.KindDB, Site: backup.SiteSnapshot{Slug: "wp-blog", Domain: "wp-blog.localhost"}},
			},
		},
	}

	srv := NewServer(port, "bkp05-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
	srv.Backups = stubBkp
	srv.Stack = &stubStackService{
		initialized: true,
		jobSvc:      fakeJobs,
		snap:        stack.Snapshot{DockerReachable: true, StackHealth: "healthy"},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.ListenAndServe(ctx) }()
	time.Sleep(150 * time.Millisecond)

	outDir := filepath.Join("..", "..", "test-results", "bkp-05")
	_ = os.MkdirAll(outDir, 0o755)
	absOutDir, _ := filepath.Abs(outDir)

	script := fmt.Sprintf(`
const { chromium } = require('playwright');
(async () => {
  const browser = await chromium.launch({ headless: true });
  const ctx = await browser.newContext({ viewport: { width: 1360, height: 900 } });
  const page = await ctx.newPage();

  await page.goto('http://127.0.0.1:%d/auth?token=bkp05-tok', { waitUntil: 'networkidle' });
  await page.goto('http://127.0.0.1:%d/backups', { waitUntil: 'networkidle' });

  await page.locator('[data-backup-row="bkp_001"]').waitFor({ state: 'visible', timeout: 5000 });

  // Verify checksum button
  await page.click('[data-backup-verify="bkp_001"]');
  await page.locator('[data-backup-verify-result="ok"]').waitFor({ state: 'visible', timeout: 5000 });

  // Light screenshot
  await page.screenshot({ path: %q, fullPage: true });

  // Dark screenshot
  await page.evaluate(() => {
    document.documentElement.classList.add('dark');
    document.documentElement.setAttribute('data-theme', 'dark');
  });
  await page.screenshot({ path: %q, fullPage: true });

  // Open Restore Modal
  await page.click('[data-backup-restore="bkp_001"]');
  await page.locator('#backup-restore-modal').waitFor({ state: 'visible', timeout: 5000 });
  await page.screenshot({ path: %q, fullPage: true });

  await browser.close();
})().catch(e => { console.error(e); process.exit(1); });
`, port, port,
		filepath.Join(absOutDir, "backups-light.png"),
		filepath.Join(absOutDir, "backups-dark.png"),
		filepath.Join(absOutDir, "backups-restore-modal.png"),
	)

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright BKP-05 failed: %v\nOutput:\n%s", err, string(out))
	}
}

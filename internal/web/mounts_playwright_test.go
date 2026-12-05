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
	"github.com/accnet/woodev/internal/mounts"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
)

type stubMountsService struct {
	jobSvc *fakeJobService
	all    []mounts.Mount
	site   []mounts.SiteAttachment
}

func (s *stubMountsService) ListMounts(_ context.Context) ([]mounts.Mount, error) { return s.all, nil }
func (s *stubMountsService) ListSiteMounts(_ context.Context, _ string) ([]mounts.SiteAttachment, error) {
	return s.site, nil
}
func (s *stubMountsService) MountImpact(_ context.Context) mounts.Impact {
	return mounts.Impact{
		ServicesRecreated: []string{"nginx", "php-8.3"},
		AffectedSites:     []string{"woo-dev"},
	}
}
func (s *stubMountsService) AttachSiteMount(_ context.Context, req mounts.AttachRequest, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_mnt_add_" + req.SiteSlug)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "mounts.apply", TargetID: req.SiteSlug, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubMountsService) DetachSiteMount(_ context.Context, slug, _ string, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_mnt_rm_" + slug)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "mounts.detach", TargetID: slug, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}

func TestMountsTabUIPlaywright(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.sites["woo-dev"] = &site.Site{
		ID: "s1", Slug: "woo-dev", Name: "Woo Dev Store", Domain: "woo-dev.localhost",
		Kind: site.KindWooCommerce, RuntimeID: "php-8.3", UID: 20001, Enabled: true, Lifecycle: site.LifecycleReady,
	}

	stubM := &stubMountsService{
		jobSvc: fakeJobs,
		site: []mounts.SiteAttachment{
			{
				SiteID: "s1", SiteSlug: "woo-dev", MountID: "mnt_active01",
				HostPath: "/home/dev/src/woo-payments-plugin", ContainerDir: "/srv/ext/mnt_active01",
				Kind: mounts.KindPlugin, Mode: mounts.ModeRW, TargetRel: "wp-content/plugins/woo-payments-plugin",
				SymlinkExists: true, SourceMissing: false,
				ACLUndoCmd: `setfacl -R -b "/home/dev/src/woo-payments-plugin"`,
			},
			{
				SiteID: "s1", SiteSlug: "woo-dev", MountID: "mnt_missing02",
				HostPath: "/home/dev/src/moved-theme", ContainerDir: "/srv/ext/mnt_missing02",
				Kind: mounts.KindTheme, Mode: mounts.ModeRO, TargetRel: "wp-content/themes/moved-theme",
				SymlinkExists: true, SourceMissing: true,
			},
		},
		all: []mounts.Mount{
			{
				ID: "mnt_active01", HostPath: "/home/dev/src/woo-payments-plugin",
				Kind: mounts.KindPlugin, Mode: mounts.ModeRW, SourceMissing: false,
				Sites: []mounts.SiteAttachment{{SiteSlug: "woo-dev"}, {SiteSlug: "woo-stage"}},
			},
			{
				ID: "mnt_missing02", HostPath: "/home/dev/src/moved-theme",
				Kind: mounts.KindTheme, Mode: mounts.ModeRO, SourceMissing: true,
				Sites: []mounts.SiteAttachment{{SiteSlug: "woo-dev"}},
			},
		},
	}

	srv := NewServer(port, "mnt03-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
	srv.Mounts = stubM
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

	outDir := filepath.Join("..", "..", "test-results", "mnt-03")
	_ = os.MkdirAll(outDir, 0o755)
	absOutDir, _ := filepath.Abs(outDir)

	script := fmt.Sprintf(`
const { chromium } = require('playwright');
(async () => {
  const browser = await chromium.launch({ headless: true });
  const ctx = await browser.newContext({ viewport: { width: 1360, height: 960 } });
  const page = await ctx.newPage();

  await page.goto('http://127.0.0.1:%d/auth?token=mnt03-tok', { waitUntil: 'networkidle' });
  await page.goto('http://127.0.0.1:%d/sites/woo-dev?tab=mounts', { waitUntil: 'networkidle' });

  await page.locator('[data-site-mounts-tab="true"]').waitFor({ state: 'visible', timeout: 5000 });
  await page.locator('[data-site-mount-row="mnt_active01"]').waitFor({ state: 'visible', timeout: 5000 });
  await page.locator('[data-site-mount-row="mnt_missing02"]').waitFor({ state: 'visible', timeout: 5000 });

  await page.screenshot({ path: %q, fullPage: true });

  await page.evaluate(() => {
    document.documentElement.classList.add('dark');
    document.documentElement.setAttribute('data-theme', 'dark');
  });
  await page.screenshot({ path: %q, fullPage: true });

  await browser.close();
})().catch(e => { console.error(e); process.exit(1); });
`, port, port,
		filepath.Join(absOutDir, "mounts-light.png"),
		filepath.Join(absOutDir, "mounts-dark.png"),
	)

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright MNT-03 failed: %v\nOutput:\n%s", err, string(out))
	}
}

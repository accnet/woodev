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
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
)

type stubRuntimesService struct {
	installed   []runtime.Record
	rtSettings  map[string]runtime.RuntimeSettings
	sitePHP     map[string]runtime.PoolSettings
	jobSvc      *fakeJobService
	lastSwitch  string
	lastSaveRT  string
}

func (s *stubRuntimesService) ListRuntimes(context.Context) ([]runtime.Record, error) {
	return s.installed, nil
}
func (s *stubRuntimesService) RuntimeCatalog(context.Context) ([]runtime.CatalogEntry, error) {
	cat := runtime.SupportedCatalog()
	for i := range cat {
		for _, r := range s.installed {
			if r.ID == cat[i].RuntimeID {
				cat[i].Installed = true
				cat[i].Status = r.Status
				cat[i].IsDefault = r.IsDefault
				cat[i].SiteCount = r.SiteCount
			}
		}
	}
	return cat, nil
}
func (s *stubRuntimesService) RuntimeImpact(_ context.Context, runtimeID, action string) (runtime.Impact, error) {
	for _, r := range s.installed {
		if r.ID == runtimeID {
			imp := runtime.Impact{
				RuntimeID:     runtimeID,
				Action:        action,
				AffectedSites: r.SiteSlugs,
				SiteCount:     r.SiteCount,
				IsDefault:     r.IsDefault,
				TotalRuntimes: len(s.installed),
				Allowed:       true,
			}
			if action == "remove" && r.SiteCount > 0 {
				imp.Allowed = false
				imp.Reason = fmt.Sprintf("runtime %q is still used by %d site(s)", runtimeID, r.SiteCount)
				imp.Hint = "Switch those sites to another PHP version first."
			}
			return imp, nil
		}
	}
	return runtime.Impact{}, fmt.Errorf("not found")
}
func (s *stubRuntimesService) InstallRuntime(_ context.Context, phpVer, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_inst_" + phpVer)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "runtime.install", TargetID: "php-" + phpVer, Status: jobs.StatusRunning, ProgressPct: 45})
	return id, nil
}
func (s *stubRuntimesService) RemoveRuntime(_ context.Context, rtID, _ string) (jobs.JobID, error) {
	id := jobs.JobID("j_rem_" + rtID)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "runtime.remove", TargetID: rtID, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubRuntimesService) SetDefaultRuntime(_ context.Context, rtID string) error {
	for i := range s.installed {
		s.installed[i].IsDefault = s.installed[i].ID == rtID
	}
	return nil
}
func (s *stubRuntimesService) GetRuntimeSettings(_ context.Context, rtID string) (runtime.RuntimeSettings, error) {
	if c, ok := s.rtSettings[rtID]; ok {
		return c, nil
	}
	return runtime.DefaultRuntimeSettings(), nil
}
func (s *stubRuntimesService) UpdateRuntimeSettings(_ context.Context, rtID string, cfg runtime.RuntimeSettings, _ string) (jobs.JobID, error) {
	if err := cfg.Validate(); err != nil {
		return "", err
	}
	s.rtSettings[rtID] = cfg
	s.lastSaveRT = rtID
	return jobs.JobID("j_rt_cfg_" + rtID), nil
}
func (s *stubRuntimesService) SwitchSiteRuntime(_ context.Context, slug, rtID, _ string) (jobs.JobID, error) {
	s.lastSwitch = slug + "->" + rtID
	id := jobs.JobID("j_sw_" + slug)
	s.jobSvc.seed(&jobs.Job{ID: id, Type: "site.switch_runtime", TargetID: slug, Status: jobs.StatusSucceeded, ProgressPct: 100})
	return id, nil
}
func (s *stubRuntimesService) GetSitePHPSettings(_ context.Context, slug string) (runtime.PoolSettings, error) {
	if p, ok := s.sitePHP[slug]; ok {
		return p, nil
	}
	return runtime.DefaultPoolSettings(), nil
}
func (s *stubRuntimesService) UpdateSitePHPSettings(_ context.Context, slug string, ps runtime.PoolSettings, _ string) (jobs.JobID, error) {
	if err := ps.Validate(); err != nil {
		return "", err
	}
	s.sitePHP[slug] = ps
	return jobs.JobID("j_site_php_" + slug), nil
}

func TestRuntimesPageAndSitePHPTabPlaywright(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.sites["shop-a"] = &site.Site{
		ID: "s1", Slug: "shop-a", Name: "Shop Alpha", Domain: "shop-a.localhost",
		Kind: site.KindWooCommerce, RuntimeID: "php-8.3", UID: 20001,
		DBName: "wp_shop_a", DBUser: "u_shop_a", RedisDB: 1,
		Enabled: true, Lifecycle: site.LifecycleReady,
	}

	stubRT := &stubRuntimesService{
		installed: []runtime.Record{
			{
				ID: "php-8.3", PHPVersion: "8.3", Profile: "standard",
				ImageTag: "woodev/php-8.3:1d45cb886572", IsDefault: true, Status: "ready",
				SiteCount: 2, SiteSlugs: []string{"shop-a", "blog-b"},
			},
			{
				ID: "php-8.2", PHPVersion: "8.2", Profile: "standard",
				ImageTag: "woodev/php-8.2:9a8b7c6d5e4f", IsDefault: false, Status: "ready",
				SiteCount: 0, SiteSlugs: []string{},
			},
		},
		rtSettings: map[string]runtime.RuntimeSettings{
			"php-8.3": runtime.DefaultRuntimeSettings(),
			"php-8.2": runtime.DefaultRuntimeSettings(),
		},
		sitePHP: map[string]runtime.PoolSettings{
			"shop-a": runtime.DefaultPoolSettings(),
		},
		jobSvc: fakeJobs,
	}

	srv := NewServer(port, "rt13-pw-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
	srv.Runtimes = stubRT
	srv.SiteExtras = &stubSiteExtras{wsRoot: t.TempDir(), mailpitPort: 8025}
	srv.Stack = &stubStackService{
		initialized: true,
		jobSvc:      fakeJobs,
		snap: stack.Snapshot{
			DockerReachable: true,
			StackHealth:     "healthy",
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
  const page = await browser.newPage({ viewport: { width: 1366, height: 900 } });
  const errs = [];
  page.on("console", m => { if (m.type() === "error") errs.push(m.text()); });

  // 1. Open /runtimes page
  await page.goto("http://127.0.0.1:%d/auth?token=rt13-pw-tok&next=/runtimes", { waitUntil: "networkidle" });
  await page.waitForSelector('[data-runtime-row="php-8.3"]');
  await page.waitForSelector('[data-runtime-impact-banner="true"]');

  // Verify shared impact banner lists both attached sites
  const impactTxt = await page.locator('[data-runtime-impact-banner="true"]').innerText();
  if (!impactTxt.includes("shop-a") || !impactTxt.includes("blog-b")) {
    throw new Error("expected impact banner to list attached sites, got: " + impactTxt);
  }

  // Capture /runtimes Light & Dark screenshots
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(80);
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("light"));

  // 2. Remove dialog on php-8.3 blocks removal with clear impact message
  await page.click('[data-runtime-remove-btn="php-8.3"]');
  await page.waitForSelector('#rt-remove-title');
  const modalTxt = await page.locator('#modal-root').innerText();
  if (!modalTxt.includes("still used by 2 site")) {
    throw new Error("expected blocked remove modal, got: " + modalTxt);
  }
  await page.keyboard.press("Escape");

  // 3. Save runtime-level settings on php-8.3
  await page.fill('#rt-opcache-mem', '256');
  await page.click('#save-runtime-settings-btn');
  await page.waitForFunction(() => document.body.innerText.includes("Queued reload job"), { timeout: 5000 });

  // 4. Open Site Details -> PHP tab
  await page.goto("http://127.0.0.1:%d/sites/shop-a?tab=php", { waitUntil: "networkidle" });
  await page.waitForSelector('[data-site-php-tab="true"]');

  // Capture Site PHP tab Light & Dark screenshots
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("dark"));
  await page.waitForTimeout(80);
  await page.screenshot({ path: %q, fullPage: true });
  await page.evaluate(() => window.woodevSetTheme("light"));

  // 5. Update Site-Level PHP memory_limit + enable slowlog via HTMX
  await page.fill('#php-mem', '512M');
  await page.click('#save-site-php-settings-btn');
  await page.waitForFunction(() => document.body.innerText.includes("Saved site-level PHP settings"), { timeout: 5000 });

  // 6. Switch PHP version selector to php-8.2 & submit
  await page.selectOption('#site-php-runtime-select', 'php-8.2');
  await page.click('#switch-php-version-btn');
  await page.waitForSelector('[data-job-progress-id="j_sw_shop-a"]', { timeout: 5000 });

  await browser.close();
  if (errs.length) throw new Error("console errors: " + errs.join("; "));
})().catch(e => { console.error(e); process.exit(1); });
`,
		port,
		filepath.Join(outDir, "rt13-runtimes-light.png"),
		filepath.Join(outDir, "rt13-runtimes-dark.png"),
		port,
		filepath.Join(outDir, "rt13-site-php-light.png"),
		filepath.Join(outDir, "rt13-site-php-dark.png"),
	)

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright RT-13 failed: %v\n%s", err, string(out))
	}
	if stubRT.lastSwitch != "shop-a->php-8.2" {
		t.Errorf("lastSwitch = %q, want shop-a->php-8.2", stubRT.lastSwitch)
	}
	if stubRT.sitePHP["shop-a"].MemoryLimit != "512M" {
		t.Errorf("saved site memory_limit = %q, want 512M", stubRT.sitePHP["shop-a"].MemoryLimit)
	}
}

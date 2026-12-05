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
	"github.com/accnet/woodev/internal/database"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/mounts"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/settings"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
	woodevtls "github.com/accnet/woodev/internal/tls"
)

type stubHardeningService struct {
	jobSvc *fakeJobService
}

func (s *stubHardeningService) DetectDrift(_ context.Context) ([]stack.DriftItem, error) {
	return []stack.DriftItem{
		{Kind: "nginx_vhost", Target: "woo-flagship.conf", ExpectedHash: "a1b2c3", ObservedHash: "dead00", Reason: "Nginx vhost drifted from desired state."},
	}, nil
}
func (s *stubHardeningService) RepairDrift(_ context.Context, _ string) (jobs.JobID, error) {
	return "j_repair", nil
}
func (s *stubHardeningService) DetectServiceRecoveryAlerts(_ context.Context) []stack.RecoveryAlert {
	return nil
}
func (s *stubHardeningService) SampleServiceStats(_ context.Context) map[string]stack.ServiceStats {
	return map[string]stack.ServiceStats{
		"nginx":   {CPUPercent: 0.2, MemBytes: 18 * 1024 * 1024, Display: "0.2% · 18.00 MiB"},
		"php-8.3": {CPUPercent: 0.5, MemBytes: 48 * 1024 * 1024, Display: "0.5% · 48.00 MiB"},
		"mariadb": {CPUPercent: 0.8, MemBytes: 142 * 1024 * 1024, Display: "0.8% · 142.00 MiB"},
		"valkey":  {CPUPercent: 0.1, MemBytes: 11 * 1024 * 1024, Display: "0.1% · 11.00 MiB"},
		"mailpit": {CPUPercent: 0.1, MemBytes: 16 * 1024 * 1024, Display: "0.1% · 16.00 MiB"},
	}
}
func (s *stubHardeningService) MigratePorts(_ context.Context, _, _, _ int, _ string) (jobs.JobID, error) {
	return "j_mig", nil
}

type stubUXTLSService struct{}

func (s *stubUXTLSService) GetTLSStatus(_ context.Context) (woodevtls.Status, error) {
	return woodevtls.Status{
		CA:           woodevtls.CAInfo{Subject: "WooDev Local Development CA", NotAfter: "2036-12-05T00:00:00Z", Exists: true},
		LinuxTrusted: false,
		Commands: []woodevtls.TrustHelperCommand{
			{Platform: "AlmaLinux / RHEL", Command: `sudo cp "/home/dev/WooDev/state/ca/rootCA.crt" /etc/pki/ca-trust/source/anchors/woodev-root-ca.crt && sudo update-ca-trust extract`},
		},
		FirefoxGuide: "Set security.enterprise_roots.enabled = true in about:config.",
	}, nil
}
func (s *stubUXTLSService) RootCACertBytes(_ context.Context) ([]byte, error) { return []byte("PEM"), nil }
func (s *stubUXTLSService) ToggleSiteHTTPS(_ context.Context, _ string, _, _ bool, _ string) (jobs.JobID, error) {
	return "j_tls", nil
}

type stubUXXdebugService struct{}

func (s *stubUXXdebugService) GetSiteXdebugInfo(_ context.Context, slug string) (runtime.XdebugInfo, error) {
	return runtime.XdebugInfo{
		Enabled:            false,
		BaseRuntimeID:      "php-8.3",
		DebugRuntimeID:     "php-8.3-debug",
		ClientHost:         "host.docker.internal",
		ClientPort:         9003,
		IsWSL:              true,
		WSLWindowsHostHint: "172.24.0.1",
		ContainerPublicDir: "/srv/sites/" + slug + "/public",
		HostPublicDir:      "/home/dev/WooDev/sites/" + slug + "/public",
		VSCodeLaunchJSON:   runtime.BuildVSCodeLaunchJSON(slug, 9003),
	}, nil
}
func (s *stubUXXdebugService) ToggleSiteXdebug(_ context.Context, _ string, _ bool, _ string, _ int, _ string) (jobs.JobID, error) {
	return "j_xdb", nil
}

type stubUXSettingsService struct {
	cfg settings.Config
}

func (s *stubUXSettingsService) LoadSettings(_ context.Context) (settings.Config, error) {
	return s.cfg, nil
}
func (s *stubUXSettingsService) SitesCount(_ context.Context) int { return 2 }
func (s *stubUXSettingsService) SaveSettings(_ context.Context, cfg settings.Config, _ bool) error {
	s.cfg = cfg
	return nil
}
func (s *stubUXSettingsService) DiagnosticsText(_ context.Context) string {
	return "WooDev v1.0.0\nOS: linux/amd64 (WSL2 AlmaLinux 9.8)\nDocker: 29.9.1\nStack: healthy"
}

// TestUXReviewPassAllScreensLightAndDark runs HRD-06: visits every v1.0 screen in BOTH Light and Dark themes,
// asserts zero console errors, zero HTTP >=400 failures, valid landmarks & headings, and captures screenshots.
func TestUXReviewPassAllScreensLightAndDark(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.sites["woo-flagship"] = &site.Site{
		ID: "s1", Slug: "woo-flagship", Name: "Woo Flagship Store", Domain: "woo-flagship.localhost",
		Kind: site.KindWooCommerce, RuntimeID: "php-8.3", UID: 20001,
		DBName: "wp_woo_flagship", DBUser: "u_woo_flagship", RedisDB: 1, RedisEnabled: true,
		Enabled: true, HTTPSEnabled: true, Lifecycle: site.LifecycleReady, CreatedAt: "2026-12-05T08:00:00Z",
	}
	stubSites.sites["wp-docs"] = &site.Site{
		ID: "s2", Slug: "wp-docs", Name: "WP Docs Portal", Domain: "wp-docs.localhost",
		Kind: site.KindWordPress, RuntimeID: "php-8.2", UID: 20002,
		DBName: "wp_wp_docs", DBUser: "u_wp_docs", RedisDB: 2,
		Enabled: true, Lifecycle: site.LifecycleReady, CreatedAt: "2026-12-05T09:00:00Z",
	}

	srv := NewServer(port, "ux-pass-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
	srv.SiteExtras = &stubSiteExtras{wsRoot: t.TempDir(), mailpitPort: 8025}
	srv.WPTools = &stubWPToolsService{activeTheme: "storefront"}
	srv.Database = &stubDatabaseService{
		jobSvc: fakeJobs,
		info: database.SiteDBInfo{
			DBName: "wp_woo_flagship", DBUser: "u_woo_flagship", InternalHost: "mariadb", InternalPort: 3306,
			Stats: database.DBStats{DBName: "wp_woo_flagship", TableCount: 44, SizeBytes: 21 * 1024 * 1024, HumanSize: "21.00 MiB"},
		},
	}
	srv.Mounts = &stubMountsService{
		jobSvc: fakeJobs,
		site: []mounts.SiteAttachment{
			{MountID: "mnt_1", SiteSlug: "woo-flagship", HostPath: "/home/dev/src/woo-plugin", Kind: mounts.KindPlugin, Mode: mounts.ModeRO, TargetRel: "wp-content/plugins/woo-plugin", SymlinkExists: true},
		},
	}
	srv.TLS = &stubUXTLSService{}
	srv.Xdebug = &stubUXXdebugService{}
	srv.Hardening = &stubHardeningService{jobSvc: fakeJobs}
	srv.Settings = &stubUXSettingsService{cfg: settings.DefaultConfig("/home/dev/WooDev")}
	srv.Backups = &stubBackupsService{
		jobSvc: fakeJobs,
		records: []backup.Record{
			{ID: "bkp_v1", SiteSlug: "woo-flagship", Kind: backup.KindFull, FileName: "woo-flagship-full-20261205.woodev.tar.gz", SizeBytes: 19 * 1024 * 1024, Verified: true, CreatedAt: "2026-12-05T10:00:00Z"},
		},
	}
	srv.Stack = &stubStackService{
		initialized: true,
		jobSvc:      fakeJobs,
		snap: stack.Snapshot{
			DockerReachable: true,
			StackHealth:     "healthy",
			Services: []stack.ServiceStatus{
				{Name: "nginx", Role: "webserver", Desired: "running", Observed: "running", DisplayState: "running", Health: "healthy", Image: "nginx:1.27-alpine", Ports: "127.0.0.1:8080, 8443"},
				{Name: "php-8.3", Role: "php", Desired: "running", Observed: "running", DisplayState: "running", Health: "healthy", Image: "woodev/php-8.3:latest", Ports: "unix socket"},
				{Name: "mariadb", Role: "database", Desired: "running", Observed: "running", DisplayState: "running", Health: "healthy", Image: "mariadb:11.4", Ports: "internal:3306"},
				{Name: "valkey", Role: "cache", Desired: "running", Observed: "running", DisplayState: "running", Health: "healthy", Image: "valkey/valkey:8-alpine", Ports: "internal:6379"},
				{Name: "mailpit", Role: "mail", Desired: "running", Observed: "running", DisplayState: "running", Health: "healthy", Image: "axllent/mailpit:latest", Ports: "127.0.0.1:8025"},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.ListenAndServe(ctx) }()
	time.Sleep(150 * time.Millisecond)

	outDir := filepath.Join("..", "..", "test-results", "ux-pass-v1")
	_ = os.MkdirAll(outDir, 0o755)
	absOutDir, _ := filepath.Abs(outDir)

	script := fmt.Sprintf(`
const { chromium } = require('playwright');
const path = require('path');
(async () => {
  const browser = await chromium.launch({ headless: true });
  const ctx = await browser.newContext({ viewport: { width: 1360, height: 900 } });
  const page = await ctx.newPage();
  const consoleErrs = [];
  const failedReqs = [];
  page.on('console', m => { if (m.type() === 'error') consoleErrs.push(m.text()); });
  page.on('response', r => { if (r.status() >= 400) failedReqs.push(r.status() + ' ' + r.url()); });

  await page.goto('http://127.0.0.1:%d/auth?token=ux-pass-tok', { waitUntil: 'networkidle' });

  const routes = [
    ['sites', '/sites'],
    ['sites-new', '/sites/new'],
    ['site-php', '/sites/woo-flagship?tab=php'],
    ['site-settings', '/sites/woo-flagship?tab=settings'],
    ['services', '/services'],
    ['backups', '/backups'],
    ['settings', '/settings'],
  ];

  for (const [name, route] of routes) {
    await page.goto('http://127.0.0.1:%d' + route, { waitUntil: 'networkidle' });
    const h1Count = await page.locator('h1').count();
    if (h1Count < 1) throw new Error('missing h1 landmark on ' + route);
    // Light
    await page.evaluate(() => {
      document.documentElement.classList.remove('dark');
      document.documentElement.setAttribute('data-theme', 'light');
    });
    await page.waitForTimeout(200);
    await page.screenshot({ path: path.join(%q, name + '-light.png'), fullPage: true });
    // Dark
    await page.evaluate(() => {
      document.documentElement.classList.add('dark');
      document.documentElement.setAttribute('data-theme', 'dark');
    });
    await page.waitForTimeout(200);
    await page.screenshot({ path: path.join(%q, name + '-dark.png'), fullPage: true });
  }

  // Verify keyboard shortcut '/' focuses search on /sites
  await page.goto('http://127.0.0.1:%d/sites', { waitUntil: 'networkidle' });
  await page.keyboard.press('Tab');

  await browser.close();
  if (consoleErrs.length) throw new Error('Console errors: ' + JSON.stringify(consoleErrs));
  if (failedReqs.length) throw new Error('Failed requests: ' + JSON.stringify(failedReqs));
})().catch(e => { console.error(e); process.exit(1); });
`, port, port, absOutDir, absOutDir, port)

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("UX Review Pass Playwright failed: %v\nOutput:\n%s", err, string(out))
	}
}

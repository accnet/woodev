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

	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/wordpress"
)

type stubWPToolsService struct {
	pluginsDisabled bool
	activeTheme     string
	prevTheme       string
	lastPass        string
}

func (s *stubWPToolsService) GetSiteWPRecoveryStatus(_ context.Context, _ string) (wordpress.RecoveryStatus, error) {
	return wordpress.RecoveryStatus{
		PluginsDisabled: s.pluginsDisabled,
		ActiveTheme:     s.activeTheme,
		PreviousTheme:   s.prevTheme,
		AdminUser:       "admin",
	}, nil
}
func (s *stubWPToolsService) ClearSiteCaches(_ context.Context, _ string) (wordpress.ClearCacheResult, error) {
	return wordpress.ClearCacheResult{
		ObjectFlushed: true, TransientFlushed: true, RewriteFlushed: true,
		Summary: "Cleared object cache, transients, rewrite rules.",
	}, nil
}
func (s *stubWPToolsService) DisableSitePlugins(_ context.Context, _ string) (wordpress.RecoveryStatus, error) {
	s.pluginsDisabled = true
	return s.GetSiteWPRecoveryStatus(context.Background(), "")
}
func (s *stubWPToolsService) RestoreSitePlugins(_ context.Context, _ string) (wordpress.RecoveryStatus, error) {
	s.pluginsDisabled = false
	return s.GetSiteWPRecoveryStatus(context.Background(), "")
}
func (s *stubWPToolsService) SwitchSiteDefaultTheme(_ context.Context, _ string) (wordpress.RecoveryStatus, error) {
	s.prevTheme = s.activeTheme
	s.activeTheme = "twentytwentyfive"
	return s.GetSiteWPRecoveryStatus(context.Background(), "")
}
func (s *stubWPToolsService) RestoreSitePreviousTheme(_ context.Context, _ string) (wordpress.RecoveryStatus, error) {
	s.activeTheme = s.prevTheme
	s.prevTheme = ""
	return s.GetSiteWPRecoveryStatus(context.Background(), "")
}
func (s *stubWPToolsService) ResetSiteWPAdminPassword(_ context.Context, slug, _ string) (wordpress.ResetAdminPasswordResult, error) {
	s.lastPass = "WpRecov#2026!Safe99"
	return wordpress.ResetAdminPasswordResult{
		AdminUser:   "admin",
		NewPassword: s.lastPass,
		BackupFile:  slug + "-pre-pwreset-20261205.sql.gz",
	}, nil
}

func TestWPToolsRecoveryUIPlaywright(t *testing.T) {
	nodePath := resolvePlaywrightNodePath(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.sites["wp-recov"] = &site.Site{
		ID: "s1", Slug: "wp-recov", Name: "WP Recovery Store", Domain: "wp-recov.localhost",
		Kind: site.KindWooCommerce, RuntimeID: "php-8.3", UID: 20001,
		DBName: "wp_wp_recov", DBUser: "u_wp_recov", RedisDB: 1, RedisEnabled: true,
		Enabled: true, Lifecycle: site.LifecycleReady,
	}

	srv := NewServer(port, "wp10-pw-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
	srv.WPTools = &stubWPToolsService{activeTheme: "storefront"}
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

	outDir := filepath.Join("..", "..", "test-results", "wp-10")
	_ = os.MkdirAll(outDir, 0o755)
	absOutDir, _ := filepath.Abs(outDir)

	script := fmt.Sprintf(`
const { chromium } = require('playwright');
(async () => {
  const browser = await chromium.launch({ headless: true });
  const ctx = await browser.newContext({ viewport: { width: 1360, height: 960 } });
  const page = await ctx.newPage();

  await page.goto('http://127.0.0.1:%d/auth?token=wp10-pw-tok', { waitUntil: 'networkidle' });
  await page.goto('http://127.0.0.1:%d/sites/wp-recov?tab=overview', { waitUntil: 'networkidle' });

  await page.locator('[data-wp-tools-card="true"]').waitFor({ state: 'visible', timeout: 5000 });

  // 1. Clear caches
  await page.click('#wp-clear-cache-btn');
  await page.locator('[data-wp-tools-status="ok"]').filter({ hasText: 'Cleared object cache' }).waitFor({ timeout: 5000 });

  // 2. Disable plugins -> Restore plugins
  await page.click('#wp-disable-plugins-btn');
  await page.locator('#wp-restore-plugins-btn').waitFor({ state: 'visible', timeout: 5000 });

  // 3. Switch to default theme -> Restore theme
  await page.click('#wp-default-theme-btn');
  await page.locator('#wp-restore-theme-btn').waitFor({ state: 'visible', timeout: 5000 });

  // 4. Reset admin password -> reveals generated password + pre-reset backup notice
  await page.click('#wp-reset-password-btn');
  const pwText = (await page.locator('[data-wp-new-password="true"]').textContent()).trim();
  if (pwText !== 'WpRecov#2026!Safe99') throw new Error('unexpected revealed password: ' + pwText);

  // Capture Light screenshot showing active recovery badges + revealed new password
  await page.locator('[data-wp-tools-card="true"]').scrollIntoViewIfNeeded();
  await page.screenshot({ path: %q, fullPage: true });

  // Switch to Dark mode and capture Dark screenshot
  await page.evaluate(() => {
    document.documentElement.classList.add('dark');
    document.documentElement.setAttribute('data-theme', 'dark');
  });
  await page.screenshot({ path: %q, fullPage: true });

  // Undo plugins + theme back to clean state
  await page.click('#wp-restore-plugins-btn');
  await page.locator('#wp-disable-plugins-btn').waitFor({ state: 'visible', timeout: 5000 });
  await page.click('#wp-restore-theme-btn');
  await page.locator('#wp-default-theme-btn').waitFor({ state: 'visible', timeout: 5000 });

  await browser.close();
})().catch(e => { console.error(e); process.exit(1); });
`, port, port,
		filepath.Join(absOutDir, "wp-tools-light.png"),
		filepath.Join(absOutDir, "wp-tools-dark.png"),
	)

	cmd := exec.CommandContext(ctx, "node", "-e", script)
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright WP-10 test failed: %v\nOutput:\n%s", err, string(out))
	}
}

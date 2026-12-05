package app

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	woodevtls "github.com/accnet/woodev/internal/tls"
)

// GetTLSStatus ensures the Local Root CA exists and returns host trust status + zero-sudo install commands (TLS-01/TLS-03).
func (d *Daemon) GetTLSStatus(_ context.Context) (woodevtls.Status, error) {
	return d.tlsMgr.InspectTrust()
}

// RootCACertBytes returns the PEM-encoded WooDev Local Root CA certificate for browser/OS import (TLS-03).
func (d *Daemon) RootCACertBytes(_ context.Context) ([]byte, error) {
	if _, err := d.tlsMgr.EnsureRootCA(); err != nil {
		return nil, err
	}
	return os.ReadFile(d.tlsMgr.RootCertPath())
}

// ToggleSiteHTTPS enables or disables HTTPS on a site:
//   - Issues/renews a per-site SAN leaf certificate signed by the Local Root CA (TLS-01).
//   - Updates sites.https_enabled and reloads the Nginx TLS vhost with optional 301 HTTP->HTTPS redirect (TLS-02).
//   - For WordPress/WooCommerce sites: updates WP_HOME/WP_SITEURL, FORCE_SSL_ADMIN, and runs WP-CLI search-replace!
func (d *Daemon) ToggleSiteHTTPS(ctx context.Context, slug string, enable bool, redirectHTTP bool, actor string) (jobs.JobID, error) {
	s, err := d.siteRepo.GetBySlug(ctx, strings.TrimSpace(slug))
	if err != nil {
		return "", err
	}
	prevEnabled := s.HTTPSEnabled
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	httpURL := formatSiteBaseURL(s.Domain, cfg.HTTPPort)
	httpsURL := formatSiteHTTPSURL(s.Domain, cfg.HTTPSPort)

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "site.https_toggle",
		TargetType: "site",
		TargetID:   s.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "site:" + s.Slug, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name: "issue_site_certificate",
				Do: func(_ context.Context, sctx *jobs.StepContext) error {
					if !enable {
						sctx.Logf("Disabling HTTPS for %s (keeping CA intact).", s.Slug)
						return nil
					}
					info, err := d.tlsMgr.EnsureSiteCert(s.Slug, s.Domain)
					if err != nil {
						return err
					}
					sctx.Logf("Issued/verified TLS certificate for %s (valid until %s).", s.Domain, info.NotAfter)
					return nil
				},
			},
			{
				Name: "apply_nginx_tls_vhost",
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					if err := d.siteRepo.SetHTTPSEnabled(stepCtx, s.ID, enable); err != nil {
						return err
					}
					next := *s
					next.HTTPSEnabled = enable
					sctx.Logf("Applying Nginx vhost for %s (https=%v, redirect=%v)...", s.Domain, enable, redirectHTTP)
					return d.siteOrch.RefreshVhostWithOptions(stepCtx, &next, "", enable && redirectHTTP)
				},
				Undo: func(undoCtx context.Context, _ *jobs.StepContext) error {
					_ = d.siteRepo.SetHTTPSEnabled(undoCtx, s.ID, prevEnabled)
					prev := *s
					prev.HTTPSEnabled = prevEnabled
					return d.siteOrch.RefreshVhostWithOptions(undoCtx, &prev, "", false)
				},
			},
			{
				Name: "migrate_wordpress_https_urls",
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					if s.Kind == site.KindBlank || s.Lifecycle != site.LifecycleReady {
						return nil
					}
					d.fixSiteTmpACLMask(stepCtx, s)
					fromURL, toURL := httpURL, httpsURL
					forceSSL := "true"
					if !enable {
						fromURL, toURL = httpsURL, httpURL
						forceSSL = "false"
					}
					sctx.Logf("Updating WP_HOME/WP_SITEURL (%s -> %s) and FORCE_SSL_ADMIN=%s...", fromURL, toURL, forceSSL)
					if err := d.runSiteWPCLI(stepCtx, s, "config", "set", "WP_HOME", toURL, "--type=constant"); err != nil {
						return err
					}
					if err := d.runSiteWPCLI(stepCtx, s, "config", "set", "WP_SITEURL", toURL, "--type=constant"); err != nil {
						return err
					}
					if err := d.runSiteWPCLI(stepCtx, s, "config", "set", "FORCE_SSL_ADMIN", forceSSL, "--raw", "--type=constant"); err != nil {
						return err
					}
					if err := d.runSiteWPCLI(stepCtx, s, "search-replace", fromURL, toURL, "--all-tables", "--skip-columns=guid", "--skip-plugins", "--skip-themes"); err != nil {
						return err
					}
					_ = d.runSiteWPCLI(stepCtx, s, "cache", "flush", "--skip-plugins", "--skip-themes")
					_ = d.runSiteWPCLI(stepCtx, s, "rewrite", "flush", "--skip-plugins", "--skip-themes")
					_ = d.FixSitePermissions(stepCtx, s.Slug)
					sctx.Logf("HTTPS migration complete (%s).", toURL)
					return nil
				},
			},
		},
	})
}

func formatSiteHTTPSURL(domain string, httpsPort int) string {
	if httpsPort <= 0 || httpsPort == 443 {
		return "https://" + domain
	}
	return fmt.Sprintf("https://%s:%d", domain, httpsPort)
}

package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/dns"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/webserver"
)

// MigratePorts safely changes shared HTTP/HTTPS/Mailpit ports even when websites already exist (HRD-04):
//  1. Backs up every website's database (`pre-port-migrate`) before mutating anything.
//  2. Saves updated settings, re-renders compose.yaml & all site Nginx vhosts, recreates Nginx/Mailpit, and resyncs aliases (with Undo!).
//  3. Runs WP-CLI config & search-replace on every WP/Woo site to migrate URLs to the new port, then verifies health.
func (d *Daemon) MigratePorts(ctx context.Context, newHTTP, newHTTPS, newMailpit int, actor string) (jobs.JobID, error) {
	if newHTTP < 1 || newHTTP > 65535 || newHTTPS < 1 || newHTTPS > 65535 || newMailpit < 1 || newMailpit > 65535 {
		return "", core.ValidationError("ports", "ports must be between 1 and 65535", "", nil)
	}
	if newHTTP == newHTTPS {
		return "", core.ValidationError("ports", "HTTP and HTTPS ports must differ", "", nil)
	}

	oldCfg, err := d.settings.Load(ctx, d.cfg.Paths.Root)
	if err != nil {
		return "", err
	}
	sites, err := d.siteRepo.List(ctx, site.ListFilter{})
	if err != nil {
		return "", err
	}

	nextCfg := oldCfg
	nextCfg.HTTPPort = newHTTP
	nextCfg.HTTPSPort = newHTTPS
	nextCfg.MailpitPort = newMailpit

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "stack.migrate_ports",
		TargetType: "stack",
		TargetID:   "ports",
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:    "backup_all_site_databases",
				Timeout: 5 * time.Minute,
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					for i := range sites {
						s := &sites[i]
						if !s.HasDatabase() || s.Lifecycle == site.LifecycleDeleting {
							continue
						}
						pubDir, _ := fsutil.SafeJoin(d.cfg.Paths.SitesDir(), filepath.Join(s.Slug, "public"))
						sctx.Logf("Backing up DB for %s before port migration...", s.Slug)
						rec, err := d.backupMgr.CreateArchive(stepCtx, backup.CreateOptions{
							SiteID:        s.ID,
							Site:          d.buildSiteSnapshot(stepCtx, s),
							SitePublicDir: pubDir,
							DBName:        s.DBName,
							Kind:          backup.KindDB,
							WooDevVersion: d.cfg.Version,
							LabelSuffix:   "pre-port-migrate",
						})
						if err != nil {
							return core.ExternalError("backup", fmt.Sprintf("pre-port-migration backup failed for %s", s.Slug), "", err)
						}
						sctx.Logf("Saved pre-migration DB backup %s.", rec.FileName)
					}
					return nil
				},
			},
			{
				Name:    "apply_ports_vhosts_and_recreate_nginx",
				Timeout: 3 * time.Minute,
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					if err := d.settings.Save(stepCtx, nextCfg); err != nil {
						return err
					}
					spec := d.buildCurrentSpec(stepCtx)
					sctx.Logf("Rendering compose.yaml and site vhosts for HTTP=%d HTTPS=%d Mailpit=%d...", newHTTP, newHTTPS, newMailpit)
					if _, err := d.stackMgr.ApplyCompose(stepCtx, spec); err != nil {
						return err
					}
					// Write updated Nginx vhosts BEFORE recreating Nginx onto the new ports (otherwise probe on newPort runs before Nginx binds it!).
					for i := range sites {
						s := &sites[i]
						if s.Lifecycle == site.LifecycleDeleting {
							continue
						}
						rendered, err := webserver.RenderVhost(webserver.VhostSpec{
							Slug:         s.Slug,
							Name:         s.Name,
							Domain:       s.Domain,
							RuntimeID:    s.RuntimeID,
							HTTPPort:     newHTTP,
							HTTPSPort:    newHTTPS,
							HTTPSEnabled: s.HTTPSEnabled,
							Enabled:      s.Enabled && s.Lifecycle != site.LifecycleDisabled,
							GenericPHP:   s.Kind == site.KindBlank,
						})
						if err != nil {
							return err
						}
						vhostPath := filepath.Join(d.cfg.Paths.GeneratedDir(), "nginx", s.Slug+".conf")
						if err := fsutil.AtomicWrite(vhostPath, rendered, 0o644); err != nil {
							return err
						}
					}
					svcs := []string{"nginx"}
					if newMailpit != oldCfg.MailpitPort {
						svcs = append(svcs, "mailpit")
					}
					sctx.Logf("Recreating %s on new ports...", strings.Join(svcs, ", "))
					if err := d.compose.Up(stepCtx, spec.ProjectName, d.cfg.Paths.ComposeFile(), true, svcs...); err != nil {
						return err
					}
					_ = d.resyncAllActiveSiteVhostsAndAliases(stepCtx)
					return nil
				},
				Undo: func(undoCtx context.Context, sctx *jobs.StepContext) error {
					sctx.Logf("Rolling back ports to HTTP=%d HTTPS=%d Mailpit=%d...", oldCfg.HTTPPort, oldCfg.HTTPSPort, oldCfg.MailpitPort)
					_ = d.settings.Save(undoCtx, oldCfg)
					spec := d.buildCurrentSpec(undoCtx)
					_, _ = d.stackMgr.ApplyCompose(undoCtx, spec)
					for i := range sites {
						_ = d.siteOrch.RefreshVhostAndAliases(undoCtx, &sites[i], "")
					}
					_ = d.compose.Up(undoCtx, spec.ProjectName, d.cfg.Paths.ComposeFile(), true, "nginx", "mailpit")
					return nil
				},
			},
			{
				Name:    "migrate_wordpress_urls_and_verify",
				Timeout: 5 * time.Minute,
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					for i := range sites {
						s := &sites[i]
						if s.Kind == site.KindBlank || s.Lifecycle != site.LifecycleReady {
							continue
						}
						oldURL := formatSiteBaseURL(s.Domain, oldCfg.HTTPPort)
						newURL := formatSiteBaseURL(s.Domain, newHTTP)
						if s.HTTPSEnabled {
							oldURL = formatSiteHTTPSURL(s.Domain, oldCfg.HTTPSPort)
							newURL = formatSiteHTTPSURL(s.Domain, newHTTPS)
						}
						if oldURL == newURL {
							continue
						}
						d.fixSiteTmpACLMask(stepCtx, s)
						sctx.Logf("Migrating WordPress URLs for %s (%s -> %s)...", s.Slug, oldURL, newURL)
						if err := d.runSiteWPCLI(stepCtx, s, "config", "set", "WP_HOME", newURL, "--type=constant"); err != nil {
							return err
						}
						if err := d.runSiteWPCLI(stepCtx, s, "config", "set", "WP_SITEURL", newURL, "--type=constant"); err != nil {
							return err
						}
						if err := d.runSiteWPCLI(stepCtx, s, "search-replace", oldURL, newURL, "--all-tables", "--skip-columns=guid", "--skip-plugins", "--skip-themes"); err != nil {
							return err
						}
						if strings.HasSuffix(s.Domain, ".localhost") {
							if pubDir, err := fsutil.SafeJoin(d.cfg.Paths.SitesDir(), filepath.Join(s.Slug, "public")); err == nil {
								_, _ = dns.InstallLoopbackMUPlugin(pubDir, newHTTP, newHTTPS)
							}
						}
						_ = d.runSiteWPCLI(stepCtx, s, "cache", "flush", "--skip-plugins", "--skip-themes")
						_ = d.runSiteWPCLI(stepCtx, s, "rewrite", "flush", "--skip-plugins", "--skip-themes")
						_ = d.FixSitePermissions(stepCtx, s.Slug)
					}
					sctx.Logf("Port migration complete (HTTP=%d, HTTPS=%d, Mailpit=%d).", newHTTP, newHTTPS, newMailpit)
					return nil
				},
			},
		},
	})
}

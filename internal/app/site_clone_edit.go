package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/dns"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/wordpress"
)

// CloneSite creates an isolated clone of an existing site via internal backup -> provision new site ->
// restore -> search-replace domain -> re-attach external mount references (never copied) -> FixPermissions (SITE-20).
func (d *Daemon) CloneSite(ctx context.Context, req site.CloneRequest, actor string) (jobs.JobID, string, error) {
	srcSlug := strings.TrimSpace(req.SourceSlug)
	src, err := d.siteRepo.GetBySlug(ctx, srcSlug)
	if err != nil {
		return "", "", err
	}
	newName := strings.TrimSpace(req.NewName)
	if newName == "" {
		newName = src.Name + " Clone"
	}
	newSlug := strings.TrimSpace(req.NewSlug)
	if newSlug == "" {
		newSlug = site.Slugify(newName)
	}
	if err := site.ValidateSlug(newSlug); err != nil {
		return "", "", err
	}
	if newSlug == src.Slug {
		return "", "", core.ValidationError("new_slug", "clone slug must differ from source site slug", "", nil)
	}
	suffix := strings.TrimSpace(req.DomainSuffix)
	if suffix == "" {
		cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
		suffix = cfg.DomainSuffix
	}

	// 1. Create an internal unrecorded backup archive of the source site.
	srcPubDir, err := fsutil.SafeJoin(d.cfg.Paths.SitesDir(), filepath.Join(src.Slug, "public"))
	if err != nil {
		return "", "", err
	}
	bkpKind := backup.KindFull
	if !src.HasDatabase() {
		bkpKind = backup.KindFiles
	}
	internalRec, err := d.backupMgr.CreateArchive(ctx, backup.CreateOptions{
		SiteID:        src.ID,
		Site:          d.buildSiteSnapshot(ctx, src),
		SitePublicDir: srcPubDir,
		DBName:        src.DBName,
		Kind:          bkpKind,
		WooDevVersion: d.cfg.Version,
		LabelSuffix:   "internal-clone",
		SkipRecordDB:  true,
	})
	if err != nil {
		return "", "", err
	}

	// 2. Provision the new isolated site (new UID, DB, RedisDB, pool, vhost).
	createJobID, createdSlug, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name:         newName,
		Slug:         newSlug,
		DomainSuffix: suffix,
		Kind:         site.KindBlank,
		RuntimeID:    src.RuntimeID,
		SkipDB:       !src.HasDatabase(),
	}, actor)
	if err != nil {
		_ = os.Remove(internalRec.FilePath)
		return "", "", err
	}
	if err := d.waitJobSync(ctx, createJobID, 3*time.Minute); err != nil {
		_ = os.Remove(internalRec.FilePath)
		return "", "", err
	}

	// 3. Submit restore job into the new site, then delete the internal clone archive once complete.
	restoreJobID, err := d.submitRestoreIntoSiteJob(ctx, internalRec, createdSlug, false, actor)
	if err != nil {
		_ = os.Remove(internalRec.FilePath)
		return "", "", err
	}
	go func() {
		// Clean up internal temp archive after restore job finishes (or timeout).
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		_ = d.waitJobSync(cleanCtx, restoreJobID, 4*time.Minute)
		_ = os.Remove(internalRec.FilePath)
	}()

	return restoreJobID, createdSlug, nil
}

// EditSite updates display name, domain (with mandatory pre-change backup + WP-CLI search-replace + vhost/alias reload),
// and WP_ENVIRONMENT_TYPE for an existing website (SITE-21).
func (d *Daemon) EditSite(ctx context.Context, slug string, req site.EditRequest, actor string) (jobs.JobID, error) {
	cur, err := d.siteRepo.GetBySlug(ctx, strings.TrimSpace(slug))
	if err != nil {
		return "", err
	}

	nextName := strings.TrimSpace(req.Name)
	if nextName == "" {
		nextName = cur.Name
	}
	nextDomain := strings.ToLower(strings.TrimSpace(req.Domain))
	if nextDomain == "" {
		nextDomain = cur.Domain
	} else if nextDomain != cur.Domain {
		if err := site.ValidateDomain(nextDomain); err != nil {
			return "", err
		}
	}
	nextEnv := strings.TrimSpace(req.WPEnvType)
	if nextEnv == "" {
		nextEnv = cur.WPEnvType
	} else {
		nextEnv, err = wordpress.ValidateWPEnvType(nextEnv)
		if err != nil {
			return "", err
		}
	}

	domainChanged := nextDomain != cur.Domain
	envChanged := nextEnv != cur.WPEnvType
	pubDir, err := fsutil.SafeJoin(d.cfg.Paths.SitesDir(), filepath.Join(cur.Slug, "public"))
	if err != nil {
		return "", err
	}

	oldDomain := cur.Domain
	oldName := cur.Name
	oldEnv := cur.WPEnvType

	var steps []jobs.Step

	if domainChanged {
		steps = append(steps, jobs.Step{
			Name: "pre_domain_change_backup",
			Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
				sctx.Logf("Creating mandatory pre-domain-change backup for %s (%s -> %s)...", cur.Slug, oldDomain, nextDomain)
				kind := backup.KindFull
				if !cur.HasDatabase() {
					kind = backup.KindFiles
				}
				rec, err := d.backupMgr.CreateArchive(stepCtx, backup.CreateOptions{
					SiteID:        cur.ID,
					Site:          d.buildSiteSnapshot(stepCtx, cur),
					SitePublicDir: pubDir,
					DBName:        cur.DBName,
					Kind:          kind,
					WooDevVersion: d.cfg.Version,
					LabelSuffix:   "pre-domain",
					OnProgress:    func(msg string) { sctx.Logf("[backup] %s", msg) },
				})
				if err != nil {
					return core.ExternalError("backup", "pre-domain-change backup failed; aborting edit", "", err)
				}
				sctx.Logf("Pre-domain-change backup saved: %s", rec.FileName)
				return nil
			},
		})
	}

	steps = append(steps,
		jobs.Step{
			Name: "update_metadata_and_vhost",
			Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
				if err := d.siteRepo.UpdateMetadata(stepCtx, cur.ID, nextName, nextDomain, nextEnv); err != nil {
					return err
				}
				updated := *cur
				updated.Name = nextName
				updated.Domain = nextDomain
				updated.WPEnvType = nextEnv
				if domainChanged {
					sctx.Logf("Applying Nginx vhost & Docker network alias for %s...", nextDomain)
					if err := d.siteOrch.RefreshVhostAndAliases(stepCtx, &updated, oldDomain); err != nil {
						return err
					}
					// Manage woodev-loopback.php mu-plugin for .localhost vs .test.
					if cur.Kind != site.KindBlank {
						cfg, _ := d.settings.Load(stepCtx, d.cfg.Paths.Root)
						if strings.HasSuffix(nextDomain, ".localhost") {
							_, _ = dns.InstallLoopbackMUPlugin(pubDir, cfg.HTTPPort, cfg.HTTPSPort)
						} else {
							_ = dns.RemoveLoopbackMUPlugin(pubDir)
						}
					}
				}
				return nil
			},
			Undo: func(undoCtx context.Context, _ *jobs.StepContext) error {
				_ = d.siteRepo.UpdateMetadata(undoCtx, cur.ID, oldName, oldDomain, oldEnv)
				if domainChanged {
					_ = d.siteOrch.RefreshVhostAndAliases(undoCtx, cur, nextDomain)
				}
				return nil
			},
		},
		jobs.Step{
			Name: "sync_wordpress_domain_and_env",
			Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
				if cur.Kind == site.KindBlank || cur.Lifecycle != site.LifecycleReady {
					return nil
				}
				cfg, _ := d.settings.Load(stepCtx, d.cfg.Paths.Root)
				d.fixSiteTmpACLMask(stepCtx, cur)

				if envChanged {
					sctx.Logf("Setting WP_ENVIRONMENT_TYPE=%s via WP-CLI...", nextEnv)
					if err := d.runSiteWPCLI(stepCtx, cur, "config", "set", "WP_ENVIRONMENT_TYPE", nextEnv, "--type=constant"); err != nil {
						return err
					}
				}
				if domainChanged {
					oldURL := formatSiteBaseURL(oldDomain, cfg.HTTPPort)
					newURL := formatSiteBaseURL(nextDomain, cfg.HTTPPort)
					sctx.Logf("Updating WP_HOME/WP_SITEURL and running search-replace %s -> %s...", oldURL, newURL)
					if err := d.runSiteWPCLI(stepCtx, cur, "config", "set", "WP_HOME", newURL, "--type=constant"); err != nil {
						return err
					}
					if err := d.runSiteWPCLI(stepCtx, cur, "config", "set", "WP_SITEURL", newURL, "--type=constant"); err != nil {
						return err
					}
					if err := d.runSiteWPCLI(stepCtx, cur, "search-replace", oldURL, newURL, "--all-tables", "--skip-columns=guid", "--skip-plugins", "--skip-themes"); err != nil {
						return err
					}
					_ = d.runSiteWPCLI(stepCtx, cur, "search-replace", oldDomain, nextDomain, "--all-tables", "--skip-columns=guid", "--skip-plugins", "--skip-themes")
					_ = d.runSiteWPCLI(stepCtx, cur, "cache", "flush", "--skip-plugins", "--skip-themes")
					_ = d.runSiteWPCLI(stepCtx, cur, "rewrite", "flush", "--skip-plugins", "--skip-themes")
					_ = d.FixSitePermissions(stepCtx, cur.Slug)
				}
				sctx.Logf("Site %s updated successfully (name=%q, domain=%s, env=%s).", cur.Slug, nextName, nextDomain, nextEnv)
				return nil
			},
		},
	)

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "site.edit",
		TargetType: "site",
		TargetID:   cur.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "site:" + cur.Slug, Mode: jobs.LockWrite},
		},
		Steps: steps,
	})
}

// Ensure formatSiteBaseURL is referenced cleanly.
var _ = fmt.Sprintf

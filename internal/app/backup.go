package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
)

// RestoreBackupRequest aliases backup.RestoreRequest for callers in package app.
type RestoreBackupRequest = backup.RestoreRequest

// ListBackups returns recorded backups newest-first, optionally filtered by siteSlug (BKP-02/BKP-04).
func (d *Daemon) ListBackups(ctx context.Context, siteSlug string) ([]backup.Record, error) {
	return d.backupRepo.List(ctx, strings.TrimSpace(siteSlug))
}

// GetBackup returns a single backup record by ID.
func (d *Daemon) GetBackup(ctx context.Context, id string) (*backup.Record, error) {
	return d.backupRepo.Get(ctx, strings.TrimSpace(id))
}

// VerifyBackup verifies checksums & TarSlip safety for a backup record by ID (BKP-01).
func (d *Daemon) VerifyBackup(ctx context.Context, id string) (*backup.VerifyResult, error) {
	return d.backupMgr.VerifyRecord(ctx, strings.TrimSpace(id))
}

// DeleteBackup safely deletes a verified WooDev backup archive and its SQLite row (BKP-04).
func (d *Daemon) DeleteBackup(ctx context.Context, id string) error {
	return d.backupMgr.DeleteBackup(ctx, strings.TrimSpace(id))
}

// BackupStorageStats returns total backup count, size, per-site totals, and retention policy (BKP-04).
func (d *Daemon) BackupStorageStats(ctx context.Context) (backup.StorageStats, error) {
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	return d.backupMgr.StorageStats(ctx, cfg.RetentionCount)
}

func (d *Daemon) buildSiteSnapshot(ctx context.Context, s *site.Site) backup.SiteSnapshot {
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	phpVer := strings.TrimPrefix(s.RuntimeID, "php-")
	wpVer := ""
	if s.Kind != site.KindBlank && s.Lifecycle == site.LifecycleReady {
		if v, err := d.runSiteWPCLIOutput(ctx, s, "core", "version", "--skip-plugins", "--skip-themes"); err == nil {
			wpVer = strings.TrimSpace(v)
		}
	}
	return backup.SiteSnapshot{
		Slug:       s.Slug,
		Name:       s.Name,
		Domain:     s.Domain,
		Kind:       string(s.Kind),
		RuntimeID:  s.RuntimeID,
		PHPVersion: phpVer,
		WPVersion:  wpVer,
		HTTPPort:   cfg.HTTPPort,
	}
}

// CreateSiteBackup submits a durable `backup.create` job (db | files | full), verifies checksums,
// atomically publishes the archive, and enforces retention count (BKP-02, BKP-04).
func (d *Daemon) CreateSiteBackup(ctx context.Context, slug string, kind backup.Kind, actor string) (jobs.JobID, error) {
	if err := backup.ValidateKind(kind); err != nil {
		return "", err
	}
	s, err := d.siteRepo.GetBySlug(ctx, strings.TrimSpace(slug))
	if err != nil {
		return "", err
	}
	pubDir, err := fsutil.SafeJoin(d.cfg.Paths.SitesDir(), filepath.Join(s.Slug, "public"))
	if err != nil {
		return "", err
	}

	var createdRec *backup.Record
	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "backup.create",
		TargetType: "site",
		TargetID:   s.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "site:" + s.Slug, Mode: jobs.LockRead},
		},
		Steps: []jobs.Step{
			{
				Name: "create_and_verify_backup",
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					snap := d.buildSiteSnapshot(stepCtx, s)
					rec, err := d.backupMgr.CreateArchive(stepCtx, backup.CreateOptions{
						SiteID:        s.ID,
						Site:          snap,
						SitePublicDir: pubDir,
						DBName:        s.DBName,
						Kind:          kind,
						WooDevVersion: d.cfg.Version,
						OnProgress: func(msg string) {
							sctx.Logf("%s", msg)
						},
					})
					if err != nil {
						return err
					}
					createdRec = rec
					sctx.Logf("Created verified backup %s (%s, %d bytes)", rec.ID, rec.FileName, rec.SizeBytes)
					return nil
				},
			},
			{
				Name: "enforce_retention",
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					cfg, _ := d.settings.Load(stepCtx, d.cfg.Paths.Root)
					pruned, err := d.backupMgr.EnforceRetention(stepCtx, s.Slug, cfg.RetentionCount)
					if err != nil {
						sctx.Logf("Warning: retention enforcement error: %v", err)
						return nil
					}
					if pruned > 0 {
						sctx.Logf("Retention policy (keep %d) pruned %d older backup(s) for %s.", cfg.RetentionCount, pruned, s.Slug)
					}
					if createdRec != nil {
						sctx.Logf("Backup %s complete.", createdRec.ID)
					}
					return nil
				},
			},
		},
	})
}

// RestoreBackup submits a durable `backup.restore` job restoring an archive into either an existing site
// (with mandatory pre-restore safety backup and slug overwrite confirmation) or a brand-new site (BKP-03).
func (d *Daemon) RestoreBackup(ctx context.Context, req RestoreBackupRequest, actor string) (jobs.JobID, error) {
	rec, err := d.backupRepo.Get(ctx, strings.TrimSpace(req.BackupID))
	if err != nil {
		return "", err
	}
	if _, err := backup.VerifyArchive(rec.FilePath); err != nil {
		return "", err
	}

	if req.CreateNewSite {
		name := strings.TrimSpace(req.NewSiteName)
		if name == "" {
			name = rec.SiteSlug + " Restored"
		}
		slug := strings.TrimSpace(req.NewSiteSlug)
		if slug == "" {
			slug = site.Slugify(name)
		}
		if err := site.ValidateSlug(slug); err != nil {
			return "", err
		}
		suffix := strings.TrimSpace(req.DomainSuffix)
		if suffix == "" {
			cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
			suffix = cfg.DomainSuffix
		}
		// Provision a blank site synchronously first (via siteOrch) so locks don't nest inside jobs.Engine,
		// then run the restore steps on the newly created site!
		createJobID, createdSlug, err := d.siteOrch.Create(ctx, site.CreateRequest{
			Name:         name,
			Slug:         slug,
			DomainSuffix: suffix,
			Kind:         site.KindBlank,
			RuntimeID:    rec.Manifest.Site.RuntimeID,
		}, actor)
		if err != nil {
			return "", err
		}
		if err := d.waitJobSync(ctx, createJobID, 3*time.Minute); err != nil {
			return "", err
		}
		return d.submitRestoreIntoSiteJob(ctx, rec, createdSlug, false, actor)
	}

	targetSlug := strings.TrimSpace(req.TargetSlug)
	if targetSlug == "" {
		targetSlug = rec.SiteSlug
	}
	if strings.TrimSpace(req.ConfirmSlug) != targetSlug {
		return "", core.ValidationError(
			"confirm_slug",
			fmt.Sprintf("type %q to confirm overwriting website data during restore", targetSlug),
			"Existing site restore requires explicit slug confirmation.",
			nil,
		)
	}
	if _, err := d.siteRepo.GetBySlug(ctx, targetSlug); err != nil {
		return "", err
	}
	return d.submitRestoreIntoSiteJob(ctx, rec, targetSlug, true, actor)
}

func (d *Daemon) waitJobSync(ctx context.Context, id jobs.JobID, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		j, err := d.jobs.Get(ctx, id)
		if err != nil {
			return err
		}
		switch j.Status {
		case jobs.StatusSucceeded:
			return nil
		case jobs.StatusFailed, jobs.StatusRolledBack, jobs.StatusCancelled:
			return core.ExternalError("job", fmt.Sprintf("job %s (%s) %s: %s", j.ID, j.Type, j.Status, j.ErrorMessage), "", nil)
		}
		time.Sleep(150 * time.Millisecond)
	}
	return core.ExternalError("job", fmt.Sprintf("timed out waiting for job %s", id), "", nil)
}

func (d *Daemon) submitRestoreIntoSiteJob(ctx context.Context, rec *backup.Record, targetSlug string, takeSafetyBackup bool, actor string) (jobs.JobID, error) {
	targetSite, err := d.siteRepo.GetBySlug(ctx, targetSlug)
	if err != nil {
		return "", err
	}
	siteDir, err := fsutil.SafeJoin(d.cfg.Paths.SitesDir(), targetSite.Slug)
	if err != nil {
		return "", err
	}
	pubDir, err := fsutil.SafeJoin(siteDir, "public")
	if err != nil {
		return "", err
	}

	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	workDir := filepath.Join(d.cfg.Paths.BackupsDir(), ".restore-"+hex.EncodeToString(rnd[:]))

	var parts *backup.ExtractedParts

	steps := []jobs.Step{
		{
			Name: "verify_and_extract_archive",
			Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
				sctx.Logf("Verifying backup archive %s checksums...", rec.FileName)
				p, err := d.backupMgr.ExtractPartsToDir(stepCtx, rec.FilePath, workDir)
				if err != nil {
					return err
				}
				parts = p
				sctx.Logf("Archive verified (backup_id=%s, kind=%s).", p.Manifest.BackupID, p.Manifest.BackupKind)
				return nil
			},
			Undo: func(_ context.Context, _ *jobs.StepContext) error {
				_ = fsutil.SafeRemoveAll(d.cfg.Paths.BackupsDir(), workDir)
				return nil
			},
		},
	}

	if takeSafetyBackup {
		steps = append(steps, jobs.Step{
			Name: "pre_restore_safety_backup",
			Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
				sctx.Logf("Creating mandatory pre-restore safety backup for %s...", targetSite.Slug)
				kind := backup.KindFull
				if targetSite.DBName == "" {
					kind = backup.KindFiles
				}
				safeRec, err := d.backupMgr.CreateArchive(stepCtx, backup.CreateOptions{
					SiteID:        targetSite.ID,
					Site:          d.buildSiteSnapshot(stepCtx, targetSite),
					SitePublicDir: pubDir,
					DBName:        targetSite.DBName,
					Kind:          kind,
					WooDevVersion: d.cfg.Version,
					LabelSuffix:   "pre-restore",
					OnProgress:    func(msg string) { sctx.Logf("[safety] %s", msg) },
				})
				if err != nil {
					return core.ExternalError("backup", "pre-restore safety backup failed; aborting restore", "", err)
				}
				sctx.Logf("Pre-restore safety backup saved: %s", safeRec.FileName)
				return nil
			},
		})
	}

	steps = append(steps,
		jobs.Step{
			Name: "restore_files",
			Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
				if parts == nil || parts.FilesTarGz == "" {
					sctx.Logf("Archive is DB-only; skipping files restore.")
					return nil
				}
				_ = d.FixSitePermissions(stepCtx, targetSite.Slug)
				stagePub := filepath.Join(siteDir, "public.woodev-restore-"+hex.EncodeToString(rnd[:]))
				oldPub := filepath.Join(siteDir, "public.woodev-old-"+hex.EncodeToString(rnd[:]))
				sctx.Logf("Extracting files safely into staging directory...")
				if err := backup.ExtractFilesTarGzSafe(stepCtx, parts.FilesTarGz, stagePub); err != nil {
					_ = fsutil.SafeRemoveAll(siteDir, stagePub)
					return err
				}
				if err := os.Rename(pubDir, oldPub); err != nil {
					_ = fsutil.SafeRemoveAll(siteDir, stagePub)
					return err
				}
				if err := os.Rename(stagePub, pubDir); err != nil {
					_ = os.Rename(oldPub, pubDir)
					_ = fsutil.SafeRemoveAll(siteDir, stagePub)
					return err
				}
				_ = fsutil.SafeRemoveAll(siteDir, oldPub)
				sctx.Logf("Swapped restored document root for %s.", targetSite.Slug)
				return nil
			},
		},
		jobs.Step{
			Name: "restore_database",
			Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
				if parts == nil || parts.DBDumpPath == "" {
					sctx.Logf("Archive is files-only; skipping database restore.")
					return nil
				}
				if targetSite.DBName == "" {
					return core.PreconditionError("target site has no database allocated for DB restore", "", nil)
				}
				safetySQL := filepath.Join(workDir, "pre-import-sql.sql.gz")
				sctx.Logf("Importing database into %s safely...", targetSite.DBName)
				sum, err := d.dbMgr.ImportSQLSafe(stepCtx, targetSite.DBName, targetSite.DBUser, parts.DBDumpPath, safetySQL, func(msg string) {
					sctx.Logf("%s", msg)
				})
				if err != nil {
					return err
				}
				sctx.Logf("Database restored (%d tables, strategy=%s).", sum.TablesImported, sum.Strategy)
				return nil
			},
		},
		jobs.Step{
			Name: "reconcile_wp_and_permissions",
			Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
				defer func() {
					_ = fsutil.SafeRemoveAll(d.cfg.Paths.BackupsDir(), workDir)
				}()
				// Update site kind in SQLite if restored into a blank site from a WP/Woo backup.
				if parts != nil && parts.Manifest.Site.Kind != "" && string(targetSite.Kind) != parts.Manifest.Site.Kind {
					k := site.Kind(parts.Manifest.Site.Kind)
					if k == site.KindWordPress || k == site.KindWooCommerce || k == site.KindBlank {
						_ = d.siteRepo.UpdateKind(stepCtx, targetSite.ID, k)
						targetSite.Kind = k
						_ = d.siteOrch.RefreshVhostAndAliases(stepCtx, targetSite, "")
					}
				}
				// Re-attach external mount symlink references (never copied!) when host target exists.
				if parts != nil {
					for _, m := range parts.Manifest.ExcludedExternalMounts {
						if m.HostPath == "" || m.TargetRel == "" {
							continue
						}
						if _, statErr := os.Stat(m.HostPath); statErr != nil {
							continue
						}
						linkPath, joinErr := fsutil.SafeJoin(pubDir, filepath.FromSlash(m.TargetRel))
						if joinErr != nil {
							continue
						}
						_ = os.MkdirAll(filepath.Dir(linkPath), 0o775)
						_ = os.Remove(linkPath)
						_ = os.Symlink(m.HostPath, linkPath)
					}
				}
				// Apply ADR-004 ACLs so both host user and siteUID can read/write restored files!
				if err := d.FixSitePermissions(stepCtx, targetSite.Slug); err != nil {
					return err
				}
				d.fixSiteTmpACLMask(stepCtx, targetSite)

				wpConfigPath := filepath.Join(pubDir, "wp-config.php")
				if _, err := os.Stat(wpConfigPath); err == nil && targetSite.Kind != site.KindBlank {
					// Reconcile wp-config.php DB credentials & URLs to match the target site!
					dbPass, _ := d.siteRepo.GetSecret(stepCtx, targetSite.ID, site.SecretDBPassword)
					cfg, _ := d.settings.Load(stepCtx, d.cfg.Paths.Root)
					targetURL := formatSiteBaseURL(targetSite.Domain, cfg.HTTPPort)

					sctx.Logf("Reconciling wp-config.php credentials and URLs (%s)...", targetURL)
					_ = d.runSiteWPCLI(stepCtx, targetSite, "config", "set", "DB_NAME", targetSite.DBName, "--type=constant")
					_ = d.runSiteWPCLI(stepCtx, targetSite, "config", "set", "DB_USER", targetSite.DBUser, "--type=constant")
					if dbPass != "" {
						_ = d.runSiteWPCLI(stepCtx, targetSite, "config", "set", "DB_PASSWORD", dbPass, "--type=constant")
					}
					_ = d.runSiteWPCLI(stepCtx, targetSite, "config", "set", "DB_HOST", "mariadb", "--type=constant")
					_ = d.runSiteWPCLI(stepCtx, targetSite, "config", "set", "WP_HOME", targetURL, "--type=constant")
					_ = d.runSiteWPCLI(stepCtx, targetSite, "config", "set", "WP_SITEURL", targetURL, "--type=constant")

					// Domain/URL search-replace when restoring onto a different domain or HTTP port!
					if parts != nil && parts.Manifest.Site.Domain != "" {
						srcPort := parts.Manifest.Site.HTTPPort
						if srcPort <= 0 {
							srcPort = cfg.HTTPPort
						}
						srcURL := formatSiteBaseURL(parts.Manifest.Site.Domain, srcPort)
						if srcURL != targetURL {
							sctx.Logf("Running WP-CLI search-replace: %s -> %s", srcURL, targetURL)
							if err := d.runSiteWPCLI(stepCtx, targetSite, "search-replace", srcURL, targetURL, "--all-tables", "--skip-columns=guid", "--skip-plugins", "--skip-themes"); err != nil {
								return err
							}
						}
						if parts.Manifest.Site.Domain != targetSite.Domain {
							_ = d.runSiteWPCLI(stepCtx, targetSite, "search-replace", parts.Manifest.Site.Domain, targetSite.Domain, "--all-tables", "--skip-columns=guid", "--skip-plugins", "--skip-themes")
						}
					}
					_ = d.runSiteWPCLI(stepCtx, targetSite, "cache", "flush", "--skip-plugins", "--skip-themes")
					_ = d.runSiteWPCLI(stepCtx, targetSite, "rewrite", "flush", "--skip-plugins", "--skip-themes")
					// Ensure permissions remain ADR-004 clean after WP-CLI edits.
					_ = d.FixSitePermissions(stepCtx, targetSite.Slug)
				}
				sctx.Logf("Restore completed successfully for %s.", targetSite.Slug)
				return nil
			},
		},
	)

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "backup.restore",
		TargetType: "site",
		TargetID:   targetSite.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "site:" + targetSite.Slug, Mode: jobs.LockWrite},
		},
		Steps: steps,
	})
}

func formatSiteBaseURL(domain string, httpPort int) string {
	if httpPort <= 0 || httpPort == 80 {
		return "http://" + domain
	}
	return fmt.Sprintf("http://%s:%d", domain, httpPort)
}

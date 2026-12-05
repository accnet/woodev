package site

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
)

type deleteJobParams struct {
	SiteID    string `json:"site_id"`
	Slug      string `json:"slug"`
	Domain    string `json:"domain"`
	RuntimeID string `json:"runtime_id"`
	DBName    string `json:"db_name"`
	DBUser    string `json:"db_user"`
	ExportDB  bool   `json:"export_db"`
}

// Delete removes a site safely via a resumable `site.delete` job: optional DB gzip export to backups/pre-delete/,
// remove vhost/aliases, remove FPM pool, drop managed DB/user, unlink symlinks (protecting external mounts),
// container-assisted unlock + SafeRemoveAll(sites/<slug>), and release SQLite allocations (SITE-08).
func (o *Orchestrator) Delete(ctx context.Context, slug string, exportDB bool, actor string) (jobs.JobID, error) {
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if !CanTransition(s.Lifecycle, LifecycleDeleting) && s.Lifecycle != LifecycleDeleting {
		return "", core.ConflictError(
			fmt.Sprintf("cannot delete site %q while lifecycle is %q", slug, s.Lifecycle),
			"Wait for ongoing operations to finish.",
			nil,
		)
	}
	if actor == "" {
		actor = "daemon"
	}
	params := deleteJobParams{
		SiteID:    s.ID,
		Slug:      s.Slug,
		Domain:    s.Domain,
		RuntimeID: s.RuntimeID,
		DBName:    s.DBName,
		DBUser:    s.DBUser,
		ExportDB:  exportDB,
	}
	spec, err := o.buildDeleteSpec(params, actor)
	if err != nil {
		return "", err
	}
	return o.cfg.Jobs.Submit(ctx, spec)
}

func (o *Orchestrator) buildDeleteSpec(params deleteJobParams, actor string) (jobs.Spec, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return jobs.Spec{}, err
	}
	slug := params.Slug
	checkFault := func(step string) error {
		if o.cfg.FaultHook != nil {
			return o.cfg.FaultHook(step)
		}
		return nil
	}

	steps := []jobs.Step{
		{
			Name:      StepMarkDeleting,
			Weight:    5,
			Resumable: true,
			Timeout:   20 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepMarkDeleting); err != nil {
					return err
				}
				if s, err := o.cfg.Repo.GetBySlug(ctx, slug); err == nil {
					if err := o.cfg.Repo.UpdateLifecycle(ctx, s.ID, LifecycleDeleting, ""); err != nil {
						return err
					}
					o.publishSiteEvent(slug, string(LifecycleDeleting))
				}
				sc.Logf("Marked site %s as deleting", slug)
				return nil
			},
		},
	}

	if params.ExportDB && o.cfg.DB != nil && params.DBName != "" && !strings.HasPrefix(params.DBName, "none:") {
		steps = append(steps, jobs.Step{
			Name:      StepOptionalExportDB,
			Weight:    15,
			Resumable: true,
			Timeout:   3 * time.Minute,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepOptionalExportDB); err != nil {
					return err
				}
				preDelDir := filepath.Join(o.cfg.Paths.BackupsDir(), "pre-delete")
				if err := os.MkdirAll(preDelDir, 0o750); err != nil {
					return core.ExternalError("fs", "cannot create pre-delete backups directory", "Check workspace permissions.", err)
				}
				ts := time.Now().UTC().Format("20060102-150405")
				destPath := filepath.Join(preDelDir, fmt.Sprintf("%s-%s.sql.gz", slug, ts))
				if err := o.cfg.DB.ExportSQLGzip(ctx, params.DBName, destPath); err != nil {
					return err
				}
				sc.Logf("Exported pre-delete database backup to %s", destPath)
				return nil
			},
		})
	}

	steps = append(steps,
		jobs.Step{
			Name:      StepRemoveVhostAndAlias,
			Weight:    15,
			Resumable: true,
			Timeout:   45 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepRemoveVhostAndAlias); err != nil {
					return err
				}
				if o.cfg.Web != nil {
					if err := o.cfg.Web.RemoveVhost(ctx, slug); err != nil {
						return err
					}
					sc.Logf("Removed Nginx vhost for %s", slug)
				}
				if o.cfg.DNS != nil {
					domains := o.collectActiveDomains(ctx, "", params.Domain)
					if err := o.cfg.DNS.SyncNginxAliases(ctx, domains); err != nil {
						return err
					}
					sc.Logf("Removed %s from Nginx Docker network aliases", params.Domain)
				}
				return nil
			},
		},
		jobs.Step{
			Name:      StepRemoveFPMPool,
			Weight:    15,
			Resumable: true,
			Timeout:   45 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepRemoveFPMPool); err != nil {
					return err
				}
				if o.cfg.Pools == nil {
					return nil
				}
				if err := o.cfg.Pools.RemovePool(ctx, params.RuntimeID, slug); err != nil {
					return err
				}
				sc.Logf("Removed PHP-FPM pool %s from %s", slug, params.RuntimeID)
				return nil
			},
		},
		jobs.Step{
			Name:      StepDropDatabaseAndUser,
			Weight:    15,
			Resumable: true,
			Timeout:   60 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepDropDatabaseAndUser); err != nil {
					return err
				}
				if o.cfg.DB == nil || params.DBName == "" || params.DBUser == "" || strings.HasPrefix(params.DBName, "none:") {
					return nil
				}
				if err := o.cfg.DB.DropSiteDB(ctx, params.DBName, params.DBUser); err != nil {
					return err
				}
				sc.Logf("Dropped managed MariaDB database %s and user %s", params.DBName, params.DBUser)
				return nil
			},
		},
		jobs.Step{
			Name:      StepUnlinkExternalMounts,
			Weight:    10,
			Resumable: true,
			Timeout:   30 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepUnlinkExternalMounts); err != nil {
					return err
				}
				siteDir, err := fsutil.SafeJoin(o.cfg.Paths.SitesDir(), slug)
				if err != nil {
					return err
				}
				unlinked, err := unlinkSymlinksSafely(siteDir)
				if err != nil {
					return err
				}
				sc.Logf("Unlinked %d symlink(s) inside sites/%s without touching external targets", unlinked, slug)
				return nil
			},
		},
		jobs.Step{
			Name:      StepSafeRemoveSiteDir,
			Weight:    15,
			Resumable: true,
			Timeout:   60 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepSafeRemoveSiteDir); err != nil {
					return err
				}
				phpCID := o.findRunningContainer(ctx, params.RuntimeID)
				if err := UnlockAndRemoveSiteDir(ctx, o.cfg.Paths, slug, o.cfg.Docker, phpCID); err != nil {
					return err
				}
				sc.Logf("Safely removed site directory sites/%s", slug)
				return nil
			},
		},
		jobs.Step{
			Name:      StepReleaseAllocations,
			Weight:    10,
			Resumable: true,
			Timeout:   20 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepReleaseAllocations); err != nil {
					return err
				}
				if err := o.cfg.Repo.ReleaseAndDelete(ctx, params.SiteID); err != nil {
					return err
				}
				o.publishSiteEvent(slug, "deleted")
				sc.Logf("Deleted registry record and released allocations for %s", slug)
				return nil
			},
		},
	)

	return jobs.Spec{
		Type:       "site.delete",
		TargetType: "site",
		TargetID:   slug,
		Actor:      actor,
		ParamsJSON: string(rawParams),
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "runtime:" + params.RuntimeID, Mode: jobs.LockRead},
			{Key: "site:" + slug, Mode: jobs.LockWrite},
		},
		Steps: steps,
	}, nil
}

// unlinkSymlinksSafely walks dir using Lstat/ReadDir without ever following symlinks, unlinking any symlink
// found inside the tree so external mounted repositories/files can never be touched or traversed.
func unlinkSymlinksSafely(root string) (int, error) {
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return 0, core.ValidationError("path", "site root must not be a symlink", "", nil)
	}
	if !info.IsDir() {
		return 0, nil
	}

	var count int
	var walk func(dir string) error
	walk = func(dir string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			// Skip unreadable PHP-0700 subdirs here; UnlockAndRemoveSiteDir handles them with -xdev ! -type l.
			if errors.Is(err, os.ErrPermission) {
				return nil
			}
			return err
		}
		for _, ent := range entries {
			full := filepath.Join(dir, ent.Name())
			st, lErr := os.Lstat(full)
			if lErr != nil {
				continue
			}
			if st.Mode()&os.ModeSymlink != 0 {
				if rErr := os.Remove(full); rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
					return rErr
				}
				count++
				continue
			}
			if st.IsDir() {
				if wErr := walk(full); wErr != nil {
					return wErr
				}
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return count, err
	}
	return count, nil
}

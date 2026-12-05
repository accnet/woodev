package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/mounts"
	"github.com/accnet/woodev/internal/site"
)

// ListMounts returns all shared external repositories with their attached sites and live missing-source status (MNT-01/MNT-03).
func (d *Daemon) ListMounts(ctx context.Context) ([]mounts.Mount, error) {
	return d.mountsRepo.ListMounts(ctx)
}

// ListSiteMounts returns all external mount attachments for a specific website.
func (d *Daemon) ListSiteMounts(ctx context.Context, slug string) ([]mounts.SiteAttachment, error) {
	return d.mountsRepo.ListSiteAttachments(ctx, strings.TrimSpace(slug))
}

// MountImpact returns the shared services and running sites that will briefly restart when applying compose mount changes (MNT-02).
func (d *Daemon) MountImpact(ctx context.Context) mounts.Impact {
	spec := d.buildCurrentSpec(ctx)
	svcs := []string{"nginx"}
	for _, rt := range spec.PHPRuntimes {
		svcs = append(svcs, rt.ID)
	}
	var affected []string
	if sites, err := d.siteRepo.List(ctx, site.ListFilter{}); err == nil {
		for _, s := range sites {
			if s.Enabled && s.Lifecycle == site.LifecycleReady {
				affected = append(affected, s.Slug)
			}
		}
	}
	return mounts.Impact{
		ServicesRecreated: svcs,
		AffectedSites:     affected,
		Note:              "Adding or removing a container bind mount briefly recreates Nginx and PHP runtime containers (all website files & databases remain untouched).",
	}
}

// AttachSiteMount validates a host directory, applies non-destructive POSIX ACLs, registers the mount,
// recreates Nginx + PHP containers with health checks (rolling back compose.yaml on failure), updates PHP-FPM open_basedir,
// and creates the container-relative symlink inside sites/<slug>/public/<target_rel> (MNT-02).
func (d *Daemon) AttachSiteMount(ctx context.Context, req mounts.AttachRequest, actor string) (jobs.JobID, error) {
	s, err := d.siteRepo.GetBySlug(ctx, strings.TrimSpace(req.SiteSlug))
	if err != nil {
		return "", err
	}
	if err := mounts.ValidateKind(req.Kind); err != nil {
		return "", err
	}
	mode := req.Mode
	if mode == "" {
		mode = mounts.ModeRO
	}
	if err := mounts.ValidateMode(mode); err != nil {
		return "", err
	}
	if mode == mounts.ModeRW && !req.ConfirmACL {
		return "", core.ValidationError(
			"confirm_acl",
			"read-write mounts require explicit confirmation to apply reversible POSIX ACLs on the host repository",
			"Check the ACL confirmation checkbox (or switch to read-only mode).",
			nil,
		)
	}

	existing, err := d.mountsRepo.ListMounts(ctx)
	if err != nil {
		return "", err
	}
	cleanHostPath, err := mounts.ValidateHostPath(req.HostPath, d.cfg.Paths.Root, existing)
	if err != nil {
		return "", err
	}
	targetRel, err := mounts.ResolveTargetRel(req.Kind, cleanHostPath, req.TargetName)
	if err != nil {
		return "", err
	}

	pubDir, err := fsutil.SafeJoin(d.cfg.Paths.SitesDir(), filepath.Join(s.Slug, "public"))
	if err != nil {
		return "", err
	}
	symlinkPath, err := fsutil.SafeJoin(pubDir, filepath.FromSlash(targetRel))
	if err != nil {
		return "", err
	}
	// Never overwrite an existing real directory or file inside public/!
	if fi, statErr := os.Lstat(symlinkPath); statErr == nil {
		if fi.Mode()&os.ModeSymlink == 0 {
			return "", core.ConflictError(
				fmt.Sprintf("target path %q already exists as a real file/directory in %s", targetRel, s.Slug),
				"Choose a different target name or remove the existing directory first.",
				nil,
			)
		}
	}

	var (
		mnt          *mounts.Mount
		prevCompose  []byte
		composePath  = filepath.Join(d.cfg.Paths.GeneratedDir(), "compose", "compose.yaml")
	)

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "mounts.apply",
		TargetType: "site",
		TargetID:   s.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockWrite},
			{Key: "site:" + s.Slug, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name: "apply_host_acl_and_register",
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					sctx.Logf("Applying POSIX ACL (%s) for UID %d & nginx on %s...", mode, s.UID, cleanHostPath)
					if err := mounts.ApplyHostACLs(stepCtx, cleanHostPath, s.UID, mode); err != nil {
						return err
					}
					var err error
					mnt, _, err = d.mountsRepo.UpsertMount(stepCtx, cleanHostPath, req.Kind, mode, true)
					if err != nil {
						return err
					}
					if err := d.mountsRepo.AttachSite(stepCtx, s.ID, mnt.ID, targetRel); err != nil {
						return err
					}
					sctx.Logf("Registered mount %s -> %s (%s). Undo ACL anytime: %s", mnt.ID, mnt.ContainerDir, mode, mounts.ACLUndoCommand(cleanHostPath, s.UID))
					return nil
				},
				Undo: func(undoCtx context.Context, _ *jobs.StepContext) error {
					if mnt != nil {
						_, _, _ = d.mountsRepo.DetachSite(undoCtx, s.ID, mnt.ID)
					}
					return nil
				},
			},
			{
				Name:    "recreate_containers_with_mount",
				Timeout: 3 * time.Minute,
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					prevCompose, _ = os.ReadFile(composePath)
					spec := d.buildCurrentSpec(stepCtx)
					svcs := []string{"nginx"}
					for _, rt := range spec.PHPRuntimes {
						svcs = append(svcs, rt.ID)
					}
					sctx.Logf("Rendering compose.yaml with %d external mount(s) and recreating %s...", len(spec.ExternalMounts), strings.Join(svcs, ", "))
					if _, err := d.stackMgr.ApplyCompose(stepCtx, spec); err != nil {
						return err
					}
					if err := d.compose.Up(stepCtx, spec.ProjectName, composePath, true, svcs...); err != nil {
						return core.ExternalError("compose", "failed recreating containers with external mount", "", err)
					}
					// Re-sync Nginx network aliases after nginx recreate!
					if err := d.resyncAllActiveSiteVhostsAndAliases(stepCtx); err != nil {
						sctx.Logf("Note: alias resync warning: %v", err)
					}
					return nil
				},
				Undo: func(undoCtx context.Context, sctx *jobs.StepContext) error {
					if len(prevCompose) > 0 {
						sctx.Logf("Rolling back previous compose.yaml after mount apply failure...")
						_ = fsutil.AtomicWrite(composePath, prevCompose, 0o644)
						spec := d.buildCurrentSpec(undoCtx)
						_ = d.compose.Up(undoCtx, spec.ProjectName, composePath, true)
					}
					return nil
				},
			},
			{
				Name: "update_pool_and_symlink",
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					sctx.Logf("Updating PHP-FPM open_basedir and linking %s -> %s...", targetRel, mnt.ContainerDir)
					if err := d.siteOrch.RefreshSitePool(stepCtx, s.Slug); err != nil {
						return err
					}
					if err := os.MkdirAll(filepath.Dir(symlinkPath), 0o775); err != nil {
						return err
					}
					_ = os.Remove(symlinkPath)
					if err := os.Symlink(mnt.ContainerDir, symlinkPath); err != nil {
						return err
					}
					sctx.Logf("External mount %s active at %s.", mnt.ID, targetRel)
					return nil
				},
				Undo: func(undoCtx context.Context, _ *jobs.StepContext) error {
					if fi, err := os.Lstat(symlinkPath); err == nil && fi.Mode()&os.ModeSymlink != 0 {
						_ = os.Remove(symlinkPath)
					}
					_ = d.siteOrch.RefreshSitePool(undoCtx, s.Slug)
					return nil
				},
			},
		},
	})
}

// DetachSiteMount safely unlinks ONLY the site symlink (never touching host repo files!), detaches from DB,
// refreshes PHP-FPM open_basedir, and removes the container bind mount if no other sites use it (MNT-02).
func (d *Daemon) DetachSiteMount(ctx context.Context, slug, mountID, actor string) (jobs.JobID, error) {
	s, err := d.siteRepo.GetBySlug(ctx, strings.TrimSpace(slug))
	if err != nil {
		return "", err
	}
	pubDir, err := fsutil.SafeJoin(d.cfg.Paths.SitesDir(), filepath.Join(s.Slug, "public"))
	if err != nil {
		return "", err
	}
	composePath := filepath.Join(d.cfg.Paths.GeneratedDir(), "compose", "compose.yaml")

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "mounts.detach",
		TargetType: "site",
		TargetID:   s.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockWrite},
			{Key: "site:" + s.Slug, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name: "unlink_symlink_and_detach",
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					targetRel, removedGlobal, err := d.mountsRepo.DetachSite(stepCtx, s.ID, strings.TrimSpace(mountID))
					if err != nil {
						return err
					}
					if symlinkPath, err := fsutil.SafeJoin(pubDir, filepath.FromSlash(targetRel)); err == nil {
						if fi, statErr := os.Lstat(symlinkPath); statErr == nil && fi.Mode()&os.ModeSymlink != 0 {
							if rmErr := os.Remove(symlinkPath); rmErr != nil {
								return rmErr
							}
							sctx.Logf("Unlinked symlink %s (host repository completely untouched).", targetRel)
						}
					}
					_ = d.siteOrch.RefreshSitePool(stepCtx, s.Slug)

					if removedGlobal {
						spec := d.buildCurrentSpec(stepCtx)
						svcs := []string{"nginx"}
						for _, rt := range spec.PHPRuntimes {
							svcs = append(svcs, rt.ID)
						}
						if _, err := d.stackMgr.ApplyCompose(stepCtx, spec); err == nil {
							_ = d.compose.Up(stepCtx, spec.ProjectName, composePath, true, svcs...)
							_ = d.resyncAllActiveSiteVhostsAndAliases(stepCtx)
						}
					}
					return nil
				},
			},
		},
	})
}

func (d *Daemon) resyncAllActiveSiteVhostsAndAliases(ctx context.Context) error {
	sites, err := d.siteRepo.List(ctx, site.ListFilter{})
	if err != nil {
		return err
	}
	for i := range sites {
		if sites[i].Enabled && sites[i].Lifecycle == site.LifecycleReady {
			return d.siteOrch.RefreshVhostAndAliases(ctx, &sites[i], "")
		}
	}
	return nil
}

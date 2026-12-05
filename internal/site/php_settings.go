package site

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/webserver"
)

// buildPoolSpec constructs a complete runtime.PoolSpec merging runtime-level PM defaults,
// site-level PoolSettings, and sites/<slug>/conf/php/custom.ini.
func (o *Orchestrator) buildPoolSpec(ctx context.Context, s *Site, runtimeID string) runtime.PoolSpec {
	if runtimeID == "" {
		runtimeID = s.RuntimeID
	}
	rtRaw := o.cfg.Repo.GetRuntimeConfigJSON(ctx, runtimeID)
	rtSet := runtime.ParseRuntimeSettings(rtRaw)
	siteRaw, _ := o.cfg.Repo.GetPHPSettingsJSON(ctx, s.ID)
	poolSet := runtime.ParsePoolSettings(siteRaw).Effective(rtSet)

	var extDirs []string
	if o.cfg.SiteMountDirs != nil {
		extDirs = o.cfg.SiteMountDirs(ctx, s.ID)
	}

	return runtime.PoolSpec{
		RuntimeID:         runtimeID,
		Slug:              s.Slug,
		UID:               s.UID,
		PM:                poolSet.PM,
		MaxChildren:       poolSet.MaxChildren,
		IdleTimeout:       poolSet.IdleTimeout,
		MemoryLimit:       poolSet.MemoryLimit,
		UploadMaxFilesize: poolSet.UploadMaxFilesize,
		PostMaxSize:       poolSet.PostMaxSize,
		MaxExecutionTime:  poolSet.MaxExecutionTime,
		SlowlogEnabled:    poolSet.SlowlogEnabled,
		SlowlogTimeout:    poolSet.SlowlogTimeout,
		ExternalMountDirs: extDirs,
		CustomINIContent:  o.readSiteCustomINI(s.Slug),
	}
}

// GetPHPSettings returns a site's stored site-level PHP pool settings (RT-12).
func (o *Orchestrator) GetPHPSettings(ctx context.Context, slug string) (runtime.PoolSettings, error) {
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return runtime.PoolSettings{}, err
	}
	raw, err := o.cfg.Repo.GetPHPSettingsJSON(ctx, s.ID)
	if err != nil {
		return runtime.PoolSettings{}, err
	}
	return runtime.ParsePoolSettings(raw), nil
}

// UpdatePHPSettings validates and persists site-level PHP pool settings, then atomically re-applies
// the site's PHP-FPM pool and Nginx upload body limit with rollback on validation failure (RT-12 / RT-14).
func (o *Orchestrator) UpdatePHPSettings(ctx context.Context, slug string, next runtime.PoolSettings, actor string) (jobs.JobID, error) {
	if err := next.Validate(); err != nil {
		return "", err
	}
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if s.Lifecycle != LifecycleReady && s.Lifecycle != LifecycleDisabled {
		return "", core.ConflictError(
			fmt.Sprintf("cannot update PHP settings for %q while lifecycle is %q", slug, s.Lifecycle),
			"Wait for ongoing operations to complete.",
			nil,
		)
	}
	if actor == "" {
		actor = "daemon"
	}

	prevRaw, _ := o.cfg.Repo.GetPHPSettingsJSON(ctx, s.ID)
	prev := runtime.ParsePoolSettings(prevRaw)
	nextBytes, err := json.Marshal(next)
	if err != nil {
		return "", err
	}
	prevBytes, _ := json.Marshal(prev)
	rcfg := o.cfg.ConfigProvider(ctx)

	return o.cfg.Jobs.Submit(ctx, jobs.Spec{
		Type:       "site.update_php_settings",
		TargetType: "site",
		TargetID:   slug,
		Actor:      actor,
		ParamsJSON: string(nextBytes),
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "runtime:" + s.RuntimeID, Mode: jobs.LockRead},
			{Key: "site:" + slug, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:      "persist_site_php_settings",
				Weight:    25,
				Resumable: true,
				Timeout:   15 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := o.cfg.Repo.UpdatePHPSettingsJSON(ctx, s.ID, string(nextBytes)); err != nil {
						return err
					}
					sc.Logf("Saved site-level PHP settings for %s", slug)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					_ = o.cfg.Repo.UpdatePHPSettingsJSON(ctx, s.ID, string(prevBytes))
					return nil
				},
			},
			{
				Name:      "apply_updated_fpm_pool",
				Weight:    45,
				Resumable: true,
				Timeout:   60 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					cur, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if cur.Lifecycle != LifecycleReady || o.cfg.Pools == nil {
						sc.Logf("Site %s is %s; pool will use updated settings when enabled", slug, cur.Lifecycle)
						return nil
					}
					if next.SlowlogEnabled && o.cfg.Paths.Root != "" {
						_ = writeFileIfMissing(filepath.Join(o.cfg.Paths.SiteDir(cur.Slug), "logs", "php-slow.log"), nil, 0o644)
					}
					if err := o.cfg.Pools.ApplyPool(ctx, o.buildPoolSpec(ctx, cur, cur.RuntimeID)); err != nil {
						return err
					}
					sc.Logf("Applied updated PHP-FPM pool %s on %s", slug, cur.RuntimeID)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					cur, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil || cur.Lifecycle != LifecycleReady || o.cfg.Pools == nil {
						return nil
					}
					_ = o.cfg.Repo.UpdatePHPSettingsJSON(ctx, cur.ID, string(prevBytes))
					return o.cfg.Pools.ApplyPool(ctx, o.buildPoolSpec(ctx, cur, cur.RuntimeID))
				},
			},
			{
				Name:      "sync_nginx_upload_limit",
				Weight:    30,
				Resumable: true,
				Timeout:   45 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					cur, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if cur.Lifecycle != LifecycleReady || o.cfg.Web == nil {
						return nil
					}
					if err := o.cfg.Web.ApplyVhost(ctx, webserver.VhostSpec{
						Slug:         cur.Slug,
						Name:         cur.Name,
						Domain:       cur.Domain,
						RuntimeID:    cur.RuntimeID,
						HTTPPort:     rcfg.HTTPPort,
						HTTPSPort:    rcfg.HTTPSPort,
						HTTPSEnabled: cur.HTTPSEnabled,
						Enabled:      true,
						MaxBodySize:  next.UploadMaxFilesize,
						ReadTimeout:  next.MaxExecutionTime,
					}); err != nil {
						return err
					}
					sc.Logf("Synced Nginx client_max_body_size=%s & read_timeout=%ds for %s", next.UploadMaxFilesize, next.MaxExecutionTime, slug)
					return nil
				},
			},
		},
	})
}

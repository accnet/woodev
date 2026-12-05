package site

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/webserver"
)

type toggleJobParams struct {
	Slug      string `json:"slug"`
	RuntimeID string `json:"runtime_id"`
	Domain    string `json:"domain"`
	HTTPPort  int    `json:"http_port"`
	HTTPSPort int    `json:"https_port"`
}

// Disable switches a site's Nginx vhost to a 503 disabled page and removes its PHP-FPM pool without touching site files or DB (SITE-07).
func (o *Orchestrator) Disable(ctx context.Context, slug, actor string) (jobs.JobID, error) {
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if s.Lifecycle == LifecycleDisabled {
		return "", core.ConflictError(fmt.Sprintf("site %q is already disabled", slug), "", nil)
	}
	if !CanTransition(s.Lifecycle, LifecycleDisabled) {
		return "", core.ConflictError(
			fmt.Sprintf("cannot disable site %q while lifecycle is %q", slug, s.Lifecycle),
			"Wait for ongoing operations to complete.",
			nil,
		)
	}
	if actor == "" {
		actor = "daemon"
	}
	rcfg := o.cfg.ConfigProvider(ctx)
	params := toggleJobParams{
		Slug:      s.Slug,
		RuntimeID: s.RuntimeID,
		Domain:    s.Domain,
		HTTPPort:  rcfg.HTTPPort,
		HTTPSPort: rcfg.HTTPSPort,
	}
	spec, err := o.buildDisableSpec(params, actor)
	if err != nil {
		return "", err
	}
	return o.cfg.Jobs.Submit(ctx, spec)
}

// Enable restores a disabled site's PHP-FPM pool and active Nginx vhost without altering data (SITE-07).
func (o *Orchestrator) Enable(ctx context.Context, slug, actor string) (jobs.JobID, error) {
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if s.Lifecycle == LifecycleReady {
		return "", core.ConflictError(fmt.Sprintf("site %q is already enabled", slug), "", nil)
	}
	if !CanTransition(s.Lifecycle, LifecycleReady) {
		return "", core.ConflictError(
			fmt.Sprintf("cannot enable site %q while lifecycle is %q", slug, s.Lifecycle),
			"Only disabled sites can be enabled.",
			nil,
		)
	}
	if actor == "" {
		actor = "daemon"
	}
	rcfg := o.cfg.ConfigProvider(ctx)
	params := toggleJobParams{
		Slug:      s.Slug,
		RuntimeID: s.RuntimeID,
		Domain:    s.Domain,
		HTTPPort:  rcfg.HTTPPort,
		HTTPSPort: rcfg.HTTPSPort,
	}
	spec, err := o.buildEnableSpec(params, actor)
	if err != nil {
		return "", err
	}
	return o.cfg.Jobs.Submit(ctx, spec)
}

func (o *Orchestrator) buildDisableSpec(params toggleJobParams, actor string) (jobs.Spec, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return jobs.Spec{}, err
	}
	slug := params.Slug
	resumable := !o.cfg.NonResumableSteps
	checkFault := func(step string) error {
		if o.cfg.FaultHook != nil {
			return o.cfg.FaultHook(step)
		}
		return nil
	}

	return jobs.Spec{
		Type:       "site.disable",
		TargetType: "site",
		TargetID:   slug,
		Actor:      actor,
		ParamsJSON: string(rawParams),
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "runtime:" + params.RuntimeID, Mode: jobs.LockRead},
			{Key: "site:" + slug, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:      "apply_disabled_vhost",
				Weight:    40,
				Resumable: resumable,
				Timeout:   45 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := checkFault("apply_disabled_vhost"); err != nil {
						return err
					}
					s, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if o.cfg.Web != nil {
						if err := o.cfg.Web.ApplyVhost(ctx, webserver.VhostSpec{
							Slug:         s.Slug,
							Domain:       s.Domain,
							RuntimeID:    s.RuntimeID,
							HTTPPort:     params.HTTPPort,
							HTTPSPort:    params.HTTPSPort,
							HTTPSEnabled: s.HTTPSEnabled,
							Enabled:      false,
						}); err != nil {
							return err
						}
						sc.Logf("Switched Nginx vhost for %s to 503 Site Disabled", s.Domain)
					}
					return nil
				},
				Undo: func(ctx context.Context, sc *jobs.StepContext) error {
					s, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil || o.cfg.Web == nil {
						return nil
					}
					sc.Logf("Restoring active Nginx vhost for %s", s.Domain)
					return o.cfg.Web.ApplyVhost(ctx, webserver.VhostSpec{
						Slug:         s.Slug,
						Domain:       s.Domain,
						RuntimeID:    s.RuntimeID,
						HTTPPort:     params.HTTPPort,
						HTTPSPort:    params.HTTPSPort,
						HTTPSEnabled: s.HTTPSEnabled,
						Enabled:      true,
					})
				},
			},
			{
				Name:      StepRemoveFPMPool,
				Weight:    40,
				Resumable: resumable,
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
					sc.Logf("Removed PHP-FPM pool %s from %s (resources freed)", slug, params.RuntimeID)
					return nil
				},
				Undo: func(ctx context.Context, sc *jobs.StepContext) error {
					if o.cfg.Pools == nil {
						return nil
					}
					s, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return nil
					}
					sc.Logf("Restoring PHP-FPM pool %s on %s", slug, s.RuntimeID)
					return o.cfg.Pools.ApplyPool(ctx, runtime.PoolSpec{
						RuntimeID:        s.RuntimeID,
						Slug:             s.Slug,
						UID:              s.UID,
						CustomINIContent: o.readSiteCustomINI(s.Slug),
					})
				},
			},
			{
				Name:      "mark_disabled",
				Weight:    20,
				Resumable: resumable,
				Timeout:   20 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := checkFault("mark_disabled"); err != nil {
						return err
					}
					s, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if err := o.cfg.Repo.UpdateLifecycle(ctx, s.ID, LifecycleDisabled, ""); err != nil {
						return err
					}
					if o.cfg.DNS != nil {
						domains := o.collectActiveDomains(ctx, "", s.Domain)
						_ = o.cfg.DNS.SyncNginxAliases(ctx, domains)
					}
					o.publishSiteEvent(s.Slug, string(LifecycleDisabled))
					sc.Logf("Site %s marked disabled (files and database preserved)", s.Slug)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					s, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return nil
					}
					_ = o.cfg.Repo.UpdateLifecycle(ctx, s.ID, LifecycleReady, "")
					o.publishSiteEvent(s.Slug, string(LifecycleReady))
					return nil
				},
			},
		},
	}, nil
}

func (o *Orchestrator) buildEnableSpec(params toggleJobParams, actor string) (jobs.Spec, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return jobs.Spec{}, err
	}
	slug := params.Slug
	resumable := !o.cfg.NonResumableSteps
	checkFault := func(step string) error {
		if o.cfg.FaultHook != nil {
			return o.cfg.FaultHook(step)
		}
		return nil
	}

	return jobs.Spec{
		Type:       "site.enable",
		TargetType: "site",
		TargetID:   slug,
		Actor:      actor,
		ParamsJSON: string(rawParams),
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "runtime:" + params.RuntimeID, Mode: jobs.LockRead},
			{Key: "site:" + slug, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:      StepApplyFPMPool,
				Weight:    40,
				Resumable: resumable,
				Timeout:   60 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := checkFault(StepApplyFPMPool); err != nil {
						return err
					}
					if o.cfg.Pools == nil {
						return nil
					}
					s, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if err := o.cfg.Pools.ApplyPool(ctx, runtime.PoolSpec{
						RuntimeID:        s.RuntimeID,
						Slug:             s.Slug,
						UID:              s.UID,
						CustomINIContent: o.readSiteCustomINI(s.Slug),
					}); err != nil {
						return err
					}
					sc.Logf("Restored PHP-FPM pool %s on %s", s.Slug, s.RuntimeID)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					if o.cfg.Pools == nil {
						return nil
					}
					return o.cfg.Pools.RemovePool(ctx, params.RuntimeID, slug)
				},
			},
			{
				Name:      StepApplyNginxVhost,
				Weight:    40,
				Resumable: resumable,
				Timeout:   60 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := checkFault(StepApplyNginxVhost); err != nil {
						return err
					}
					s, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if o.cfg.Web != nil {
						if err := o.cfg.Web.ApplyVhost(ctx, webserver.VhostSpec{
							Slug:         s.Slug,
							Domain:       s.Domain,
							RuntimeID:    s.RuntimeID,
							HTTPPort:     params.HTTPPort,
							HTTPSPort:    params.HTTPSPort,
							HTTPSEnabled: s.HTTPSEnabled,
							Enabled:      true,
						}); err != nil {
							return err
						}
						sc.Logf("Restored active Nginx vhost for %s", s.Domain)
					}
					if o.cfg.DNS != nil {
						domains := o.collectActiveDomains(ctx, s.Domain, "")
						if err := o.cfg.DNS.SyncNginxAliases(ctx, domains); err != nil {
							return err
						}
					}
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					s, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil || o.cfg.Web == nil {
						return nil
					}
					return o.cfg.Web.ApplyVhost(ctx, webserver.VhostSpec{
						Slug:         s.Slug,
						Domain:       s.Domain,
						RuntimeID:    s.RuntimeID,
						HTTPPort:     params.HTTPPort,
						HTTPSPort:    params.HTTPSPort,
						HTTPSEnabled: s.HTTPSEnabled,
						Enabled:      false,
					})
				},
			},
			{
				Name:      StepVerifyHealth,
				Weight:    20,
				Resumable: resumable,
				Timeout:   30 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := checkFault(StepVerifyHealth); err != nil {
						return err
					}
					s, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if !o.cfg.SkipHealthProbe && params.HTTPPort > 0 {
						if err := probeSiteHTTP(ctx, params.HTTPPort, s.Domain); err != nil {
							return err
						}
					}
					if err := o.cfg.Repo.UpdateLifecycle(ctx, s.ID, LifecycleReady, ""); err != nil {
						return err
					}
					o.publishSiteEvent(s.Slug, string(LifecycleReady))
					sc.Logf("Site %s re-enabled and healthy", s.Slug)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					s, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return nil
					}
					_ = o.cfg.Repo.UpdateLifecycle(ctx, s.ID, LifecycleDisabled, "")
					o.publishSiteEvent(s.Slug, string(LifecycleDisabled))
					return nil
				},
			},
		},
	}, nil
}

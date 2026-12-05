package site

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/webserver"
)

const (
	StepApplyNewFPMPool    = "apply_new_fpm_pool"
	StepSwitchNginxVhost   = "switch_nginx_upstream"
	StepProbeSwitchedSite  = "probe_switched_site"
	StepPersistRuntimeID   = "persist_runtime_id"
	StepRemoveOldFPMPool   = "remove_old_fpm_pool"
)

type switchRuntimeParams struct {
	Slug        string `json:"slug"`
	FromRuntime string `json:"from_runtime"`
	ToRuntime   string `json:"to_runtime"`
	HTTPPort    int    `json:"http_port"`
	HTTPSPort   int    `json:"https_port"`
}

// NormalizeRuntimeID accepts "8.2" or "php-8.2" and returns "php-8.2".
func NormalizeRuntimeID(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "php-") {
		v = "php-" + v
	}
	return v
}

// SwitchRuntime moves a site from its current PHP runtime to targetRuntimeID without altering site files or DB (RT-11).
// Pipeline for ready sites: apply new pool -> switch Nginx upstream -> HTTP probe -> persist DB -> remove old pool.
// If Nginx reload or HTTP probe fails, automatic Undo restores the original upstream and removes the temporary new pool.
func (o *Orchestrator) SwitchRuntime(ctx context.Context, slug, targetRuntimeID, actor string) (jobs.JobID, error) {
	targetRuntimeID = NormalizeRuntimeID(targetRuntimeID)
	if err := runtime.ValidatePHPVersion(strings.TrimPrefix(targetRuntimeID, "php-")); err != nil {
		return "", err
	}
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if s.RuntimeID == targetRuntimeID {
		return "", core.ConflictError(fmt.Sprintf("site %q is already using %s", slug, targetRuntimeID), "", nil)
	}
	if s.Lifecycle != LifecycleReady && s.Lifecycle != LifecycleDisabled {
		return "", core.ConflictError(
			fmt.Sprintf("cannot switch PHP version for site %q while lifecycle is %q", slug, s.Lifecycle),
			"Wait for ongoing operations to complete.",
			nil,
		)
	}
	if err := o.cfg.Repo.CheckRuntimeReady(ctx, targetRuntimeID); err != nil {
		return "", err
	}
	if actor == "" {
		actor = "daemon"
	}

	rcfg := o.cfg.ConfigProvider(ctx)
	params := switchRuntimeParams{
		Slug:        s.Slug,
		FromRuntime: s.RuntimeID,
		ToRuntime:   targetRuntimeID,
		HTTPPort:    rcfg.HTTPPort,
		HTTPSPort:   rcfg.HTTPSPort,
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return "", err
	}

	// Canonical deadlock-free lock ordering: stack -> runtimes (alphabetical) -> site.
	rtA, rtB := params.FromRuntime, params.ToRuntime
	if rtA > rtB {
		rtA, rtB = rtB, rtA
	}
	locks := []jobs.LockRequest{
		{Key: "stack", Mode: jobs.LockRead},
		{Key: "runtime:" + rtA, Mode: jobs.LockRead},
		{Key: "runtime:" + rtB, Mode: jobs.LockRead},
		{Key: "site:" + slug, Mode: jobs.LockWrite},
	}

	checkFault := func(step string) error {
		if o.cfg.FaultHook != nil {
			return o.cfg.FaultHook(step)
		}
		return nil
	}

	// Disabled sites have no active pool or active vhost; only DB metadata changes.
	if s.Lifecycle == LifecycleDisabled {
		return o.cfg.Jobs.Submit(ctx, jobs.Spec{
			Type:       "site.switch_runtime",
			TargetType: "site",
			TargetID:   slug,
			Actor:      actor,
			ParamsJSON: string(rawParams),
			Locks:      locks,
			Steps: []jobs.Step{
				{
					Name:      StepPersistRuntimeID,
					Weight:    100,
					Resumable: true,
					Timeout:   15 * time.Second,
					Do: func(ctx context.Context, sc *jobs.StepContext) error {
						if err := o.cfg.Repo.UpdateRuntimeID(ctx, s.ID, targetRuntimeID); err != nil {
							return err
						}
						o.publishSiteEvent(s.Slug, string(s.Lifecycle))
						sc.Logf("Updated disabled site %s runtime %s -> %s", s.Slug, params.FromRuntime, targetRuntimeID)
						return nil
					},
				},
			},
		})
	}

	return o.cfg.Jobs.Submit(ctx, jobs.Spec{
		Type:       "site.switch_runtime",
		TargetType: "site",
		TargetID:   slug,
		Actor:      actor,
		ParamsJSON: string(rawParams),
		Locks:      locks,
		Steps: []jobs.Step{
			{
				Name:      StepApplyNewFPMPool,
				Weight:    25,
				Resumable: true,
				Timeout:   60 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := checkFault(StepApplyNewFPMPool); err != nil {
						return err
					}
					if o.cfg.Pools == nil {
						return nil
					}
					cur, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if err := o.cfg.Pools.ApplyPool(ctx, runtime.PoolSpec{
						RuntimeID:        params.ToRuntime,
						Slug:             cur.Slug,
						UID:              cur.UID,
						CustomINIContent: o.readSiteCustomINI(cur.Slug),
					}); err != nil {
						return err
					}
					sc.Logf("Applied PHP-FPM pool %s on target runtime %s", cur.Slug, params.ToRuntime)
					return nil
				},
				Undo: func(ctx context.Context, sc *jobs.StepContext) error {
					if o.cfg.Pools == nil {
						return nil
					}
					sc.Logf("Rolling back new FPM pool %s on %s", slug, params.ToRuntime)
					return o.cfg.Pools.RemovePool(ctx, params.ToRuntime, slug)
				},
			},
			{
				Name:      StepSwitchNginxVhost,
				Weight:    25,
				Resumable: true,
				Timeout:   60 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := checkFault(StepSwitchNginxVhost); err != nil {
						return err
					}
					if o.cfg.Web == nil {
						return nil
					}
					cur, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if err := o.cfg.Web.ApplyVhost(ctx, webserver.VhostSpec{
						Slug:         cur.Slug,
						Name:         cur.Name,
						Domain:       cur.Domain,
						RuntimeID:    params.ToRuntime,
						HTTPPort:     params.HTTPPort,
						HTTPSPort:    params.HTTPSPort,
						HTTPSEnabled: cur.HTTPSEnabled,
						Enabled:      true,
					}); err != nil {
						return err
					}
					sc.Logf("Switched Nginx upstream for %s to %s", cur.Domain, params.ToRuntime)
					return nil
				},
				Undo: func(ctx context.Context, sc *jobs.StepContext) error {
					if o.cfg.Web == nil {
						return nil
					}
					cur, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return nil
					}
					sc.Logf("Restoring Nginx upstream for %s back to %s", cur.Domain, params.FromRuntime)
					return o.cfg.Web.ApplyVhost(ctx, webserver.VhostSpec{
						Slug:         cur.Slug,
						Name:         cur.Name,
						Domain:       cur.Domain,
						RuntimeID:    params.FromRuntime,
						HTTPPort:     params.HTTPPort,
						HTTPSPort:    params.HTTPSPort,
						HTTPSEnabled: cur.HTTPSEnabled,
						Enabled:      true,
					})
				},
			},
			{
				Name:      StepProbeSwitchedSite,
				Weight:    20,
				Resumable: true,
				Timeout:   30 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := checkFault(StepProbeSwitchedSite); err != nil {
						return err
					}
					if params.HTTPPort <= 0 || o.cfg.Web == nil {
						return nil
					}
					cur, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if err := probeSiteHTTP(ctx, params.HTTPPort, cur.Domain); err != nil {
						return err
					}
					sc.Logf("Verified HTTP health probe on %s under %s", cur.Domain, params.ToRuntime)
					return nil
				},
			},
			{
				Name:      StepPersistRuntimeID,
				Weight:    15,
				Resumable: true,
				Timeout:   15 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := checkFault(StepPersistRuntimeID); err != nil {
						return err
					}
					cur, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return err
					}
					if err := o.cfg.Repo.UpdateRuntimeID(ctx, cur.ID, params.ToRuntime); err != nil {
						return err
					}
					o.publishSiteEvent(cur.Slug, string(cur.Lifecycle))
					sc.Logf("Persisted runtime_id=%s for %s", params.ToRuntime, cur.Slug)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					cur, err := o.cfg.Repo.GetBySlug(ctx, slug)
					if err != nil {
						return nil
					}
					_ = o.cfg.Repo.UpdateRuntimeID(ctx, cur.ID, params.FromRuntime)
					o.publishSiteEvent(cur.Slug, string(cur.Lifecycle))
					return nil
				},
			},
			{
				Name:      StepRemoveOldFPMPool,
				Weight:    15,
				Resumable: true,
				Timeout:   45 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if o.cfg.Pools == nil {
						return nil
					}
					if err := o.cfg.Pools.RemovePool(ctx, params.FromRuntime, slug); err != nil {
						return err
					}
					sc.Logf("Removed previous FPM pool %s from %s", slug, params.FromRuntime)
					return nil
				},
			},
		},
	})
}

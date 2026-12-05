package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/database"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/webserver"
)

// DetectDrift compares desired rendered config hashes (compose.yaml, per-site Nginx vhosts, PHP-FPM pools)
// against observed files on disk (HRD-01).
func (d *Daemon) DetectDrift(ctx context.Context) ([]stack.DriftItem, error) {
	var drifted []stack.DriftItem
	cfg, err := d.settings.Load(ctx, d.cfg.Paths.Root)
	if err != nil || !cfg.Initialized {
		return nil, nil
	}

	// 1. Check generated/compose/compose.yaml
	spec := d.buildCurrentSpec(ctx)
	desiredCompose, _, err := stack.Render(spec)
	if err == nil {
		wantHash := shortSHA256(desiredCompose)
		obsBytes, rErr := os.ReadFile(d.cfg.Paths.ComposeFile())
		obsHash := "missing"
		if rErr == nil {
			obsHash = shortSHA256(obsBytes)
		}
		if obsHash != wantHash {
			drifted = append(drifted, stack.DriftItem{
				Kind:         "compose",
				Target:       "compose.yaml",
				ExpectedHash: wantHash,
				ObservedHash: obsHash,
				Reason:       "Observed compose.yaml differs from desired stack specification.",
			})
		}
	}

	// 2. Check per-site Nginx vhosts & PHP-FPM pools
	sites, err := d.siteRepo.List(ctx, site.ListFilter{})
	if err == nil {
		for _, s := range sites {
			if s.Lifecycle == site.LifecycleDeleting || s.Lifecycle == site.LifecycleProvisioning {
				continue
			}
			// Nginx vhost check
			vhostPath := filepath.Join(d.cfg.Paths.GeneratedDir(), "nginx", s.Slug+".conf")
			desiredVhost, vErr := webserver.RenderVhost(webserver.VhostSpec{
				Slug:         s.Slug,
				Name:         s.Name,
				Domain:       s.Domain,
				RuntimeID:    s.RuntimeID,
				HTTPPort:     cfg.HTTPPort,
				HTTPSPort:    cfg.HTTPSPort,
				HTTPSEnabled: s.HTTPSEnabled,
				Enabled:      s.Enabled && s.Lifecycle != site.LifecycleDisabled,
				GenericPHP:   s.Kind == site.KindBlank,
			})
			if vErr == nil {
				wantH := shortSHA256(desiredVhost)
				obsBytes, rErr := os.ReadFile(vhostPath)
				obsH := "missing"
				if rErr == nil {
					obsH = shortSHA256(obsBytes)
				}
				// Allow optional HTTP->HTTPS redirect variant without false positive if HTTPS is on.
				if obsH != wantH {
					matchedRedirect := false
					if s.HTTPSEnabled {
						if redirVhost, err2 := webserver.RenderVhost(webserver.VhostSpec{
							Slug:          s.Slug,
							Name:          s.Name,
							Domain:        s.Domain,
							RuntimeID:     s.RuntimeID,
							HTTPPort:      cfg.HTTPPort,
							HTTPSPort:     cfg.HTTPSPort,
							HTTPSEnabled:  true,
							HTTPSRedirect: true,
							Enabled:       s.Enabled && s.Lifecycle != site.LifecycleDisabled,
							GenericPHP:    s.Kind == site.KindBlank,
						}); err2 == nil && shortSHA256(redirVhost) == obsH {
							matchedRedirect = true
						}
					}
					if !matchedRedirect {
						drifted = append(drifted, stack.DriftItem{
							Kind:         "nginx_vhost",
							Target:       s.Slug + ".conf",
							ExpectedHash: wantH,
							ObservedHash: obsH,
							Reason:       fmt.Sprintf("Nginx vhost for %s drifted from desired state.", s.Slug),
						})
					}
				}
			}

			// PHP-FPM pool presence check for active sites
			if s.Enabled && s.Lifecycle == site.LifecycleReady {
				poolPath := filepath.Join(d.cfg.Paths.GeneratedDir(), "php", s.RuntimeID, "pools", s.Slug+".conf")
				if _, pErr := os.Stat(poolPath); pErr != nil {
					drifted = append(drifted, stack.DriftItem{
						Kind:         "php_pool",
						Target:       s.RuntimeID + "/" + s.Slug + ".conf",
						ExpectedHash: "present",
						ObservedHash: "missing",
						Reason:       fmt.Sprintf("PHP-FPM pool missing for active site %s.", s.Slug),
					})
				}
			}
		}
	}

	return drifted, nil
}

// RepairDrift submits a durable `stack.repair_drift` job that re-renders compose.yaml, site pools,
// site vhosts, and network aliases through the validated pipelines (HRD-01).
func (d *Daemon) RepairDrift(ctx context.Context, actor string) (jobs.JobID, error) {
	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "stack.repair_drift",
		TargetType: "stack",
		TargetID:   "woodev",
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:    "repair_compose_and_stack",
				Timeout: 3 * time.Minute,
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					spec := d.buildCurrentSpec(stepCtx)
					sctx.Logf("Re-rendering and validating compose.yaml...")
					if _, err := d.stackMgr.ApplyCompose(stepCtx, spec); err != nil {
						return err
					}
					if err := d.compose.Up(stepCtx, spec.ProjectName, d.cfg.Paths.ComposeFile(), true); err != nil {
						return err
					}
					if d.watcher != nil {
						d.watcher.ConfigureFromSpec(spec, "running")
						d.watcher.SetAllDesired("running")
						d.watcher.Refresh(stepCtx)
					}
					d.persistDesiredState(stepCtx, "", "running")
					return nil
				},
			},
			{
				Name: "repair_site_pools_and_vhosts",
				Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
					sites, err := d.siteRepo.List(stepCtx, site.ListFilter{})
					if err != nil {
						return err
					}
					for i := range sites {
						st := &sites[i]
						if st.Lifecycle == site.LifecycleDeleting || st.Lifecycle == site.LifecycleProvisioning {
							continue
						}
						if st.Enabled && st.Lifecycle == site.LifecycleReady {
							sctx.Logf("Repairing PHP-FPM pool for %s (%s)...", st.Slug, st.RuntimeID)
							if err := d.siteOrch.RefreshSitePool(stepCtx, st.Slug); err != nil {
								return err
							}
						}
						sctx.Logf("Repairing Nginx vhost for %s (%s)...", st.Slug, st.Domain)
						if err := d.siteOrch.RefreshVhostAndAliases(stepCtx, st, ""); err != nil {
							return err
						}
					}
					sctx.Logf("Drift repair completed cleanly.")
					return nil
				},
			},
		},
	})
}

// DetectServiceRecoveryAlerts identifies crash-looping, exited, or unhealthy managed containers
// and captures recent log lines + guided recovery steps (HRD-02).
func (d *Daemon) DetectServiceRecoveryAlerts(ctx context.Context) []stack.RecoveryAlert {
	snap := d.watcher.Snapshot()
	if !snap.DockerReachable {
		return nil
	}
	var alerts []stack.RecoveryAlert
	for _, svc := range snap.Services {
		crashing := svc.Unexpected ||
			svc.Observed == "restarting" ||
			svc.Health == "unhealthy" ||
			(svc.Desired == "running" && (svc.Observed == "stopped" || svc.Observed == "exited" || svc.Observed == "dead" || svc.Observed == "missing"))
		if !crashing {
			continue
		}
		tailLogs := ""
		if svc.ContainerID != "" {
			tCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			if rc, err := d.docker.StreamLogs(tCtx, svc.ContainerID, docker.LogOptions{Tail: "25"}); err == nil {
				raw, _ := io.ReadAll(io.LimitReader(rc, 8192))
				_ = rc.Close()
				tailLogs = ScrubSecrets(strings.TrimSpace(string(raw)))
			}
			cancel()
		}
		guidance := "Inspect the recent container logs below, then click 'Repair Drift & Config' to re-render validated configs or 'Restart' the service."
		if svc.Name == "nginx" {
			guidance = "Check site custom.conf overrides for Nginx syntax errors, or click 'Repair Drift & Config' to re-apply validated vhosts."
		} else if strings.HasPrefix(svc.Name, "php-") {
			guidance = "Check site custom.ini or pool settings for syntax errors, or click 'Repair Drift & Config' to restore valid pools."
		}
		alerts = append(alerts, stack.RecoveryAlert{
			Service:     svc.Name,
			ContainerID: svc.ContainerID,
			State:       svc.Observed,
			Health:      svc.Health,
			Guidance:    guidance,
			RecentLogs:  tailLogs,
		})
	}
	return alerts
}

// SampleServiceStats returns sparse-sampled CPU% and Memory usage for all running managed services (HRD-03).
func (d *Daemon) SampleServiceStats(ctx context.Context) map[string]stack.ServiceStats {
	d.statsMu.Lock()
	if time.Since(d.statsAt) < 5*time.Second && d.statsCache != nil {
		cp := make(map[string]stack.ServiceStats, len(d.statsCache))
		for k, v := range d.statsCache {
			cp[k] = v
		}
		d.statsMu.Unlock()
		return cp
	}
	d.statsMu.Unlock()

	snap := d.watcher.Snapshot()
	if !snap.DockerReachable {
		return nil
	}
	out := make(map[string]stack.ServiceStats, len(snap.Services))
	var (
		wg    sync.WaitGroup
		outMu sync.Mutex
	)
	for _, svc := range snap.Services {
		if svc.Observed != "running" || svc.ContainerID == "" {
			continue
		}
		wg.Add(1)
		go func(svc stack.ServiceStatus) {
			defer wg.Done()
			sCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			st, err := d.docker.ContainerStats(sCtx, svc.ContainerID)
			cancel()
			if err != nil {
				return
			}
			outMu.Lock()
			out[svc.Name] = stack.ServiceStats{
				CPUPercent: st.CPUPercent,
				MemBytes:   st.MemUsage,
				MemLimit:   st.MemLimit,
				Display:    fmt.Sprintf("%.1f%% · %s", st.CPUPercent, database.FormatBytes(int64(st.MemUsage))),
			}
			outMu.Unlock()
		}(svc)
	}
	wg.Wait()

	d.statsMu.Lock()
	d.statsCache = out
	d.statsAt = time.Now()
	d.statsMu.Unlock()
	return out
}

func shortSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:12]
}

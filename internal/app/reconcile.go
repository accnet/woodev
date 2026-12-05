package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"os"

	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/stack"
)

// ReconcileReport summarizes actions performed by Daemon.ReconcileOnStartup (ONB-06).
type ReconcileReport struct {
	Initialized         bool       `json:"initialized"`
	ComposeDrifted      bool       `json:"compose_drifted"`
	ComposeUpdated      bool       `json:"compose_updated"`
	StackStartTriggered bool       `json:"stack_start_triggered"`
	StackJobID          jobs.JobID `json:"stack_job_id,omitempty"`
}

// ReconcileOnStartup verifies artifact drift against desired state and ensures the stack is started when AutoStart is enabled.
func (d *Daemon) ReconcileOnStartup(ctx context.Context) ReconcileReport {
	cfg, err := d.settings.Load(ctx, d.cfg.Paths.Root)
	if err != nil || !cfg.Initialized {
		return ReconcileReport{Initialized: false}
	}

	rep := ReconcileReport{Initialized: true}
	spec := d.buildCurrentSpec(ctx)
	d.watcher.ConfigureFromSpec(spec, "running")

	// 1. Compare desired compose hash vs persisted setting AND on-disk compose.yaml.
	_, desiredHash, err := stack.Render(spec)
	if err == nil {
		diskHash := ""
		if raw, rErr := os.ReadFile(d.cfg.Paths.ComposeFile()); rErr == nil {
			sum := sha256.Sum256(raw)
			diskHash = hex.EncodeToString(sum[:])
		}
		if cfg.ComposeHash != desiredHash || diskHash != desiredHash {
			rep.ComposeDrifted = true
			if appliedHash, aErr := d.stackMgr.ApplyCompose(ctx, spec); aErr != nil {
				d.logger.Warn("startup reconcile failed to update drifted compose.yaml", slog.Any("err", aErr))
			} else {
				_ = d.settings.SetKey(ctx, "compose_hash", appliedHash)
				rep.ComposeUpdated = true
				d.logger.Info("startup reconcile updated compose.yaml", slog.String("sha256", appliedHash[:12]))
			}
		}
	}

	// 2. Refresh observed state; if AutoStart is enabled and stack is not healthy while Docker is reachable, start stack.
	snap := d.watcher.Refresh(ctx)
	if cfg.AutoStart && snap.DockerReachable && snap.StackHealth != "healthy" {
		if id, sErr := d.stackMgr.StartStack(ctx, spec, "daemon"); sErr != nil {
			d.logger.Warn("startup reconcile failed to submit stack.start", slog.Any("err", sErr))
		} else {
			rep.StackStartTriggered = true
			rep.StackJobID = id
			d.logger.Info("startup reconcile submitted stack.start", slog.String("job_id", string(id)))
		}
	}
	return rep
}

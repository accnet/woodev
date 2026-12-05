package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"strings"

	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/store"
)

const (
	settingStackDesiredState    = "stack_desired_state"
	settingServiceDesiredStates = "service_desired_states"
)

// ReconcileReport summarizes actions performed by Daemon.ReconcileOnStartup (ONB-06).
type ReconcileReport struct {
	Initialized         bool       `json:"initialized"`
	ComposeDrifted      bool       `json:"compose_drifted"`
	ComposeUpdated      bool       `json:"compose_updated"`
	StackStartTriggered bool       `json:"stack_start_triggered"`
	StackJobID          jobs.JobID `json:"stack_job_id,omitempty"`
}

// loadPersistedDesiredState resolves the desired stack state ("running" | "stopped") and per-service
// overrides across daemon restarts. For existing workspaces created prior to explicit setting persistence,
// it falls back to inspecting the most recent succeeded stack-level job.
func loadPersistedDesiredState(ctx context.Context, st *store.Store) (string, map[string]string) {
	stackDesired := ""
	perService := map[string]string{}
	if st == nil {
		return "running", perService
	}

	var rawStack string
	if err := st.Reader().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingStackDesiredState).Scan(&rawStack); err == nil {
		rawStack = strings.TrimSpace(rawStack)
		if rawStack == "running" || rawStack == "stopped" {
			stackDesired = rawStack
		}
	}

	if stackDesired == "" {
		var lastJobType string
		err := st.Reader().QueryRowContext(ctx,
			`SELECT type FROM jobs
			 WHERE type IN ('onboarding.init', 'stack.start', 'stack.stop', 'stack.restart', 'drift.repair')
			   AND status = 'succeeded'
			 ORDER BY created_at DESC LIMIT 1`,
		).Scan(&lastJobType)
		if err == nil && lastJobType == "stack.stop" {
			stackDesired = "stopped"
		} else {
			stackDesired = "running"
		}
	}

	var rawPerSvc string
	if err := st.Reader().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingServiceDesiredStates).Scan(&rawPerSvc); err == nil && strings.TrimSpace(rawPerSvc) != "" {
		_ = json.Unmarshal([]byte(rawPerSvc), &perService)
	}
	return stackDesired, perService
}

func applyWatcherDesiredState(w *stack.Watcher, spec stack.Spec, stackDesired string, perService map[string]string) {
	if w == nil {
		return
	}
	if stackDesired != "stopped" {
		stackDesired = "running"
	}
	w.ConfigureFromSpec(spec, stackDesired)
	w.SetAllDesired(stackDesired)
	for svc, state := range perService {
		if state == "running" || state == "stopped" {
			w.SetServiceDesired(svc, state)
		}
	}
}

func (d *Daemon) persistDesiredState(ctx context.Context, service, state string) {
	if d.settings == nil || (state != "running" && state != "stopped") {
		return
	}
	if strings.TrimSpace(service) == "" {
		_ = d.settings.SetKey(ctx, settingStackDesiredState, state)
		_ = d.settings.SetKey(ctx, settingServiceDesiredStates, "{}")
		return
	}
	_, perSvc := loadPersistedDesiredState(ctx, d.store)
	if perSvc == nil {
		perSvc = map[string]string{}
	}
	perSvc[service] = state
	if b, err := json.Marshal(perSvc); err == nil {
		_ = d.settings.SetKey(ctx, settingServiceDesiredStates, string(b))
	}
}

// ReconcileOnStartup verifies artifact drift against desired state and ensures the stack is started when AutoStart is enabled.
func (d *Daemon) ReconcileOnStartup(ctx context.Context) ReconcileReport {
	cfg, err := d.settings.Load(ctx, d.cfg.Paths.Root)
	if err != nil || !cfg.Initialized {
		return ReconcileReport{Initialized: false}
	}

	rep := ReconcileReport{Initialized: true}
	spec := d.buildCurrentSpec(ctx)
	stackDesired, perSvc := loadPersistedDesiredState(ctx, d.store)
	applyWatcherDesiredState(d.watcher, spec, stackDesired, perSvc)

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

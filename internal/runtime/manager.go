package runtime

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
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/store"
)

// CatalogEntry describes a supported PHP version from the SPK-08 compatibility matrix.
type CatalogEntry struct {
	Version     string `json:"version"`
	RuntimeID   string `json:"runtime_id"`
	Label       string `json:"label"`
	Recommended bool   `json:"recommended"`
	Installed   bool   `json:"installed"`
	Status      string `json:"status,omitempty"`
	IsDefault   bool   `json:"is_default,omitempty"`
	SiteCount   int    `json:"site_count,omitempty"`
}

// Record represents an installed PHP runtime persisted in SQLite `runtimes`.
type Record struct {
	ID             string   `json:"id"`
	PHPVersion     string   `json:"php_version"`
	Profile        string   `json:"profile"`
	ImageTag       string   `json:"image_tag"`
	DockerfileHash string   `json:"dockerfile_hash"`
	IsDefault      bool     `json:"is_default"`
	ConfigJSON     string   `json:"config_json"`
	Status         string   `json:"status"`
	SiteCount      int      `json:"site_count"`
	SiteSlugs      []string `json:"site_slugs"`
	CreatedAt      string   `json:"created_at"`
	UpdatedAt      string   `json:"updated_at"`
}

// Impact describes the blast radius of mutating or removing a shared PHP runtime (RT-10 / RT-12).
type Impact struct {
	RuntimeID     string   `json:"runtime_id"`
	Action        string   `json:"action"` // remove | update_settings | restart
	AffectedSites []string `json:"affected_sites"`
	SiteCount     int      `json:"site_count"`
	IsDefault     bool     `json:"is_default"`
	TotalRuntimes int      `json:"total_runtimes"`
	Allowed       bool     `json:"allowed"`
	Reason        string   `json:"reason,omitempty"`
	Hint          string   `json:"hint,omitempty"`
}

// SupportedCatalog returns the canonical SPK-08 PHP minor version list.
func SupportedCatalog() []CatalogEntry {
	return []CatalogEntry{
		{Version: "8.1", RuntimeID: "php-8.1", Label: "PHP 8.1 (Legacy WP/Woo)"},
		{Version: "8.2", RuntimeID: "php-8.2", Label: "PHP 8.2 (Stable)"},
		{Version: "8.3", RuntimeID: "php-8.3", Label: "PHP 8.3 (Recommended)", Recommended: true},
		{Version: "8.4", RuntimeID: "php-8.4", Label: "PHP 8.4 (Latest)"},
	}
}

// StackSyncer bridges runtime lifecycle changes to the shared Docker Compose stack without circular imports.
type StackSyncer interface {
	SyncComposeAndStartService(ctx context.Context, service string) error
	SyncComposeAndRemoveService(ctx context.Context, service string) error
	SyncComposeAndRestartService(ctx context.Context, service string) error
}

// ManagerConfig configures the multi-PHP runtime manager (RT-10 / RT-12).
type ManagerConfig struct {
	Paths   core.Paths
	Project string
	Store   *store.Store
	Jobs    *jobs.Engine
	Docker  docker.Engine
	Stack   StackSyncer
}

// Manager manages installation, removal, impact analysis, and default selection of PHP runtimes.
type Manager struct {
	cfg ManagerConfig
}

// NewManager constructs a multi-PHP runtime manager.
func NewManager(cfg ManagerConfig) *Manager {
	return &Manager{cfg: cfg}
}

// SeedRuntimeLayout idempotently creates generated/php/<rtID>/{pools,conf} with per-runtime non-colliding default FPM pool.
func SeedRuntimeLayout(paths core.Paths, runtimeID string) error {
	poolsDir := filepath.Join(paths.PHPDir(), runtimeID, "pools")
	confDir := filepath.Join(paths.PHPDir(), runtimeID, "conf")
	confDDir := filepath.Join(confDir, "conf.d")
	for _, d := range []string{poolsDir, confDir, confDDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return core.ExternalError("fs", fmt.Sprintf("cannot create runtime dir %s", d), "", err)
		}
	}
	globalPath := filepath.Join(poolsDir, "00-global.conf")
	if _, err := os.Stat(globalPath); errors.Is(err, os.ErrNotExist) {
		if err := fsutil.AtomicWrite(globalPath, []byte("[global]\nerror_log = /proc/self/fd/2\ndaemonize = no\n"), 0o644); err != nil {
			return core.ExternalError("fs", "cannot write 00-global.conf", "", err)
		}
	}
	defaultPoolPath := filepath.Join(poolsDir, "01-default.conf")
	if _, err := os.Stat(defaultPoolPath); errors.Is(err, os.ErrNotExist) {
		defaultPool := fmt.Sprintf(
			"[woodev_default]\nuser = www-data\ngroup = www-data\nlisten = /run/woodev-fpm/%s-default.sock\nlisten.owner = 101\nlisten.group = 101\nlisten.mode = 0660\npm = ondemand\npm.max_children = 2\npm.process_idle_timeout = 10s\n",
			runtimeID,
		)
		if err := fsutil.AtomicWrite(defaultPoolPath, []byte(defaultPool), 0o644); err != nil {
			return core.ExternalError("fs", "cannot write 01-default.conf", "", err)
		}
	}
	usersPath := filepath.Join(confDir, "users")
	if _, err := os.Stat(usersPath); errors.Is(err, os.ErrNotExist) {
		if err := fsutil.AtomicWrite(usersPath, []byte(""), 0o644); err != nil {
			return core.ExternalError("fs", "cannot seed runtime users file", "", err)
		}
	}
	return nil
}

// List returns all installed runtimes enriched with attached site slugs.
func (m *Manager) List(ctx context.Context) ([]Record, error) {
	rows, err := m.cfg.Store.Reader().QueryContext(ctx,
		`SELECT id, php_version, profile, image_tag, dockerfile_hash, is_default, config_json, status, created_at, updated_at
		 FROM runtimes ORDER BY php_version ASC, id ASC`,
	)
	if err != nil {
		return nil, core.ExternalError("sqlite", "failed to list runtimes", "", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Record
	for rows.Next() {
		var r Record
		var isDef int
		if err := rows.Scan(&r.ID, &r.PHPVersion, &r.Profile, &r.ImageTag, &r.DockerfileHash, &isDef, &r.ConfigJSON, &r.Status, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.IsDefault = isDef != 0
		r.SiteSlugs = []string{}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Attach site slugs per runtime.
	siteRows, err := m.cfg.Store.Reader().QueryContext(ctx, `SELECT runtime_id, slug FROM sites ORDER BY slug ASC`)
	if err == nil {
		defer func() { _ = siteRows.Close() }()
		byRT := map[string][]string{}
		for siteRows.Next() {
			var rtID, slug string
			if siteRows.Scan(&rtID, &slug) == nil {
				byRT[rtID] = append(byRT[rtID], slug)
			}
		}
		for i := range out {
			if slugs := byRT[out[i].ID]; len(slugs) > 0 {
				out[i].SiteSlugs = slugs
				out[i].SiteCount = len(slugs)
			}
		}
	}
	return out, nil
}

// Get returns a single installed runtime by ID.
func (m *Manager) Get(ctx context.Context, runtimeID string) (*Record, error) {
	list, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == runtimeID {
			return &list[i], nil
		}
	}
	return nil, core.NotFoundError(fmt.Sprintf("runtime %q is not installed", runtimeID), "Install it first or check installed runtimes.", nil)
}

// Catalog returns the full SPK-08 catalog merged with live install/default/site counts.
func (m *Manager) Catalog(ctx context.Context) ([]CatalogEntry, error) {
	installed, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]Record{}
	for _, r := range installed {
		byID[r.ID] = r
	}
	cat := SupportedCatalog()
	for i := range cat {
		if r, ok := byID[cat[i].RuntimeID]; ok {
			cat[i].Installed = true
			cat[i].Status = r.Status
			cat[i].IsDefault = r.IsDefault
			cat[i].SiteCount = r.SiteCount
		}
	}
	return cat, nil
}

// ImpactAnalysis evaluates blast radius and safety preconditions for removing or modifying a shared runtime.
func (m *Manager) ImpactAnalysis(ctx context.Context, runtimeID, action string) (Impact, error) {
	list, err := m.List(ctx)
	if err != nil {
		return Impact{}, err
	}
	var target *Record
	for i := range list {
		if list[i].ID == runtimeID {
			target = &list[i]
			break
		}
	}
	if target == nil {
		return Impact{}, core.NotFoundError(fmt.Sprintf("runtime %q not found", runtimeID), "", nil)
	}
	imp := Impact{
		RuntimeID:     runtimeID,
		Action:        action,
		AffectedSites: target.SiteSlugs,
		SiteCount:     target.SiteCount,
		IsDefault:     target.IsDefault,
		TotalRuntimes: len(list),
		Allowed:       true,
	}
	if action == "remove" {
		switch {
		case target.SiteCount > 0:
			imp.Allowed = false
			imp.Reason = fmt.Sprintf("runtime %q is still used by %d site(s): %s", runtimeID, target.SiteCount, strings.Join(target.SiteSlugs, ", "))
			imp.Hint = "Switch those sites to another PHP version first before removing this runtime."
		case len(list) <= 1:
			imp.Allowed = false
			imp.Reason = fmt.Sprintf("cannot remove %q because it is the only installed PHP runtime", runtimeID)
			imp.Hint = "Install another PHP version before removing this one."
		case target.IsDefault:
			imp.Allowed = false
			imp.Reason = fmt.Sprintf("cannot remove %q while it is set as the default PHP runtime", runtimeID)
			imp.Hint = "Set another installed PHP runtime as default first."
		}
	}
	return imp, nil
}

// SetDefault marks an installed ready runtime as the default PHP runtime for new websites.
func (m *Manager) SetDefault(ctx context.Context, runtimeID string) error {
	r, err := m.Get(ctx, runtimeID)
	if err != nil {
		return err
	}
	if r.Status != "ready" {
		return core.PreconditionError(fmt.Sprintf("runtime %q is %s (must be ready to set as default)", runtimeID, r.Status), "", nil)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := m.cfg.Store.Writer().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE runtimes SET is_default = 0, updated_at = ?`, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runtimes SET is_default = 1, updated_at = ? WHERE id = ?`, now, runtimeID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO settings(key, value, updated_at) VALUES('default_runtime_id', ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		runtimeID, now,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// Install submits a durable `runtime.install` job that builds/verifies the PHP image, registers it in SQLite,
// re-renders compose.yaml, and starts the new PHP runtime container without disturbing existing services.
func (m *Manager) Install(ctx context.Context, phpVersion, actor string) (jobs.JobID, error) {
	phpVersion = strings.TrimPrefix(strings.TrimSpace(phpVersion), "php-")
	if err := ValidatePHPVersion(phpVersion); err != nil {
		return "", err
	}
	rtID := "php-" + phpVersion
	if existing, err := m.Get(ctx, rtID); err == nil && existing != nil {
		return "", core.ConflictError(fmt.Sprintf("runtime %q is already installed (status=%s)", rtID, existing.Status), "", nil)
	}
	if actor == "" {
		actor = "daemon"
	}

	paramsBytes, _ := json.Marshal(map[string]string{"php_version": phpVersion, "runtime_id": rtID})
	var builtArt *BuildArtifact

	return m.cfg.Jobs.Submit(ctx, jobs.Spec{
		Type:       "runtime.install",
		TargetType: "runtime",
		TargetID:   rtID,
		Actor:      actor,
		ParamsJSON: string(paramsBytes),
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockWrite},
			{Key: "runtime:" + rtID, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:      "build_runtime_image",
				Weight:    50,
				Resumable: true,
				Timeout:   10 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					art, built, err := EnsureImage(ctx, m.cfg.Docker, phpVersion, func(line string) {
						sc.Logf("%s", line)
						if p, label, ok := ParseDockerBuildProgress(line); ok {
							sc.SetProgress(p, label)
						}
					})
					if err != nil {
						return err
					}
					builtArt = art
					if built {
						sc.Logf("Built runtime image %s", art.ImageTag)
					} else {
						sc.Logf("Reused cached runtime image %s", art.ImageTag)
					}
					return nil
				},
			},
			{
				Name:      "prepare_runtime_layout",
				Weight:    15,
				Resumable: true,
				Timeout:   30 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := SeedRuntimeLayout(m.cfg.Paths, rtID); err != nil {
						return err
					}
					if builtArt == nil {
						art, err := RenderBuildContext(phpVersion)
						if err != nil {
							return err
						}
						builtArt = art
					}
					now := time.Now().UTC().Format(time.RFC3339Nano)
					_, err := m.cfg.Store.Writer().ExecContext(ctx,
						`INSERT OR REPLACE INTO runtimes(id, php_version, profile, image_tag, dockerfile_hash, is_default, config_json, status, created_at, updated_at)
						 VALUES(?, ?, 'standard', ?, ?, 0, '{}', 'installing', ?, ?)`,
						rtID, phpVersion, builtArt.ImageTag, builtArt.Hash, now, now,
					)
					if err != nil {
						return core.ExternalError("sqlite", "failed to register runtime row", "", err)
					}
					sc.Logf("Seeded pools/conf directories and registered %s", rtID)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					_, _ = m.cfg.Store.Writer().ExecContext(ctx, `DELETE FROM runtimes WHERE id = ?`, rtID)
					_ = fsutil.SafeRemoveAll(m.cfg.Paths.PHPDir(), filepath.Join(m.cfg.Paths.PHPDir(), rtID))
					return nil
				},
			},
			{
				Name:      "start_runtime_service",
				Weight:    30,
				Resumable: true,
				Timeout:   3 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if m.cfg.Stack == nil {
						return nil
					}
					if err := m.cfg.Stack.SyncComposeAndStartService(ctx, rtID); err != nil {
						return err
					}
					sc.Logf("Updated compose.yaml and started %s service cleanly", rtID)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					_, _ = m.cfg.Store.Writer().ExecContext(ctx, `UPDATE runtimes SET status = 'removing' WHERE id = ?`, rtID)
					if m.cfg.Stack != nil {
						_ = m.cfg.Stack.SyncComposeAndRemoveService(ctx, rtID)
					}
					return nil
				},
			},
			{
				Name:      "mark_runtime_ready",
				Weight:    5,
				Resumable: true,
				Timeout:   15 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					now := time.Now().UTC().Format(time.RFC3339Nano)
					_, err := m.cfg.Store.Writer().ExecContext(ctx,
						`UPDATE runtimes SET status = 'ready', updated_at = ? WHERE id = ?`,
						now, rtID,
					)
					if err != nil {
						return err
					}
					sc.Logf("PHP runtime %s is ready", rtID)
					return nil
				},
			},
		},
	})
}

// Remove submits a durable `runtime.remove` job after enforcing zero attached sites, non-default, and non-last checks.
// Never deletes Docker images belonging to other runtimes.
func (m *Manager) Remove(ctx context.Context, runtimeID, actor string) (jobs.JobID, error) {
	imp, err := m.ImpactAnalysis(ctx, runtimeID, "remove")
	if err != nil {
		return "", err
	}
	if !imp.Allowed {
		return "", core.PreconditionError(imp.Reason, imp.Hint, nil)
	}
	if actor == "" {
		actor = "daemon"
	}
	paramsBytes, _ := json.Marshal(map[string]string{"runtime_id": runtimeID})

	return m.cfg.Jobs.Submit(ctx, jobs.Spec{
		Type:       "runtime.remove",
		TargetType: "runtime",
		TargetID:   runtimeID,
		Actor:      actor,
		ParamsJSON: string(paramsBytes),
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockWrite},
			{Key: "runtime:" + runtimeID, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:      "verify_zero_sites",
				Weight:    15,
				Resumable: true,
				Timeout:   15 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					// Re-check inside exclusive lock to eliminate TOCTOU races with concurrent site.create.
					recheck, err := m.ImpactAnalysis(ctx, runtimeID, "remove")
					if err != nil {
						return err
					}
					if !recheck.Allowed {
						return core.PreconditionError(recheck.Reason, recheck.Hint, nil)
					}
					now := time.Now().UTC().Format(time.RFC3339Nano)
					_, err = m.cfg.Store.Writer().ExecContext(ctx,
						`UPDATE runtimes SET status = 'removing', updated_at = ? WHERE id = ?`,
						now, runtimeID,
					)
					if err != nil {
						return err
					}
					sc.Logf("Verified 0 sites depend on %s; marked removing", runtimeID)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					now := time.Now().UTC().Format(time.RFC3339Nano)
					_, _ = m.cfg.Store.Writer().ExecContext(ctx,
						`UPDATE runtimes SET status = 'ready', updated_at = ? WHERE id = ?`,
						now, runtimeID,
					)
					return nil
				},
			},
			{
				Name:      "stop_remove_runtime_service",
				Weight:    55,
				Resumable: true,
				Timeout:   2 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if m.cfg.Stack != nil {
						if err := m.cfg.Stack.SyncComposeAndRemoveService(ctx, runtimeID); err != nil {
							return err
						}
					}
					sc.Logf("Removed service %s from compose.yaml and stopped container (other runtime images preserved)", runtimeID)
					return nil
				},
			},
			{
				Name:      "cleanup_runtime_state",
				Weight:    30,
				Resumable: true,
				Timeout:   30 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if _, err := m.cfg.Store.Writer().ExecContext(ctx, `DELETE FROM runtimes WHERE id = ?`, runtimeID); err != nil {
						return core.ExternalError("sqlite", "failed to delete runtime row", "", err)
					}
					_ = fsutil.SafeRemoveAll(m.cfg.Paths.PHPDir(), filepath.Join(m.cfg.Paths.PHPDir(), runtimeID))
					sc.Logf("Cleaned up generated/php/%s and removed runtime metadata", runtimeID)
					return nil
				},
			},
		},
	})
}

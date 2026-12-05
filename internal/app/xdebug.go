package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/runtime"
)

// GetSiteXdebugInfo returns Xdebug status, WSL/Linux client_host hints, path mappings, and VS Code launch.json (XDB-01).
func (d *Daemon) GetSiteXdebugInfo(ctx context.Context, slug string) (runtime.XdebugInfo, error) {
	s, err := d.siteRepo.GetBySlug(ctx, strings.TrimSpace(slug))
	if err != nil {
		return runtime.XdebugInfo{}, err
	}
	baseID, debugID := runtime.BaseAndDebugRuntimeIDs(s.RuntimeID)
	defHost, isWSL, wslHint := runtime.DetectXdebugHost()
	pubDir, _ := fsutil.SafeJoin(d.cfg.Paths.SitesDir(), filepath.Join(s.Slug, "public"))

	return runtime.XdebugInfo{
		Enabled:            s.XdebugEnabled || strings.HasSuffix(s.RuntimeID, "-debug"),
		BaseRuntimeID:      baseID,
		DebugRuntimeID:     debugID,
		ClientHost:         defHost,
		ClientPort:         9003,
		IsWSL:              isWSL,
		WSLWindowsHostHint: wslHint,
		ContainerPublicDir: "/srv/sites/" + s.Slug + "/public",
		HostPublicDir:      pubDir,
		VSCodeLaunchJSON:   runtime.BuildVSCodeLaunchJSON(s.Slug, 9003),
	}, nil
}

// ToggleSiteXdebug enables or disables Xdebug for a single site using ADR-011's dedicated `-debug` PHP runtime profile
// so non-debug sites continue running with ZERO Xdebug overhead (XDB-01).
func (d *Daemon) ToggleSiteXdebug(ctx context.Context, slug string, enable bool, clientHost string, clientPort int, actor string) (jobs.JobID, error) {
	s, err := d.siteRepo.GetBySlug(ctx, strings.TrimSpace(slug))
	if err != nil {
		return "", err
	}
	baseID, debugID := runtime.BaseAndDebugRuntimeIDs(s.RuntimeID)
	if clientHost == "" {
		clientHost, _, _ = runtime.DetectXdebugHost()
	}
	if clientPort <= 0 || clientPort > 65535 {
		clientPort = 9003
	}

	targetRT := baseID
	if enable {
		targetRT = debugID
		if err := d.ensureDebugRuntimeReady(ctx, baseID, debugID, clientHost, clientPort); err != nil {
			return "", err
		}
	}

	// If already on target runtime (e.g. changing client_host/port while enabled), reload debug runtime & update flag.
	if s.RuntimeID == targetRT {
		if err := d.siteRepo.SetXdebugEnabled(ctx, s.ID, enable); err != nil {
			return "", err
		}
		return d.jobs.Submit(ctx, jobs.Spec{
			Type:       "site.xdebug_toggle",
			TargetType: "site",
			TargetID:   s.Slug,
			Actor:      actor,
			Locks: []jobs.LockRequest{
				{Key: "stack", Mode: jobs.LockRead},
				{Key: "site:" + s.Slug, Mode: jobs.LockWrite},
			},
			Steps: []jobs.Step{
				{
					Name: "refresh_xdebug_config",
					Do: func(stepCtx context.Context, sctx *jobs.StepContext) error {
						if enable {
							_ = d.SyncComposeAndStartService(stepCtx, debugID)
						}
						sctx.Logf("Xdebug updated for %s (enabled=%v, runtime=%s, client=%s:%d).", s.Slug, enable, targetRT, clientHost, clientPort)
						return nil
					},
				},
			},
		})
	}

	// Switch the site between base runtime and -debug runtime via the battle-tested RT-11 pipeline!
	switchID, err := d.siteOrch.SwitchRuntime(ctx, s.Slug, targetRT, actor)
	if err != nil {
		return "", err
	}
	if err := d.waitJobSync(ctx, switchID, 2*time.Minute); err != nil {
		return "", err
	}
	_ = d.siteRepo.SetXdebugEnabled(ctx, s.ID, enable)
	return switchID, nil
}

// ensureDebugRuntimeReady registers `<base>-debug` reusing `<base>`'s already-built image (zero rebuild!),
// writes `99-woodev-xdebug-override.ini`, and starts the debug PHP-FPM service.
func (d *Daemon) ensureDebugRuntimeReady(ctx context.Context, baseID, debugID, clientHost string, clientPort int) error {
	var phpVer, imageTag, dfHash string
	err := d.store.Reader().QueryRowContext(ctx, `SELECT php_version, image_tag, dockerfile_hash FROM runtimes WHERE id = ?`, baseID).Scan(&phpVer, &imageTag, &dfHash)
	if errors.Is(err, sql.ErrNoRows) {
		return core.PreconditionError(fmt.Sprintf("base PHP runtime %q is not installed", baseID), "", err)
	}
	if err != nil {
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := d.store.Writer().ExecContext(ctx, `
		INSERT INTO runtimes (id, php_version, profile, image_tag, dockerfile_hash, is_default, config_json, status, created_at, updated_at)
		VALUES (?, ?, 'debug', ?, ?, 0, '{}', 'ready', ?, ?)
		ON CONFLICT(id) DO UPDATE SET image_tag = excluded.image_tag, dockerfile_hash = excluded.dockerfile_hash, status = 'ready', updated_at = excluded.updated_at
	`, debugID, phpVer, imageTag, dfHash, now, now); err != nil {
		return core.ExternalError("sqlite", "failed registering debug PHP runtime", "", err)
	}

	if err := runtime.SeedRuntimeLayout(d.cfg.Paths, debugID); err != nil {
		return err
	}
	confD := filepath.Join(d.cfg.Paths.GeneratedDir(), "php", debugID, "conf", "conf.d")
	if err := os.MkdirAll(confD, 0o755); err != nil {
		return err
	}
	iniBytes := runtime.RenderXdebugOverrideINI(clientHost, clientPort)
	if err := fsutil.AtomicWrite(filepath.Join(confD, "99-woodev-xdebug-override.ini"), iniBytes, 0o644); err != nil {
		return err
	}

	// Render compose.yaml with the debug PHP service and start/recreate it.
	return d.SyncComposeAndStartService(ctx, debugID)
}

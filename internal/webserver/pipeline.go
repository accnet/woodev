package webserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
)

// Manager manages Nginx virtual hosts with atomic swap, `nginx -t` validation, `nginx -s reload`,
// HTTP probing, and automatic rollback on failure (WEB-02).
type Manager struct {
	Paths   core.Paths
	Project string
	Docker  docker.Engine

	mu        sync.Mutex
	ProbeWait time.Duration
	SkipProbe bool
}

// NewManager creates an Nginx vhost manager scoped to workspace paths and compose project.
func NewManager(paths core.Paths, project string, eng docker.Engine) *Manager {
	if strings.TrimSpace(project) == "" {
		project = "woodev"
	}
	return &Manager{
		Paths:     paths,
		Project:   project,
		Docker:    eng,
		ProbeWait: 5 * time.Second,
	}
}

// ApplyVhost renders, validates (`nginx -t`), reloads (`nginx -s reload`), and probes a site's Nginx vhost.
// On any error (including syntax errors in user custom.conf), automatically rolls back to the previous config.
func (m *Manager) ApplyVhost(ctx context.Context, spec VhostSpec) error {
	vhostBytes, err := RenderVhost(spec)
	if err != nil {
		return err
	}
	return m.applyVhostBytes(ctx, spec, vhostBytes)
}

func (m *Manager) applyVhostBytes(ctx context.Context, spec VhostSpec, vhostBytes []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	nginxDir := m.Paths.NginxDir()
	if err := os.MkdirAll(nginxDir, 0o750); err != nil {
		return core.ExternalError("fs", "cannot create generated/nginx directory", "", err)
	}

	cid, err := m.findRunningNginx(ctx)
	if err != nil {
		return err
	}

	vhostPath := filepath.Join(nginxDir, spec.Slug+".conf")
	prevBytes, prevErr := os.ReadFile(vhostPath)
	hadPrev := prevErr == nil

	rollback := func() {
		if hadPrev {
			_ = fsutil.AtomicWrite(vhostPath, prevBytes, 0o644)
		} else {
			_ = os.Remove(vhostPath)
		}
	}

	// 1. Atomically swap candidate vhost into generated/nginx/ (mounted as /etc/nginx/conf.d).
	if err := fsutil.AtomicWrite(vhostPath, vhostBytes, 0o644); err != nil {
		return core.ExternalError("fs", "cannot write nginx vhost config", "", err)
	}

	// 2. Validate entire nginx config tree via `nginx -t` inside container (catches broken custom.conf too!).
	if err := m.validateNginxConfig(ctx, cid); err != nil {
		rollback()
		return err
	}

	// 3. Reload Nginx gracefully (`nginx -s reload`).
	if err := m.reloadNginx(ctx, cid); err != nil {
		rollback()
		_ = m.reloadNginx(ctx, cid)
		return err
	}

	// 4. Optional HTTP probe against 127.0.0.1:<HTTPPort> with Host: <domain> to verify nginx serves the vhost.
	if !m.SkipProbe && spec.HTTPPort > 0 {
		if err := m.probeVhost(ctx, spec.HTTPPort, spec.Domain, spec.Enabled); err != nil {
			rollback()
			_ = m.reloadNginx(ctx, cid)
			return err
		}
	}
	return nil
}

// RemoveVhost deletes `<slug>.conf`, validates, and reloads Nginx (rolling back on error).
func (m *Manager) RemoveVhost(ctx context.Context, slug string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	vhostPath := filepath.Join(m.Paths.NginxDir(), slug+".conf")
	prevBytes, err := os.ReadFile(vhostPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil // idempotent
	}
	if err != nil {
		return core.ExternalError("fs", "cannot read vhost before removal", "", err)
	}

	if err := os.Remove(vhostPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return core.ExternalError("fs", "cannot remove nginx vhost file", "", err)
	}

	cid, err := m.findRunningNginx(ctx)
	if err != nil {
		// Nginx not running; file is removed and will not load on next start.
		return nil
	}

	if err := m.validateNginxConfig(ctx, cid); err != nil {
		_ = fsutil.AtomicWrite(vhostPath, prevBytes, 0o644)
		return err
	}
	if err := m.reloadNginx(ctx, cid); err != nil {
		_ = fsutil.AtomicWrite(vhostPath, prevBytes, 0o644)
		return err
	}
	return nil
}

// VhostExists reports whether `<slug>.conf` exists in generated/nginx.
func (m *Manager) VhostExists(slug string) bool {
	_, err := os.Stat(filepath.Join(m.Paths.NginxDir(), slug+".conf"))
	return err == nil
}

func (m *Manager) findRunningNginx(ctx context.Context) (string, error) {
	list, err := m.Docker.ListContainers(ctx, m.Project)
	if err != nil {
		return "", err
	}
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == "nginx" {
			if c.State != "running" {
				return "", core.PreconditionError(
					fmt.Sprintf("nginx container is not running (state=%s)", c.State),
					"Start the shared stack or nginx service first.",
					nil,
				)
			}
			return c.ID, nil
		}
	}
	return "", core.PreconditionError(
		fmt.Sprintf("nginx container not found in project %q", m.Project),
		"Ensure the shared stack is started.",
		nil,
	)
}

func (m *Manager) validateNginxConfig(ctx context.Context, cid string) error {
	res, err := m.Docker.Exec(ctx, cid, docker.ExecConfig{
		User: "0:0",
		Cmd:  []string{"nginx", "-t"},
	})
	if err != nil {
		return core.ExternalError("nginx", "failed to run nginx -t", "Verify nginx container is running.", err)
	}
	if res.ExitCode != 0 {
		detail := strings.TrimSpace(res.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(res.Stdout)
		}
		return core.ExternalError("nginx", fmt.Sprintf("nginx -t validation failed: %s", detail), "Fix syntax errors in conf/nginx/custom.conf.", nil)
	}
	return nil
}

func (m *Manager) reloadNginx(ctx context.Context, cid string) error {
	res, err := m.Docker.Exec(ctx, cid, docker.ExecConfig{
		User: "0:0",
		Cmd:  []string{"nginx", "-s", "reload"},
	})
	if err != nil {
		return core.ExternalError("nginx", "failed to reload nginx", "Check nginx container status.", err)
	}
	if res.ExitCode != 0 {
		return core.ExternalError("nginx", fmt.Sprintf("nginx -s reload failed: %s", strings.TrimSpace(res.Stderr)), "Check nginx error log.", nil)
	}
	return nil
}

func (m *Manager) probeVhost(ctx context.Context, httpPort int, domain string, enabled bool) error {
	wait := m.ProbeWait
	if wait <= 0 {
		wait = 5 * time.Second
	}
	deadline := time.Now().Add(wait)
	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	var lastErr error
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
		if err != nil {
			return err
		}
		req.Host = domain
		resp, err := client.Do(req)
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			// If disabled, expect 503 with "Site Disabled". If enabled, any response OTHER than WooDev's 404 fallback confirms vhost routed!
			if !enabled {
				if resp.StatusCode == http.StatusServiceUnavailable && strings.Contains(string(body), "Site Disabled") {
					return nil
				}
				lastErr = fmt.Errorf("expected disabled 503 page, got HTTP %d", resp.StatusCode)
			} else {
				if !strings.Contains(string(body), "WooDev: no site configured for this host") {
					return nil
				}
				lastErr = fmt.Errorf("request still hit default 404 fallback server")
			}
		} else {
			lastErr = err
		}

		if time.Now().After(deadline) {
			return core.ExternalError("nginx", fmt.Sprintf("HTTP probe failed for %s on port %d: %v", domain, httpPort, lastErr), "Check nginx container logs and port publishing.", lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

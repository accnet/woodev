package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
)

// PoolManager executes the safe PHP-FPM pool apply/remove pipeline with atomic swap, php-fpm -t validation,
// USR2 Engine API reload, socket probe, and automatic rollback (RT-03, SPK-02).
type PoolManager struct {
	Paths   core.Paths
	Project string
	Docker  docker.Engine

	mu        sync.Mutex
	rtLocks   map[string]*sync.Mutex
	ProbeWait time.Duration
}

// NewPoolManager creates a PoolManager scoped to a workspace and compose project.
func NewPoolManager(paths core.Paths, project string, eng docker.Engine) *PoolManager {
	if strings.TrimSpace(project) == "" {
		project = "woodev"
	}
	return &PoolManager{
		Paths:     paths,
		Project:   project,
		Docker:    eng,
		rtLocks:   make(map[string]*sync.Mutex),
		ProbeWait: 6 * time.Second,
	}
}

func (m *PoolManager) lockRuntime(runtimeID string) func() {
	m.mu.Lock()
	l, ok := m.rtLocks[runtimeID]
	if !ok {
		l = &sync.Mutex{}
		m.rtLocks[runtimeID] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// ApplyPool renders and applies a site's FPM pool cleanly, rolling back the previous file if validation or probe fails.
func (m *PoolManager) ApplyPool(ctx context.Context, spec PoolSpec) error {
	poolBytes, err := RenderPool(spec)
	if err != nil {
		return err
	}
	return m.applyPoolBytes(ctx, spec.RuntimeID, spec.Slug, spec.UID, poolBytes)
}

func (m *PoolManager) applyPoolBytes(ctx context.Context, runtimeID, slug string, uid int, poolBytes []byte) error {
	unlock := m.lockRuntime(runtimeID)
	defer unlock()

	poolsDir := filepath.Join(m.Paths.PHPDir(), runtimeID, "pools")
	confDir := filepath.Join(m.Paths.PHPDir(), runtimeID, "conf")
	if err := os.MkdirAll(poolsDir, 0o750); err != nil {
		return core.ExternalError("fs", "cannot create FPM pools dir", "", err)
	}
	if err := os.MkdirAll(confDir, 0o750); err != nil {
		return core.ExternalError("fs", "cannot create PHP conf dir", "", err)
	}

	cid, err := m.findRunningContainer(ctx, runtimeID)
	if err != nil {
		return err
	}

	// 1. Sync user in generated/php/<rt>/conf/users AND inside running container (idempotent, no restart).
	if uid >= 20001 {
		if err := m.syncSiteUser(ctx, confDir, cid, slug, uid); err != nil {
			return err
		}
	}

	// 2. Snapshot previous pool config (if any) for automatic rollback.
	poolPath := filepath.Join(poolsDir, slug+".conf")
	prevBytes, prevErr := os.ReadFile(poolPath)
	hadPrev := prevErr == nil

	rollback := func() {
		if hadPrev {
			_ = fsutil.AtomicWrite(poolPath, prevBytes, 0o644)
		} else {
			_ = os.Remove(poolPath)
		}
	}

	// 3. Atomically write candidate pool config into mounted pools directory.
	if err := fsutil.AtomicWrite(poolPath, poolBytes, 0o644); err != nil {
		return core.ExternalError("fs", "cannot write FPM pool config", "", err)
	}

	// 4. Validate entire FPM config tree via `php-fpm -t` inside container.
	if err := m.validateFPMConfig(ctx, cid); err != nil {
		rollback()
		return err
	}

	// 5. Graceful reload via Docker Engine API SIGUSR2 (SPK-02: never exec `kill`).
	if err := m.Docker.KillContainer(ctx, cid, "USR2"); err != nil {
		rollback()
		return core.ExternalError("docker", fmt.Sprintf("USR2 reload failed on %s", runtimeID), "Verify PHP runtime container is running.", err)
	}

	// 6. Probe pool Unix socket readiness inside container; rollback + reload if socket never appears.
	sockPath := SocketPath(runtimeID, slug)
	if err := m.waitForSocket(ctx, cid, sockPath); err != nil {
		rollback()
		_ = m.Docker.KillContainer(ctx, cid, "USR2")
		return err
	}
	return nil
}

// RemovePool safely removes a site's FPM pool, validates config, and reloads PHP-FPM with rollback on error (RT-03).
func (m *PoolManager) RemovePool(ctx context.Context, runtimeID, slug string) error {
	unlock := m.lockRuntime(runtimeID)
	defer unlock()

	poolsDir := filepath.Join(m.Paths.PHPDir(), runtimeID, "pools")
	poolPath := filepath.Join(poolsDir, slug+".conf")

	prevBytes, err := os.ReadFile(poolPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil // idempotent
	}
	if err != nil {
		return core.ExternalError("fs", "cannot read pool config before removal", "", err)
	}

	if err := os.Remove(poolPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return core.ExternalError("fs", "cannot remove FPM pool config", "", err)
	}

	cid, err := m.findRunningContainer(ctx, runtimeID)
	if err != nil {
		// Runtime container isn't running — file is already removed, next startup will not load it.
		return nil
	}

	if err := m.validateFPMConfig(ctx, cid); err != nil {
		_ = fsutil.AtomicWrite(poolPath, prevBytes, 0o644)
		return err
	}
	if err := m.Docker.KillContainer(ctx, cid, "USR2"); err != nil {
		_ = fsutil.AtomicWrite(poolPath, prevBytes, 0o644)
		return core.ExternalError("docker", fmt.Sprintf("USR2 reload after pool removal failed on %s", runtimeID), "", err)
	}
	return nil
}

// PoolExists reports whether a site's pool config file is present on the given runtime.
func (m *PoolManager) PoolExists(runtimeID, slug string) bool {
	_, err := os.Stat(filepath.Join(m.Paths.PHPDir(), runtimeID, "pools", slug+".conf"))
	return err == nil
}

func (m *PoolManager) findRunningContainer(ctx context.Context, runtimeID string) (string, error) {
	list, err := m.Docker.ListContainers(ctx, m.Project)
	if err != nil {
		return "", err
	}
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == runtimeID {
			if c.State != "running" {
				return "", core.PreconditionError(
					fmt.Sprintf("PHP runtime container %q is not running (state=%s)", runtimeID, c.State),
					"Start the shared stack or PHP runtime first.",
					nil,
				)
			}
			return c.ID, nil
		}
	}
	return "", core.PreconditionError(
		fmt.Sprintf("PHP runtime container %q not found in project %q", runtimeID, m.Project),
		"Ensure the shared stack is started.",
		nil,
	)
}

func (m *PoolManager) validateFPMConfig(ctx context.Context, cid string) error {
	res, err := m.Docker.Exec(ctx, cid, docker.ExecConfig{
		User: "0:0",
		Cmd:  []string{"php-fpm", "-t"},
	})
	if err != nil {
		return core.ExternalError("php-fpm", "failed to execute php-fpm -t", "Verify PHP container is running.", err)
	}
	if res.ExitCode != 0 {
		detail := strings.TrimSpace(res.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(res.Stdout)
		}
		return core.ExternalError("php-fpm", fmt.Sprintf("php-fpm -t validation failed: %s", detail), "Check site custom.ini or FPM pool settings.", nil)
	}
	return nil
}

func (m *PoolManager) waitForSocket(ctx context.Context, cid, sockPath string) error {
	wait := m.ProbeWait
	if wait <= 0 {
		wait = 6 * time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		res, err := m.Docker.Exec(ctx, cid, docker.ExecConfig{
			User: "0:0",
			Cmd:  []string{"test", "-S", sockPath},
		})
		if err == nil && res.ExitCode == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return core.ExternalError("php-fpm", fmt.Sprintf("FPM pool socket %s did not appear after USR2 reload", sockPath), "Inspect PHP-FPM container logs.", nil)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (m *PoolManager) syncSiteUser(ctx context.Context, confDir, cid, slug string, uid int) error {
	uname := "site_" + strings.ReplaceAll(slug, "-", "_")
	uidStr := strconv.Itoa(uid)

	// Update persisted users file in confDir (mounted as /etc/woodev-php/users for future container restarts).
	usersPath := filepath.Join(confDir, "users")
	entries := make(map[string]string)
	if raw, err := os.ReadFile(usersPath); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				entries[parts[0]] = parts[1]
			}
		}
	}
	entries[uname] = uidStr
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&sb, "%s:%s\n", k, entries[k])
	}
	if err := fsutil.AtomicWrite(usersPath, []byte(sb.String()), 0o644); err != nil {
		return core.ExternalError("fs", "cannot update PHP runtime users file", "", err)
	}

	// Live-sync user into running container (idempotent, ignores if UID already exists).
	_, _ = m.Docker.Exec(ctx, cid, docker.ExecConfig{
		User: "0:0",
		Cmd:  []string{"groupadd", "-g", uidStr, uname},
	})
	_, _ = m.Docker.Exec(ctx, cid, docker.ExecConfig{
		User: "0:0",
		Cmd:  []string{"useradd", "-M", "-N", "-u", uidStr, "-g", uidStr, "-s", "/bin/bash", "-d", "/srv/sites", uname},
	})
	return nil
}

package stack

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/platform"
)

// JobSubmitter is the subset of *jobs.Engine used by stack.Manager.
type JobSubmitter interface {
	Submit(ctx context.Context, spec jobs.Spec) (jobs.JobID, error)
}

// Manager orchestrates shared LEMP stack and service lifecycle operations via the Job Engine (STK-02).
type Manager struct {
	Paths         core.Paths
	Docker        docker.Engine
	Compose       docker.ComposeRunner
	Jobs          JobSubmitter
	Watcher       *Watcher
	Logger        *slog.Logger
	HealthTimeout         time.Duration
	PreStartCheck         func(ctx context.Context, spec Spec) error
	OnDesiredStateChanged func(ctx context.Context, service, state string)
}

// NewManager constructs a stack lifecycle manager.
func NewManager(paths core.Paths, eng docker.Engine, comp docker.ComposeRunner, jobEng JobSubmitter, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		Paths:         paths,
		Docker:        eng,
		Compose:       comp,
		Jobs:          jobEng,
		Logger:        logger,
		HealthTimeout: 90 * time.Second,
	}
}

// ApplyCompose renders compose.yaml to a staging file, validates it with `docker compose config --quiet`,
// and atomically swaps it into generated/compose/compose.yaml. Returns the rendered SHA-256 hash.
func (m *Manager) ApplyCompose(ctx context.Context, raw Spec) (string, error) {
	spec := raw.WithDefaults()
	yamlBytes, hash, err := Render(spec)
	if err != nil {
		return "", err
	}

	composeDir := m.Paths.ComposeDir()
	if err := os.MkdirAll(composeDir, 0o750); err != nil {
		return "", core.ExternalError("fs", "cannot create compose directory", "Check workspace permissions.", err)
	}

	stagePath := filepath.Join(composeDir, fmt.Sprintf(".compose.staging.%d.yaml", time.Now().UnixNano()))
	if err := os.WriteFile(stagePath, yamlBytes, 0o600); err != nil {
		return "", core.ExternalError("fs", "cannot write staged compose file", "Check disk space and permissions.", err)
	}
	defer func() { _ = os.Remove(stagePath) }()

	if err := m.Compose.Config(ctx, spec.ProjectName, stagePath); err != nil {
		return "", err
	}

	if err := fsutil.AtomicWrite(m.Paths.ComposeFile(), yamlBytes, 0o640); err != nil {
		return "", core.ExternalError("fs", "cannot atomically write compose.yaml", "Check workspace permissions.", err)
	}
	return hash, nil
}

// StartStack submits a persisted `stack.start` job (idempotent; waits for all services healthy).
func (m *Manager) StartStack(ctx context.Context, raw Spec, actor string) (jobs.JobID, error) {
	spec := raw.WithDefaults()
	if err := spec.Validate(); err != nil {
		return "", err
	}
	return m.Jobs.Submit(ctx, jobs.Spec{
		Type:       "stack.start",
		TargetType: "stack",
		TargetID:   spec.ProjectName,
		Actor:      actorOrDaemon(actor),
		Locks:      []jobs.LockRequest{{Key: "stack", Mode: jobs.LockWrite}},
		Steps: []jobs.Step{
			{
				Name:      "Render & validate compose.yaml",
				Weight:    20,
				Resumable: true,
				Timeout:   30 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if m.PreStartCheck != nil {
						if err := m.PreStartCheck(ctx, spec); err != nil {
							sc.Logf("Pre-start check failed: %v", err)
							return err
						}
					} else if err := m.defaultPreStartPortCheck(ctx, spec); err != nil {
						sc.Logf("Port conflict check failed: %v", err)
						return err
					}
					hash, err := m.ApplyCompose(ctx, spec)
					if err != nil {
						sc.Logf("Compose validation failed: %v", err)
						return err
					}
					sc.Logf("Rendered compose.yaml cleanly (sha256=%s)", hash[:12])
					return nil
				},
			},
			{
				Name:      "Start shared stack containers",
				Weight:    60,
				Resumable: true,
				Timeout:   5 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					sc.Logf("Running docker compose up -d --wait (project=%s)...", spec.ProjectName)
					if err := m.Compose.Up(ctx, spec.ProjectName, m.Paths.ComposeFile(), true); err != nil {
						tail := m.collectFailureLogs(ctx, spec.ProjectName, "")
						if tail != "" {
							sc.Logf("Last container logs:\n%s", tail)
							return core.ExternalError("docker-compose", err.Error()+"\nLast container logs:\n"+tail, "Inspect service configuration and logs.", err)
						}
						sc.Logf("Compose up failed: %v", err)
						return err
					}
					sc.Logf("Shared stack containers are up.")
					return nil
				},
			},
			{
				Name:      "Verify service healthchecks",
				Weight:    20,
				Resumable: true,
				Timeout:   m.healthTimeout(),
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := m.waitHealthy(ctx, spec.ProjectName, ""); err != nil {
						tail := m.collectFailureLogs(ctx, spec.ProjectName, "")
						if tail != "" {
							sc.Logf("Unhealthy container logs:\n%s", tail)
							return core.ExternalError("docker", err.Error()+"\nLast container logs:\n"+tail, "Inspect container logs to diagnose healthcheck failure.", err)
						}
						return err
					}
					sc.Logf("All managed stack services are healthy.")
					if m.Watcher != nil {
						m.Watcher.ConfigureFromSpec(spec, "running")
						m.Watcher.SetAllDesired("running")
						m.Watcher.Refresh(ctx)
					}
					if m.OnDesiredStateChanged != nil {
						m.OnDesiredStateChanged(ctx, "", "running")
					}
					return nil
				},
			},
		},
	})
}

// StopStack submits a `stack.stop` job that stops containers without deleting any volumes.
func (m *Manager) StopStack(ctx context.Context, project, actor string) (jobs.JobID, error) {
	if strings.TrimSpace(project) == "" {
		project = DefaultProjectName
	}
	return m.Jobs.Submit(ctx, jobs.Spec{
		Type:       "stack.stop",
		TargetType: "stack",
		TargetID:   project,
		Actor:      actorOrDaemon(actor),
		Locks:      []jobs.LockRequest{{Key: "stack", Mode: jobs.LockWrite}},
		Steps: []jobs.Step{
			{
				Name:      "Stop shared stack containers (volumes preserved)",
				Weight:    100,
				Resumable: true,
				Timeout:   2 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					sc.Logf("Stopping compose project %s (preserving volumes)...", project)
					if m.Watcher != nil {
						m.Watcher.SetAllDesired("stopped")
					}
					if err := m.Compose.Stop(ctx, project, m.Paths.ComposeFile()); err != nil {
						return err
					}
					if m.Watcher != nil {
						m.Watcher.Refresh(ctx)
					}
					if m.OnDesiredStateChanged != nil {
						m.OnDesiredStateChanged(ctx, "", "stopped")
					}
					sc.Logf("All containers stopped cleanly.")
					return nil
				},
			},
		},
	})
}

// RestartStack submits a `stack.restart` job and waits for services to become healthy.
func (m *Manager) RestartStack(ctx context.Context, project, actor string) (jobs.JobID, error) {
	if strings.TrimSpace(project) == "" {
		project = DefaultProjectName
	}
	return m.Jobs.Submit(ctx, jobs.Spec{
		Type:       "stack.restart",
		TargetType: "stack",
		TargetID:   project,
		Actor:      actorOrDaemon(actor),
		Locks:      []jobs.LockRequest{{Key: "stack", Mode: jobs.LockWrite}},
		Steps: []jobs.Step{
			{
				Name:      "Restart shared stack containers",
				Weight:    70,
				Resumable: true,
				Timeout:   2 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					sc.Logf("Restarting compose project %s...", project)
					return m.Compose.Restart(ctx, project, m.Paths.ComposeFile())
				},
			},
			{
				Name:      "Verify service healthchecks",
				Weight:    30,
				Resumable: true,
				Timeout:   m.healthTimeout(),
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := m.waitHealthy(ctx, project, ""); err != nil {
						tail := m.collectFailureLogs(ctx, project, "")
						if tail != "" {
							sc.Logf("Unhealthy container logs:\n%s", tail)
						}
						return err
					}
					sc.Logf("All services healthy after restart.")
					if m.Watcher != nil {
						m.Watcher.SetAllDesired("running")
						m.Watcher.Refresh(ctx)
					}
					if m.OnDesiredStateChanged != nil {
						m.OnDesiredStateChanged(ctx, "", "running")
					}
					return nil
				},
			},
		},
	})
}

// StartService submits `service.start` for a single compose service without recreating unrelated services.
func (m *Manager) StartService(ctx context.Context, project, service, actor string) (jobs.JobID, error) {
	if err := validateServiceName(service); err != nil {
		return "", err
	}
	if strings.TrimSpace(project) == "" {
		project = DefaultProjectName
	}
	return m.Jobs.Submit(ctx, jobs.Spec{
		Type:       "service.start",
		TargetType: "service",
		TargetID:   service,
		Actor:      actorOrDaemon(actor),
		Locks:      serviceLocks(service),
		Steps: []jobs.Step{
			{
				Name:      fmt.Sprintf("Start service %s", service),
				Weight:    70,
				Resumable: true,
				Timeout:   3 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					sc.Logf("Starting service %s...", service)
					if err := m.Compose.Up(ctx, project, m.Paths.ComposeFile(), true, service); err != nil {
						tail := m.collectFailureLogs(ctx, project, service)
						if tail != "" {
							sc.Logf("Last logs for %s:\n%s", service, tail)
							return core.ExternalError("docker-compose", err.Error()+"\nLast logs:\n"+tail, "Check service logs.", err)
						}
						return err
					}
					return nil
				},
			},
			{
				Name:      fmt.Sprintf("Verify %s health", service),
				Weight:    30,
				Resumable: true,
				Timeout:   m.healthTimeout(),
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := m.waitHealthy(ctx, project, service); err != nil {
						tail := m.collectFailureLogs(ctx, project, service)
						if tail != "" {
							sc.Logf("Last logs for %s:\n%s", service, tail)
						}
						return err
					}
					sc.Logf("Service %s is healthy.", service)
					if m.Watcher != nil {
						m.Watcher.SetServiceDesired(service, "running")
						m.Watcher.Refresh(ctx)
					}
					if m.OnDesiredStateChanged != nil {
						m.OnDesiredStateChanged(ctx, service, "running")
					}
					return nil
				},
			},
		},
	})
}

// StopService submits `service.stop` for a single compose service (volumes preserved).
func (m *Manager) StopService(ctx context.Context, project, service, actor string) (jobs.JobID, error) {
	if err := validateServiceName(service); err != nil {
		return "", err
	}
	if strings.TrimSpace(project) == "" {
		project = DefaultProjectName
	}
	return m.Jobs.Submit(ctx, jobs.Spec{
		Type:       "service.stop",
		TargetType: "service",
		TargetID:   service,
		Actor:      actorOrDaemon(actor),
		Locks:      serviceLocks(service),
		Steps: []jobs.Step{
			{
				Name:      fmt.Sprintf("Stop service %s", service),
				Weight:    100,
				Resumable: true,
				Timeout:   2 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					sc.Logf("Stopping service %s...", service)
					if m.Watcher != nil {
						m.Watcher.SetServiceDesired(service, "stopped")
					}
					err := m.Compose.Stop(ctx, project, m.Paths.ComposeFile(), service)
					if m.Watcher != nil {
						m.Watcher.Refresh(ctx)
					}
					if err == nil && m.OnDesiredStateChanged != nil {
						m.OnDesiredStateChanged(ctx, service, "stopped")
					}
					return err
				},
			},
		},
	})
}

// RestartService submits `service.restart` for a single compose service without recreating other services.
func (m *Manager) RestartService(ctx context.Context, project, service, actor string) (jobs.JobID, error) {
	if err := validateServiceName(service); err != nil {
		return "", err
	}
	if strings.TrimSpace(project) == "" {
		project = DefaultProjectName
	}
	return m.Jobs.Submit(ctx, jobs.Spec{
		Type:       "service.restart",
		TargetType: "service",
		TargetID:   service,
		Actor:      actorOrDaemon(actor),
		Locks:      serviceLocks(service),
		Steps: []jobs.Step{
			{
				Name:      fmt.Sprintf("Restart service %s", service),
				Weight:    70,
				Resumable: true,
				Timeout:   2 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					sc.Logf("Restarting service %s...", service)
					return m.Compose.Restart(ctx, project, m.Paths.ComposeFile(), service)
				},
			},
			{
				Name:      fmt.Sprintf("Verify %s health", service),
				Weight:    30,
				Resumable: true,
				Timeout:   m.healthTimeout(),
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := m.waitHealthy(ctx, project, service); err != nil {
						tail := m.collectFailureLogs(ctx, project, service)
						if tail != "" {
							sc.Logf("Last logs for %s:\n%s", service, tail)
						}
						return err
					}
					sc.Logf("Service %s is healthy after restart.", service)
					if m.Watcher != nil {
						m.Watcher.SetServiceDesired(service, "running")
						m.Watcher.Refresh(ctx)
					}
					if m.OnDesiredStateChanged != nil {
						m.OnDesiredStateChanged(ctx, service, "running")
					}
					return nil
				},
			},
		},
	})
}

func (m *Manager) waitHealthy(ctx context.Context, project, serviceFilter string) error {
	deadline := time.Now().Add(m.healthTimeout())
	for {
		list, err := m.Docker.ListContainers(ctx, project)
		if err != nil {
			return err
		}
		matched := 0
		pending := make([]string, 0)
		for _, c := range list {
			svc := c.Labels[docker.ServiceLabelKey]
			if serviceFilter != "" && svc != serviceFilter {
				continue
			}
			matched++
			det, err := m.Docker.InspectContainer(ctx, c.ID)
			if err != nil {
				pending = append(pending, fmt.Sprintf("%s(inspect err)", svc))
				continue
			}
			if !det.Running {
				pending = append(pending, fmt.Sprintf("%s(%s)", svc, det.Status))
				continue
			}
			if det.Health != "" && det.Health != "healthy" {
				pending = append(pending, fmt.Sprintf("%s(%s)", svc, det.Health))
			}
		}

		if matched > 0 && len(pending) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			if matched == 0 {
				return core.ExternalError("docker", fmt.Sprintf("no managed containers found for project %q service %q", project, serviceFilter), "Check compose up output.", nil)
			}
			return core.ExternalError("docker", fmt.Sprintf("timed out waiting for healthy containers: %s", strings.Join(pending, ", ")), "Check container logs.", nil)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (m *Manager) collectFailureLogs(ctx context.Context, project, serviceFilter string) string {
	if m.Docker == nil {
		return ""
	}
	logCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := m.Docker.ListContainers(logCtx, project)
	if err != nil {
		return ""
	}
	var sb strings.Builder
	for _, c := range list {
		svc := c.Labels[docker.ServiceLabelKey]
		if serviceFilter != "" && svc != serviceFilter {
			continue
		}
		det, err := m.Docker.InspectContainer(logCtx, c.ID)
		if err == nil && det.Running && (det.Health == "" || det.Health == "healthy") && serviceFilter == "" {
			continue
		}
		rc, err := m.Docker.StreamLogs(logCtx, c.ID, docker.LogOptions{Tail: "25"})
		if err != nil {
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(rc, 8192))
		_ = rc.Close()
		txt := strings.TrimSpace(string(raw))
		if txt != "" {
			fmt.Fprintf(&sb, "--- %s (%s) ---\n%s\n", svc, c.State, txt)
		}
	}
	return strings.TrimSpace(sb.String())
}

func (m *Manager) defaultPreStartPortCheck(ctx context.Context, spec Spec) error {
	runningSvc := make(map[string]bool)
	if m.Docker != nil {
		if list, err := m.Docker.ListContainers(ctx, spec.ProjectName); err == nil {
			for _, c := range list {
				if c.State == "running" {
					runningSvc[c.Labels[docker.ServiceLabelKey]] = true
				}
			}
		}
	}
	req := make(map[string]int)
	if !runningSvc["nginx"] {
		req["nginx/http"] = spec.HTTPPort
		req["nginx/https"] = spec.HTTPSPort
	}
	if !runningSvc["mailpit"] {
		req["mailpit"] = spec.MailpitPort
	}
	if spec.AdminerEnabled && !runningSvc["adminer"] {
		req["adminer"] = spec.AdminerPort
	}
	if spec.PublishMariaDBPort > 0 && !runningSvc["mariadb"] {
		req["mariadb"] = spec.PublishMariaDBPort
	}
	if spec.PublishRedisPort > 0 && !runningSvc["redis"] {
		req["redis"] = spec.PublishRedisPort
	}
	if len(req) == 0 {
		return nil
	}
	return platform.CheckPortsBeforeStart(ctx, req, nil)
}

func (m *Manager) healthTimeout() time.Duration {
	if m.HealthTimeout > 0 {
		return m.HealthTimeout
	}
	return 90 * time.Second
}

func validateServiceName(service string) error {
	if !serviceNameRe.MatchString(service) {
		return core.ValidationError("service", fmt.Sprintf("invalid service name %q", service), "Specify a valid compose service name.", nil)
	}
	return nil
}

// serviceLocks follows canonical lock ordering: stack -> runtime:<id> (FND-07).
func serviceLocks(service string) []jobs.LockRequest {
	if strings.HasPrefix(service, "php-") {
		return []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "runtime:" + service, Mode: jobs.LockWrite},
		}
	}
	return []jobs.LockRequest{
		{Key: "stack", Mode: jobs.LockWrite},
	}
}

func actorOrDaemon(actor string) string {
	if strings.TrimSpace(actor) == "" {
		return "daemon"
	}
	return actor
}

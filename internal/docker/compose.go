package docker

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/execx"
)

// CLIComposeRunner invokes `docker compose` with discrete arguments (no shell interpolation).
type CLIComposeRunner struct {
	Binary string // default "docker"
}

// NewComposeRunner returns a ComposeRunner backed by `docker compose`.
func NewComposeRunner() *CLIComposeRunner {
	return &CLIComposeRunner{Binary: "docker"}
}

func (r *CLIComposeRunner) bin() string {
	if r.Binary != "" {
		return r.Binary
	}
	return "docker"
}

func (r *CLIComposeRunner) Version(ctx context.Context) (string, error) {
	res, err := execx.Run(ctx, execx.Options{Timeout: 10 * time.Second}, r.bin(), "compose", "version", "--format", "json")
	if err != nil {
		return "", core.ExternalError("docker-compose", "failed to query docker compose version", "Ensure Docker Compose v2+ plugin is installed.", err)
	}
	var parsed struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &parsed); err != nil || parsed.Version == "" {
		return strings.TrimSpace(res.Stdout), nil
	}
	return parsed.Version, nil
}

func (r *CLIComposeRunner) Config(ctx context.Context, project, composeFile string) error {
	res, err := execx.Run(ctx, execx.Options{Timeout: 30 * time.Second}, r.bin(), "compose", "-p", project, "-f", composeFile, "config", "--quiet")
	if err != nil {
		return core.ExternalError("docker-compose", "compose config validation failed: "+strings.TrimSpace(res.Stderr), "Inspect generated compose.yaml.", err)
	}
	return nil
}

func (r *CLIComposeRunner) Up(ctx context.Context, project, composeFile string, wait bool, services ...string) error {
	args := []string{"compose", "-p", project, "-f", composeFile, "up", "-d", "--remove-orphans"}
	if wait {
		args = append(args, "--wait")
	}
	args = append(args, services...)
	res, err := execx.Run(ctx, execx.Options{Timeout: 5 * time.Minute}, r.bin(), args...)
	if err != nil {
		return core.ExternalError("docker-compose", "docker compose up failed: "+strings.TrimSpace(res.Stderr), "Check container logs and port availability.", err)
	}
	return nil
}

func (r *CLIComposeRunner) Down(ctx context.Context, project, composeFile string, removeVolumes bool) error {
	args := []string{"compose", "-p", project, "-f", composeFile, "down", "--remove-orphans"}
	if removeVolumes {
		args = append(args, "-v")
	}
	res, err := execx.Run(ctx, execx.Options{Timeout: 2 * time.Minute}, r.bin(), args...)
	if err != nil {
		return core.ExternalError("docker-compose", "docker compose down failed: "+strings.TrimSpace(res.Stderr), "Verify Docker daemon is running.", err)
	}
	return nil
}

func (r *CLIComposeRunner) Stop(ctx context.Context, project, composeFile string, services ...string) error {
	args := []string{"compose", "-p", project, "-f", composeFile, "stop"}
	args = append(args, services...)
	res, err := execx.Run(ctx, execx.Options{Timeout: 2 * time.Minute}, r.bin(), args...)
	if err != nil {
		return core.ExternalError("docker-compose", "docker compose stop failed: "+strings.TrimSpace(res.Stderr), "Verify Docker daemon is running.", err)
	}
	return nil
}

func (r *CLIComposeRunner) Restart(ctx context.Context, project, composeFile string, services ...string) error {
	args := []string{"compose", "-p", project, "-f", composeFile, "restart"}
	args = append(args, services...)
	res, err := execx.Run(ctx, execx.Options{Timeout: 2 * time.Minute}, r.bin(), args...)
	if err != nil {
		return core.ExternalError("docker-compose", "docker compose restart failed: "+strings.TrimSpace(res.Stderr), "Check service health logs.", err)
	}
	return nil
}

func (r *CLIComposeRunner) Ps(ctx context.Context, project, composeFile string) ([]ComposeServiceStatus, error) {
	res, err := execx.Run(ctx, execx.Options{Timeout: 15 * time.Second}, r.bin(), "compose", "-p", project, "-f", composeFile, "ps", "-a", "--format", "json")
	if err != nil {
		return nil, core.ExternalError("docker-compose", "docker compose ps failed: "+strings.TrimSpace(res.Stderr), "Verify Docker daemon is running.", err)
	}
	trimmed := strings.TrimSpace(res.Stdout)
	if trimmed == "" {
		return nil, nil
	}
	// Compose v2/v5 may output either a JSON array or NDJSON (one object per line).
	if strings.HasPrefix(trimmed, "[") {
		var list []ComposeServiceStatus
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			return nil, core.ExternalError("docker-compose", "failed to parse compose ps JSON", "Check Compose CLI version.", err)
		}
		return list, nil
	}
	var out []ComposeServiceStatus
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var item ComposeServiceStatus
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			return nil, core.ExternalError("docker-compose", "failed to parse compose ps NDJSON", "Check Compose CLI version.", err)
		}
		out = append(out, item)
	}
	return out, nil
}

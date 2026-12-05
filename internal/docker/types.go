package docker

import (
	"context"
	"io"
	"net"
	"time"
)

const (
	ManagedLabelKey   = "dev.woodev.managed"
	ManagedLabelValue = "true"
	ProjectLabelKey   = "com.docker.compose.project"
	ServiceLabelKey   = "com.docker.compose.service"
	ComponentLabelKey = "dev.woodev.component"
)

// VersionInfo holds Docker Engine version metadata.
type VersionInfo struct {
	Version    string `json:"Version"`
	APIVersion string `json:"ApiVersion"`
	OS         string `json:"Os"`
	Arch       string `json:"Arch"`
}

// ContainerSummary represents a managed Docker container from ListContainers.
type ContainerSummary struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Labels  map[string]string `json:"Labels"`
	Created int64             `json:"Created"`
}

// ContainerDetail represents detailed inspect state for a container.
type ContainerDetail struct {
	ID      string
	Name    string
	Image   string
	Running bool
	Status  string
	Health  string
	PID     int
	Started string
	Labels  map[string]string
}

// ContainerEvent represents a Docker Engine lifecycle event for a managed container.
type ContainerEvent struct {
	Action      string
	ContainerID string
	Service     string
	Project     string
	Time        time.Time
}

// ContainerStats represents point-in-time CPU/RAM usage.
type ContainerStats struct {
	CPUPercent float64
	MemUsage   uint64
	MemLimit   uint64
}

// VolumeInfo represents a managed Docker volume.
type VolumeInfo struct {
	Name       string            `json:"Name"`
	Driver     string            `json:"Driver"`
	Mountpoint string            `json:"Mountpoint"`
	Labels     map[string]string `json:"Labels"`
}

// LogOptions configures container log streaming.
type LogOptions struct {
	Follow     bool
	Tail       string
	Since      string
	Timestamps bool
}

// ExecConfig describes a command executed inside a container (no shell interpolation).
type ExecConfig struct {
	Cmd        []string
	User       string // e.g. "20001:20001"
	WorkingDir string
	Env        []string
	Stdin      io.Reader
	TTY        bool
}

// ExecResult holds non-TTY exec output and exit code.
type ExecResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// ExecSession represents an attached interactive TTY exec stream.
type ExecSession struct {
	ExecID string
	Conn   net.Conn
	Reader io.Reader
}

// ExecState describes the status of a Docker exec instance.
type ExecState struct {
	Running  bool `json:"Running"`
	ExitCode int  `json:"ExitCode"`
	Pid      int  `json:"Pid"`
}

// Engine defines all Docker Engine operations allowed in WooDev (no global prune).
type Engine interface {
	Ping(ctx context.Context) error
	Version(ctx context.Context) (VersionInfo, error)
	ListContainers(ctx context.Context, project string) ([]ContainerSummary, error)
	InspectContainer(ctx context.Context, id string) (ContainerDetail, error)
	KillContainer(ctx context.Context, id, signal string) error
	StreamEvents(ctx context.Context, project string) (<-chan ContainerEvent, <-chan error)
	StreamLogs(ctx context.Context, id string, opts LogOptions) (io.ReadCloser, error)
	ContainerStats(ctx context.Context, id string) (ContainerStats, error)
	Exec(ctx context.Context, containerID string, cfg ExecConfig) (ExecResult, error)
	ExecAttachTTY(ctx context.Context, containerID string, cfg ExecConfig) (*ExecSession, error)
	ExecResize(ctx context.Context, execID string, height, width int) error
	ExecInspect(ctx context.Context, execID string) (ExecState, error)
	BuildImage(ctx context.Context, tarContext io.Reader, tag string, labels map[string]string, onProgress func(line string)) error
	ImageExists(ctx context.Context, ref string) (bool, error)
	NetworkDisconnect(ctx context.Context, networkName, containerID string) error
	NetworkConnect(ctx context.Context, networkName, containerID string, aliases []string) error
	ListVolumes(ctx context.Context, project string) ([]VolumeInfo, error)
}

// ComposeServiceStatus is a parsed service row from `docker compose ps --format json`.
type ComposeServiceStatus struct {
	ID      string `json:"ID"`
	Name    string `json:"Name"`
	Service string `json:"Service"`
	State   string `json:"State"`
	Health  string `json:"Health"`
	Status  string `json:"Status"`
}

// ComposeRunner executes declarative Docker Compose CLI commands with discrete arguments.
type ComposeRunner interface {
	Version(ctx context.Context) (string, error)
	Config(ctx context.Context, project, composeFile string) error
	Up(ctx context.Context, project, composeFile string, wait bool, services ...string) error
	Down(ctx context.Context, project, composeFile string, removeVolumes bool) error
	Stop(ctx context.Context, project, composeFile string, services ...string) error
	Restart(ctx context.Context, project, composeFile string, services ...string) error
	Ps(ctx context.Context, project, composeFile string) ([]ComposeServiceStatus, error)
}

package docker

import (
	"context"
	"io"
	"strings"
)

// FakeEngine is an in-memory Engine implementation for unit tests of higher layers.
type FakeEngine struct {
	PingErr    error
	Ver        VersionInfo
	Containers []ContainerSummary
	Details    map[string]ContainerDetail
	Logs       map[string]string
	Images     map[string]bool
	BuildErr   error
	BuildCalls int
	ExecFn     func(ctx context.Context, containerID string, cfg ExecConfig) (ExecResult, error)
	Killed     []string
}

func (f *FakeEngine) Ping(ctx context.Context) error { return f.PingErr }
func (f *FakeEngine) Version(ctx context.Context) (VersionInfo, error) {
	if f.PingErr != nil {
		return VersionInfo{}, f.PingErr
	}
	return f.Ver, nil
}
func (f *FakeEngine) ListContainers(ctx context.Context, project string) ([]ContainerSummary, error) {
	if f.PingErr != nil {
		return nil, f.PingErr
	}
	var out []ContainerSummary
	for _, c := range f.Containers {
		if c.Labels[ManagedLabelKey] != ManagedLabelValue {
			continue
		}
		if project != "" && c.Labels[ProjectLabelKey] != project {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}
func (f *FakeEngine) InspectContainer(ctx context.Context, id string) (ContainerDetail, error) {
	if f.PingErr != nil {
		return ContainerDetail{}, f.PingErr
	}
	if d, ok := f.Details[id]; ok {
		return d, nil
	}
	return ContainerDetail{ID: id, Running: true, Status: "running", Health: "healthy"}, nil
}
func (f *FakeEngine) KillContainer(ctx context.Context, id, signal string) error {
	f.Killed = append(f.Killed, id+":"+signal)
	return f.PingErr
}
func (f *FakeEngine) StreamEvents(ctx context.Context, project string) (<-chan ContainerEvent, <-chan error) {
	ev := make(chan ContainerEvent)
	er := make(chan error)
	go func() { <-ctx.Done(); close(ev); close(er) }()
	return ev, er
}
func (f *FakeEngine) StreamLogs(ctx context.Context, id string, opts LogOptions) (io.ReadCloser, error) {
	if f.PingErr != nil {
		return nil, f.PingErr
	}
	if txt, ok := f.Logs[id]; ok {
		return io.NopCloser(strings.NewReader(txt)), nil
	}
	return io.NopCloser(strings.NewReader("fake log line\n")), nil
}
func (f *FakeEngine) ContainerStats(ctx context.Context, id string) (ContainerStats, error) {
	return ContainerStats{CPUPercent: 1.5, MemUsage: 1024 * 1024, MemLimit: 1024 * 1024 * 1024}, f.PingErr
}
func (f *FakeEngine) Exec(ctx context.Context, containerID string, cfg ExecConfig) (ExecResult, error) {
	if f.ExecFn != nil {
		return f.ExecFn(ctx, containerID, cfg)
	}
	return ExecResult{Stdout: "ok\n", ExitCode: 0}, f.PingErr
}
func (f *FakeEngine) ExecAttachTTY(ctx context.Context, containerID string, cfg ExecConfig) (*ExecSession, error) {
	return nil, f.PingErr
}
func (f *FakeEngine) ExecResize(ctx context.Context, execID string, height, width int) error {
	return f.PingErr
}
func (f *FakeEngine) ExecInspect(ctx context.Context, execID string) (ExecState, error) {
	return ExecState{Running: false, ExitCode: 0}, f.PingErr
}
func (f *FakeEngine) BuildImage(ctx context.Context, tarContext io.Reader, tag string, labels map[string]string, onProgress func(line string)) error {
	f.BuildCalls++
	if onProgress != nil {
		onProgress("Step 1/1 : building " + tag)
	}
	if f.BuildErr != nil {
		return f.BuildErr
	}
	if f.Images == nil {
		f.Images = make(map[string]bool)
	}
	f.Images[tag] = true
	return f.PingErr
}
func (f *FakeEngine) ImageExists(ctx context.Context, ref string) (bool, error) {
	if f.PingErr != nil {
		return false, f.PingErr
	}
	return f.Images[ref], nil
}
func (f *FakeEngine) NetworkDisconnect(ctx context.Context, networkName, containerID string) error {
	return f.PingErr
}
func (f *FakeEngine) NetworkConnect(ctx context.Context, networkName, containerID string, aliases []string) error {
	return f.PingErr
}
func (f *FakeEngine) ListVolumes(ctx context.Context, project string) ([]VolumeInfo, error) {
	return nil, f.PingErr
}

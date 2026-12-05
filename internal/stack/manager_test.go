package stack

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/store"
)

type fakeCompose struct {
	configErr error
	upErr     error
	stopCalls int
	downCalls int
	upCalls   int
	restarts  []string
}

func (f *fakeCompose) Version(context.Context) (string, error) { return "v5.6.0", nil }
func (f *fakeCompose) Config(context.Context, string, string) error {
	return f.configErr
}
func (f *fakeCompose) Up(_ context.Context, _, _ string, _ bool, _ ...string) error {
	f.upCalls++
	return f.upErr
}
func (f *fakeCompose) Down(_ context.Context, _, _ string, _ bool) error {
	f.downCalls++
	return nil
}
func (f *fakeCompose) Stop(_ context.Context, _, _ string, _ ...string) error {
	f.stopCalls++
	return nil
}
func (f *fakeCompose) Restart(_ context.Context, _, _ string, services ...string) error {
	f.restarts = append(f.restarts, strings.Join(services, ","))
	return nil
}
func (f *fakeCompose) Ps(context.Context, string, string) ([]docker.ComposeServiceStatus, error) {
	return nil, nil
}

func newTestStackEnv(t *testing.T) (core.Paths, *store.Store, *jobs.Engine, *docker.FakeEngine, *fakeCompose, *Manager) {
	t.Helper()
	dir := t.TempDir()
	paths := core.Paths{Root: dir}
	st, err := store.Open(context.Background(), paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	bus := events.NewBus(nil, 32)
	eng := jobs.NewEngine(st, bus, nil, 2, jobs.NewLockManager())
	t.Cleanup(eng.Close)

	fe := &docker.FakeEngine{
		Details: make(map[string]docker.ContainerDetail),
		Logs:    make(map[string]string),
	}
	fc := &fakeCompose{}
	mgr := NewManager(paths, fe, fc, eng, nil)
	mgr.HealthTimeout = 600 * time.Millisecond
	return paths, st, eng, fe, fc, mgr
}

func TestStackLifecycleStartStopRestartAndFailureLogs(t *testing.T) {
	paths, _, eng, fe, fc, mgr := newTestStackEnv(t)
	ctx := context.Background()

	nginxLabels := map[string]string{
		docker.ManagedLabelKey: docker.ManagedLabelValue,
		docker.ProjectLabelKey: "woodev",
		docker.ServiceLabelKey: "nginx",
	}
	phpLabels := map[string]string{
		docker.ManagedLabelKey: docker.ManagedLabelValue,
		docker.ProjectLabelKey: "woodev",
		docker.ServiceLabelKey: "php-8.3",
	}
	fe.Containers = []docker.ContainerSummary{
		{ID: "c_nginx", Names: []string{"/woodev-nginx-1"}, State: "running", Labels: nginxLabels},
		{ID: "c_php83", Names: []string{"/woodev-php-8.3-1"}, State: "running", Labels: phpLabels},
	}
	fe.Details["c_nginx"] = docker.ContainerDetail{ID: "c_nginx", Running: true, Status: "running", Health: "healthy", Labels: nginxLabels}
	fe.Details["c_php83"] = docker.ContainerDetail{ID: "c_php83", Running: true, Status: "running", Health: "healthy", Labels: phpLabels}

	// 1. StartStack renders compose.yaml and succeeds
	id1, err := mgr.StartStack(ctx, Spec{WorkspaceDir: paths.Root}, "cli")
	if err != nil {
		t.Fatal(err)
	}
	j1, err := eng.Wait(ctx, id1)
	if err != nil || j1.Status != jobs.StatusSucceeded {
		t.Fatalf("StartStack job = %+v, err = %v", j1, err)
	}

	// 2. StopStack calls Stop (never Down with removeVolumes)
	id2, err := mgr.StopStack(ctx, "woodev", "cli")
	if err != nil {
		t.Fatal(err)
	}
	j2, _ := eng.Wait(ctx, id2)
	if j2.Status != jobs.StatusSucceeded || fc.stopCalls != 1 || fc.downCalls != 0 {
		t.Fatalf("StopStack status=%s stopCalls=%d downCalls=%d", j2.Status, fc.stopCalls, fc.downCalls)
	}

	// 3. RestartService for php-8.3 uses stack:R + runtime:php-8.3:W
	id3, err := mgr.RestartService(ctx, "woodev", "php-8.3", "web")
	if err != nil {
		t.Fatal(err)
	}
	j3, _ := eng.Wait(ctx, id3)
	if j3.Status != jobs.StatusSucceeded {
		t.Fatalf("RestartService php-8.3 failed: %+v", j3)
	}
	if len(j3.Locks) != 2 || j3.Locks[0].Key != "stack" || j3.Locks[0].Mode != jobs.LockRead || j3.Locks[1].Key != "runtime:php-8.3" {
		t.Errorf("unexpected locks for php-8.3 restart: %+v", j3.Locks)
	}

	// 4. Unhealthy container failure captures tail container logs into job step output
	fe.Details["c_php83"] = docker.ContainerDetail{ID: "c_php83", Running: true, Status: "running", Health: "unhealthy", Labels: phpLabels}
	fe.Logs["c_php83"] = "ERROR: php-fpm.conf syntax error on line 42\n"

	id4, err := mgr.StartStack(ctx, Spec{WorkspaceDir: paths.Root}, "cli")
	if err != nil {
		t.Fatal(err)
	}
	j4, _ := eng.Wait(ctx, id4)
	if j4.Status != jobs.StatusFailed {
		t.Fatalf("expected unhealthy stack start to fail, got %s", j4.Status)
	}
	if !strings.Contains(j4.ErrorMessage, "php-fpm.conf syntax error on line 42") {
		t.Errorf("failed job error missing container tail logs: %q", j4.ErrorMessage)
	}

	// 5. Image pull error on Compose Up fails cleanly with ExternalError
	fc.upErr = errors.New("pull access denied for nonexistent/img")
	id5, err := mgr.StartStack(ctx, Spec{WorkspaceDir: paths.Root}, "cli")
	if err != nil {
		t.Fatal(err)
	}
	j5, _ := eng.Wait(ctx, id5)
	if j5.Status != jobs.StatusFailed || !strings.Contains(j5.ErrorMessage, "pull access denied") {
		t.Fatalf("expected pull failure job, got %+v", j5)
	}
}

func TestInvalidServiceNameRejected(t *testing.T) {
	_, _, _, _, _, mgr := newTestStackEnv(t)
	if _, err := mgr.RestartService(context.Background(), "woodev", "../evil", "web"); !errors.Is(err, core.ErrValidation) {
		t.Fatalf("expected ErrValidation, got %v", err)
	}
}

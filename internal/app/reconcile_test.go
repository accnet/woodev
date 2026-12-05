package app

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/settings"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/store"
)

type noopComposeRunner struct{}

func (noopComposeRunner) Version(context.Context) (string, error)                   { return "v5.6.0", nil }
func (noopComposeRunner) Config(context.Context, string, string) error              { return nil }
func (noopComposeRunner) Up(context.Context, string, string, bool, ...string) error { return nil }
func (noopComposeRunner) Down(context.Context, string, string, bool) error          { return nil }
func (noopComposeRunner) Stop(context.Context, string, string, ...string) error     { return nil }
func (noopComposeRunner) Restart(context.Context, string, string, ...string) error  { return nil }
func (noopComposeRunner) Ps(context.Context, string, string) ([]docker.ComposeServiceStatus, error) {
	return nil, nil
}

func TestStartupReconcileDetectsComposeDriftAndHonorsAutoStart(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	autoTrue := true
	if _, err := settings.InitWorkspace(ctx, st, settings.InitOptions{
		WorkspacePath: ws,
		AutoStart:     &autoTrue,
	}); err != nil {
		t.Fatal(err)
	}

	bus := events.NewBus(nil, 32)
	eng := jobs.NewEngine(st, bus, nil, 2, jobs.NewLockManager())
	defer eng.Close()

	fe := &docker.FakeEngine{} // Docker reachable, 0 running containers -> stack is degraded/stopped
	comp := noopComposeRunner{}
	watcher := stack.NewWatcher("woodev", fe, bus, nil)
	mgr := stack.NewManager(paths, fe, comp, eng, nil)
	mgr.Watcher = watcher
	mgr.PreStartCheck = func(context.Context, stack.Spec) error { return nil }

	d := &Daemon{
		cfg:      DaemonConfig{Paths: paths, Port: 7070},
		logger:   nil,
		store:    st,
		settings: settings.NewService(st),
		bus:      bus,
		jobs:     eng,
		docker:   fe,
		compose:  comp,
		stackMgr: mgr,
		watcher:  watcher,
	}
	d.logger = slog.New(slog.DiscardHandler)

	// 1. First reconcile: compose.yaml missing -> detects drift, writes compose.yaml, AND triggers stack.start (AutoStart=true)
	rep1 := d.ReconcileOnStartup(ctx)
	if !rep1.Initialized || !rep1.ComposeDrifted || !rep1.ComposeUpdated {
		t.Fatalf("expected compose drift updated on first reconcile, got %+v", rep1)
	}
	if !rep1.StackStartTriggered || rep1.StackJobID == "" {
		t.Fatalf("expected stack.start triggered when AutoStart=true, got %+v", rep1)
	}
	if _, err := os.Stat(paths.ComposeFile()); err != nil {
		t.Fatalf("compose.yaml missing after reconcile: %v", err)
	}

	// 2. Second reconcile with AutoStart=false and intact compose.yaml -> NO drift, NO stack.start!
	_ = d.settings.SetKey(ctx, "auto_start", "false")
	rep2 := d.ReconcileOnStartup(ctx)
	if rep2.ComposeDrifted || rep2.StackStartTriggered {
		t.Fatalf("expected no drift and no stack start when AutoStart=false, got %+v", rep2)
	}
}

func TestStoppedStackPersistsDesiredStateAcrossRestartWithoutFalseRecoveryAlerts(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	autoFalse := false
	if _, err := settings.InitWorkspace(ctx, st, settings.InitOptions{
		WorkspacePath: ws,
		AutoStart:     &autoFalse,
	}); err != nil {
		t.Fatal(err)
	}

	bus := events.NewBus(nil, 32)
	eng := jobs.NewEngine(st, bus, nil, 2, jobs.NewLockManager())
	defer eng.Close()

	fe := &docker.FakeEngine{} // 0 running containers
	comp := noopComposeRunner{}
	watcher := stack.NewWatcher("woodev", fe, bus, nil)
	mgr := stack.NewManager(paths, fe, comp, eng, nil)
	mgr.Watcher = watcher

	d := &Daemon{
		cfg:      DaemonConfig{Paths: paths, Port: 7070},
		logger:   slog.New(slog.DiscardHandler),
		store:    st,
		settings: settings.NewService(st),
		bus:      bus,
		jobs:     eng,
		docker:   fe,
		compose:  comp,
		stackMgr: mgr,
		watcher:  watcher,
	}
	mgr.OnDesiredStateChanged = d.persistDesiredState

	// User intentionally stops the stack via StopStack.
	stopID, err := mgr.StopStack(ctx, "woodev", "web")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Wait(ctx, stopID); err != nil {
		t.Fatal(err)
	}

	// Simulate daemon restart with a brand-new Watcher hydrated from SQLite.
	watcherAfterRestart := stack.NewWatcher("woodev", fe, bus, nil)
	d.watcher = watcherAfterRestart
	mgr.Watcher = watcherAfterRestart
	d.ReconcileOnStartup(ctx)

	snap := watcherAfterRestart.Snapshot()
	if snap.StackHealth != "stopped" {
		t.Fatalf("expected StackHealth=stopped after intentional stack.stop + restart, got %q", snap.StackHealth)
	}
	alerts := d.DetectServiceRecoveryAlerts(ctx)
	if len(alerts) != 0 {
		t.Fatalf("expected 0 false-alarm recovery alerts when stack is intentionally stopped, got %d: %+v", len(alerts), alerts)
	}
}

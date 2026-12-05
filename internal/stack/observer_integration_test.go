//go:build integration

package stack

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/execx"
)

func TestWatcherDetectsExternalStopWithin3Seconds(t *testing.T) {
	ctx := context.Background()
	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}
	comp := docker.NewComposeRunner()

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	project := "woodev-test-gemini-stk03-" + randSuffix()
	httpPort := allocFreePort(t)

	// Minimal 1-service compose (nginx) for ultra-fast external stop detection test
	if err := os.MkdirAll(paths.ComposeDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.NginxDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.NginxDir(), "default.conf"),
		[]byte(fmt.Sprintf("server {\n  listen %d default_server;\n  location / { return 200 'ok'; }\n}\n", httpPort)), 0o644); err != nil {
		t.Fatal(err)
	}
	composeYAML := fmt.Sprintf(`name: %q
services:
  nginx:
    image: "nginx:1.27-alpine"
    labels:
      dev.woodev.managed: "true"
      dev.woodev.project: %q
      dev.woodev.service: "nginx"
    ports:
      - "127.0.0.1:%d:%d"
    volumes:
      - "%s:/etc/nginx/conf.d:ro"
`, project, project, httpPort, httpPort, paths.NginxDir())
	if err := os.WriteFile(paths.ComposeFile(), []byte(composeYAML), 0o640); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = comp.Down(cleanCtx, project, paths.ComposeFile(), true)
	})

	if err := comp.Up(ctx, project, paths.ComposeFile(), false); err != nil {
		t.Fatalf("compose up: %v", err)
	}

	bus := events.NewBus(nil, 64)
	sub, unsub := bus.Subscribe(events.TopicServices)
	defer unsub()

	watcher := NewWatcher(project, dock, bus, nil)
	watcher.SetPollInterval(10 * time.Second) // long poll so detection MUST come from Docker events stream!
	watcher.SetServiceDesired("nginx", "running")

	watchCtx, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()
	go watcher.Run(watchCtx)

	// Wait until watcher sees nginx running
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap := watcher.Snapshot()
		if len(snap.Services) == 1 && snap.Services[0].Observed == "running" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Drain initial events
	for len(sub) > 0 {
		<-sub
	}

	// Find container ID and externally stop it via `docker stop`
	list, err := dock.ListContainers(ctx, project)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListContainers = %+v, err=%v", list, err)
	}
	targetID := list[0].ID

	t0 := time.Now()
	if _, err := execx.Run(ctx, execx.Options{Timeout: 15 * time.Second}, "docker", "stop", "-t", "1", targetID); err != nil {
		t.Fatalf("external docker stop failed: %v", err)
	}
	stopDone := time.Now()

	// Assert ServiceStatusChanged arrives with Observed=="stopped" within <= 3s of docker stop completing!
	var detectedAt time.Time
	timeout := time.After(3 * time.Second)
	for {
		select {
		case ev := <-sub:
			p, ok := ev.Payload.(events.ServiceStatusChangedPayload)
			if ok && p.Service == "nginx" && p.Observed == "stopped" {
				detectedAt = time.Now()
				goto verified
			}
		case <-timeout:
			t.Fatalf("watcher did not detect external docker stop within 3s; snapshot=%+v", watcher.Snapshot())
		}
	}

verified:
	snap := watcher.Snapshot()
	if len(snap.Services) != 1 || !snap.Services[0].Unexpected || snap.Services[0].DisplayState != "stopped (unexpected)" {
		t.Fatalf("expected stopped (unexpected), got %+v", snap.Services)
	}
	t.Logf("External docker stop detected in %dms after stop (total %dms from stop start); state=%q",
		detectedAt.Sub(stopDone).Milliseconds(), detectedAt.Sub(t0).Milliseconds(), snap.Services[0].DisplayState)
}

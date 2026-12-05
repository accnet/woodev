package stack

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
)

func TestReduceServiceStatusStateMachine(t *testing.T) {
	meta := serviceMeta{Role: "webserver", Image: "nginx:1.27-alpine", Ports: "127.0.0.1:8080"}

	// 1. Desired running + observed running healthy -> running, not unexpected
	s1 := ReduceServiceStatus("nginx", "running", meta, &docker.ContainerDetail{ID: "c1", Running: true, Status: "running", Health: "healthy"}, nil)
	if s1.Observed != "running" || s1.Unexpected || s1.DisplayState != "running" {
		t.Errorf("healthy running state mismatch: %+v", s1)
	}

	// 2. Desired running + observed stopped -> stopped (unexpected)
	s2 := ReduceServiceStatus("nginx", "running", meta, &docker.ContainerDetail{ID: "c1", Running: false, Status: "exited"}, nil)
	if !s2.Unexpected || s2.DisplayState != "stopped (unexpected)" {
		t.Errorf("unexpected stop mismatch: %+v", s2)
	}

	// 3. Desired stopped + observed stopped -> stopped (NOT unexpected)
	s3 := ReduceServiceStatus("nginx", "stopped", meta, &docker.ContainerDetail{ID: "c1", Running: false, Status: "exited"}, nil)
	if s3.Unexpected || s3.DisplayState != "stopped" {
		t.Errorf("intentional stop mismatch: %+v", s3)
	}

	// 4. Desired running + unhealthy -> unexpected unhealthy
	s4 := ReduceServiceStatus("nginx", "running", meta, &docker.ContainerDetail{ID: "c1", Running: true, Status: "running", Health: "unhealthy"}, nil)
	if !s4.Unexpected || s4.DisplayState != "unhealthy" {
		t.Errorf("unhealthy mismatch: %+v", s4)
	}

	// 5. Docker daemon unreachable -> docker unavailable
	s5 := ReduceServiceStatus("nginx", "running", meta, nil, errors.New("connection refused"))
	if s5.Observed != "unknown" || s5.DisplayState != "docker unavailable" || !s5.Unexpected {
		t.Errorf("docker error mismatch: %+v", s5)
	}
}

func TestWatcherPublishesEventsAndRecoversFromDockerDown(t *testing.T) {
	fe := &docker.FakeEngine{
		Containers: []docker.ContainerSummary{
			{
				ID: "c_nginx", State: "running",
				Labels: map[string]string{
					docker.ManagedLabelKey: docker.ManagedLabelValue,
					docker.ProjectLabelKey: "woodev",
					docker.ServiceLabelKey: "nginx",
				},
			},
		},
		Details: map[string]docker.ContainerDetail{
			"c_nginx": {ID: "c_nginx", Running: true, Status: "running", Health: "healthy"},
		},
	}

	bus := events.NewBus(nil, 32)
	sub, unsub := bus.Subscribe(events.TopicServices)
	defer unsub()

	w := NewWatcher("woodev", fe, bus, nil)
	w.ConfigureFromSpec(Spec{WorkspaceDir: "/tmp/ws"}, "running")
	w.SetServiceDesired("nginx", "running")

	// Initial refresh: nginx healthy
	snap := w.Refresh(context.Background())
	if !snap.DockerReachable {
		t.Fatalf("expected DockerReachable=true")
	}

	// Drain initial events
	for len(sub) > 0 {
		<-sub
	}

	// Simulate external container stop
	fe.Details["c_nginx"] = docker.ContainerDetail{ID: "c_nginx", Running: false, Status: "exited"}
	snap2 := w.Refresh(context.Background())
	if snap2.StackHealth != "degraded" {
		t.Errorf("expected StackHealth=degraded after stop, got %s", snap2.StackHealth)
	}
	select {
	case ev := <-sub:
		p, ok := ev.Payload.(events.ServiceStatusChangedPayload)
		if !ok || p.Service != "nginx" || p.Observed != "stopped" {
			t.Errorf("unexpected SSE payload: %+v", ev.Payload)
		}
	case <-time.After(time.Second):
		t.Fatal("expected ServiceStatusChanged event after stop")
	}

	// Simulate Docker daemon going down, then coming back up
	fe.PingErr = errors.New("dial unix /var/run/docker.sock: connection refused")
	snapDown := w.Refresh(context.Background())
	if snapDown.DockerReachable || snapDown.StackHealth != "docker_unavailable" {
		t.Fatalf("expected docker_unavailable, got %+v", snapDown)
	}

	fe.PingErr = nil
	fe.Details["c_nginx"] = docker.ContainerDetail{ID: "c_nginx", Running: true, Status: "running", Health: "healthy"}
	snapUp := w.Refresh(context.Background())
	if !snapUp.DockerReachable {
		t.Fatalf("expected DockerReachable=true after recovery")
	}
}

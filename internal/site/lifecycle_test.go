package site

import (
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/stack"
)

func TestLifecycleStateMachineTransitions(t *testing.T) {
	allowed := [][2]Lifecycle{
		{LifecycleProvisioning, LifecycleReady},
		{LifecycleProvisioning, LifecycleFailed},
		{LifecycleReady, LifecycleDisabled},
		{LifecycleDisabled, LifecycleReady},
		{LifecycleReady, LifecycleDeleting},
		{LifecycleDisabled, LifecycleDeleting},
		{LifecycleFailed, LifecycleDeleting},
	}
	for _, pair := range allowed {
		if !CanTransition(pair[0], pair[1]) {
			t.Errorf("expected transition %s -> %s to be allowed", pair[0], pair[1])
		}
	}

	disallowed := [][2]Lifecycle{
		{LifecycleDisabled, LifecycleProvisioning},
		{LifecycleDeleting, LifecycleReady},
		{LifecycleDeleting, LifecycleDisabled},
	}
	for _, pair := range disallowed {
		if CanTransition(pair[0], pair[1]) {
			t.Errorf("expected transition %s -> %s to be disallowed", pair[0], pair[1])
		}
	}
}

func TestComputeStatusViewSeparatesSiteHealthFromMariaDBStopped(t *testing.T) {
	s := Site{
		Slug:      "my-shop",
		Kind:      KindWooCommerce,
		RuntimeID: "php-8.3",
		Lifecycle: LifecycleReady,
		Enabled:   true,
	}

	// 1. All shared services healthy + pool + HTTP ok -> Ready
	healthySnap := stack.Snapshot{
		DockerReachable: true,
		StackHealth:     "healthy",
		Services: []stack.ServiceStatus{
			{Name: "nginx", Observed: "running", Health: "healthy"},
			{Name: "php-8.3", Observed: "running", Health: "healthy"},
			{Name: "mariadb", Observed: "running", Health: "healthy"},
		},
	}
	v1 := ComputeStatusView(s, true, true, healthySnap)
	if v1.DisplayLabel != "Ready" || v1.DisplayTone != "ok" || v1.DependencyWarning != "" {
		t.Fatalf("healthy site status mismatch: %+v", v1)
	}

	// 2. MariaDB stopped -> site Lifecycle stays ready, DisplayLabel=Degraded, DependencyWarning explains database service stopped!
	dbStoppedSnap := stack.Snapshot{
		DockerReachable: true,
		StackHealth:     "degraded",
		Services: []stack.ServiceStatus{
			{Name: "nginx", Observed: "running", Health: "healthy"},
			{Name: "php-8.3", Observed: "running", Health: "healthy"},
			{Name: "mariadb", Observed: "stopped", Health: "none"},
		},
	}
	v2 := ComputeStatusView(s, true, false, dbStoppedSnap)
	if v2.Lifecycle != LifecycleReady || v2.DisplayLabel != "Degraded" || !strings.Contains(v2.DependencyWarning, "database service stopped") {
		t.Fatalf("expected degraded database warning without marking site failed, got %+v", v2)
	}

	// 3. Shared stack healthy, but site's own pool is missing -> Pool missing (err)
	v3 := ComputeStatusView(s, false, false, healthySnap)
	if v3.SiteHealth != HealthPoolMissing || v3.DisplayTone != "err" {
		t.Fatalf("expected PoolMissing err, got %+v", v3)
	}
}

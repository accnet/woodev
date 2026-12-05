package site

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/stack"
)

func TestStatusAggregatorStopMariaDBMarksWPSitesDegradedWithoutMutatingLifecycle(t *testing.T) {
	ctx := context.Background()
	orch, _, eng, paths, _, _, _, _, _ := newTestOrchestratorEnv(t)

	// Create 1 WordPress site, 1 WooCommerce site, and 1 Blank site.
	for _, req := range []CreateRequest{
		{Name: "Alpha WP", Kind: KindWordPress},
		{Name: "Beta Woo", Kind: KindWooCommerce},
		{Name: "Gamma Blank", Kind: KindBlank},
	} {
		id, _, err := orch.Create(ctx, req, "test")
		if err != nil {
			t.Fatalf("Create(%s): %v", req.Name, err)
		}
		if j, _ := eng.Wait(ctx, id); j.Status != jobs.StatusSucceeded {
			t.Fatalf("create %s failed: %+v", req.Name, j)
		}
		// Write on-disk pool files matching real runtime.PoolManager output so poolPresent == true.
		s, _ := orch.Get(ctx, Slugify(req.Name))
		poolDir := filepath.Join(paths.PHPDir(), s.RuntimeID, "pools")
		_ = os.MkdirAll(poolDir, 0o750)
		_ = os.WriteFile(filepath.Join(poolDir, s.Slug+".conf"), []byte("["+s.Slug+"]\n"), 0o644)
	}

	var mu sync.RWMutex
	mariadbObserved := "running"
	snapFn := func() stack.Snapshot {
		mu.RLock()
		defer mu.RUnlock()
		health := "healthy"
		if mariadbObserved != "running" {
			health = "degraded"
		}
		return stack.Snapshot{
			DockerReachable: true,
			StackHealth:     health,
			Services: []stack.ServiceStatus{
				{Name: "nginx", Observed: "running", Health: "healthy"},
				{Name: "php-8.3", Observed: "running", Health: "healthy"},
				{Name: "mariadb", Observed: mariadbObserved, Health: "healthy"},
			},
		}
	}

	bus := orch.cfg.Bus
	evCh, unsub := bus.Subscribe(events.TopicSites)
	defer unsub()

	agg := NewStatusAggregator(paths, orch.cfg.Repo, bus, snapFn, func(context.Context) int { return 8080 })
	agg.ProbeFn = func(context.Context, int, string) bool { return true }
	orch.cfg.StatusAgg = agg

	// 1. All services running -> all 3 sites Ready with empty DependencyWarning.
	agg.RefreshAndPublish(ctx)
	listHealthy, err := orch.List(ctx, ListFilter{})
	if err != nil || len(listHealthy) != 3 {
		t.Fatalf("listHealthy len=%d err=%v", len(listHealthy), err)
	}
	for _, s := range listHealthy {
		if s.Status == nil || s.Status.DisplayLabel != "Ready" || s.Status.DependencyWarning != "" {
			t.Fatalf("healthy site %s unexpected status: %+v", s.Slug, s.Status)
		}
	}

	// 2. Stop MariaDB -> WP and Woo sites show "degraded: database service stopped" while Lifecycle stays "ready"!
	//    Blank site (no DB dependency) remains Ready!
	mu.Lock()
	mariadbObserved = "stopped"
	mu.Unlock()
	agg.InvalidateProbe("")
	agg.RefreshAndPublish(ctx)

	listDegraded, err := orch.List(ctx, ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range listDegraded {
		if s.Lifecycle != LifecycleReady {
			t.Fatalf("site %s lifecycle was mutated to %s on MariaDB stop; must remain ready!", s.Slug, s.Lifecycle)
		}
		if s.Kind == KindBlank {
			if s.Status.DisplayLabel != "Ready" || s.Status.DependencyWarning != "" {
				t.Fatalf("blank site should remain Ready when MariaDB stops, got %+v", s.Status)
			}
			continue
		}
		if s.Status.DisplayLabel != "Degraded" || s.Status.DisplayTone != "warn" {
			t.Fatalf("site %s expected Degraded/warn, got %+v", s.Slug, s.Status)
		}
		if s.Status.DependencyWarning != "degraded: database service stopped" {
			t.Fatalf("site %s DependencyWarning = %q, want %q", s.Slug, s.Status.DependencyWarning, "degraded: database service stopped")
		}
		if s.Status.SiteHealth != HealthOK {
			t.Fatalf("site %s SiteHealth = %q, want ok (distinct from shared DB outage)", s.Slug, s.Status.SiteHealth)
		}
	}

	// Verify SiteStatusChanged SSE events were published for the 2 degraded sites.
	gotEvents := 0
	deadline := time.After(500 * time.Millisecond)
	for gotEvents < 2 {
		select {
		case ev := <-evCh:
			if ev.Type == events.EventSiteStatusChanged {
				gotEvents++
			}
		case <-deadline:
			t.Fatalf("expected 2 SiteStatusChanged events on MariaDB stop, got %d", gotEvents)
		}
	}

	// 3. Remove pool file for gamma-blank -> distinguished as site-level "Pool missing" (err), NOT shared service outage!
	_ = os.Remove(filepath.Join(paths.PHPDir(), "php-8.3", "pools", "gamma-blank.conf"))
	gamma, err := orch.Get(ctx, "gamma-blank")
	if err != nil {
		t.Fatal(err)
	}
	if gamma.Status.SiteHealth != HealthPoolMissing || gamma.Status.DisplayLabel != "Pool missing" || gamma.Status.DisplayTone != "err" {
		t.Fatalf("gamma-blank missing pool expected Pool missing/err, got %+v", gamma.Status)
	}
}

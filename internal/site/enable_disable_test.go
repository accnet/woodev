package site

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
)

func TestDisableAndEnablePreservesDataAndHandlesRollback(t *testing.T) {
	ctx := context.Background()
	orch, _, eng, paths, db, pools, web, _, _ := newTestOrchestratorEnv(t)

	// 1. Create a site.
	cid, slug, err := orch.Create(ctx, CreateRequest{Name: "Toggle Shop", Kind: KindBlank}, "test")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if j, err := eng.Wait(ctx, cid); err != nil || j.Status != jobs.StatusSucceeded {
		t.Fatalf("create failed: %+v err=%v", j, err)
	}
	sentinelPath := filepath.Join(paths.SiteDir(slug), "public", "sentinel.txt")
	if err := os.WriteFile(sentinelPath, []byte("precious-data"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Enabling an already-ready site returns Conflict.
	if _, err := orch.Enable(ctx, slug, "test"); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("Enable ready site err = %v, want ErrConflict", err)
	}

	// 2. Disable site -> pool removed, vhost disabled (Enabled=false), DB and files untouched.
	did, err := orch.Disable(ctx, slug, "test")
	if err != nil {
		t.Fatalf("Disable: %v", err)
	}
	if j, err := eng.Wait(ctx, did); err != nil || j.Status != jobs.StatusSucceeded {
		t.Fatalf("disable failed: %+v err=%v", j, err)
	}
	s, err := orch.Get(ctx, slug)
	if err != nil || s.Lifecycle != LifecycleDisabled || s.Enabled {
		t.Fatalf("after disable: site=%+v err=%v", s, err)
	}
	if pools.Count() != 0 {
		t.Fatalf("expected FPM pool removed on disable, got count=%d", pools.Count())
	}
	if web.vhosts[slug].Enabled {
		t.Fatalf("expected vhost Enabled=false on disable")
	}
	if db.Count() != 1 {
		t.Fatalf("expected DB preserved on disable, got count=%d", db.Count())
	}
	raw, err := os.ReadFile(sentinelPath)
	if err != nil || string(raw) != "precious-data" {
		t.Fatalf("sentinel file altered on disable: %q err=%v", string(raw), err)
	}

	// Disabling an already-disabled site returns Conflict.
	if _, err := orch.Disable(ctx, slug, "test"); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("Disable already disabled err = %v, want ErrConflict", err)
	}

	// 3. Re-enable site -> pool restored, vhost Enabled=true, lifecycle=ready, data untouched.
	eid, err := orch.Enable(ctx, slug, "test")
	if err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if j, err := eng.Wait(ctx, eid); err != nil || j.Status != jobs.StatusSucceeded {
		t.Fatalf("enable failed: %+v err=%v", j, err)
	}
	s2, err := orch.Get(ctx, slug)
	if err != nil || s2.Lifecycle != LifecycleReady || !s2.Enabled {
		t.Fatalf("after enable: site=%+v err=%v", s2, err)
	}
	if pools.Count() != 1 || !web.vhosts[slug].Enabled {
		t.Fatalf("expected pool & active vhost restored after enable")
	}

	// 4. Failure during Disable step 2 rolls back vhost back to Enabled=true cleanly!
	orch.cfg.FaultHook = func(step string) error {
		if step == StepRemoveFPMPool {
			return errors.New("fpm reload boom")
		}
		return nil
	}
	fid, err := orch.Disable(ctx, slug, "test")
	if err != nil {
		t.Fatal(err)
	}
	fj, _ := eng.Wait(ctx, fid)
	if fj.Status != jobs.StatusRolledBack {
		t.Fatalf("failed disable status = %s, want rolled_back", fj.Status)
	}
	if !web.vhosts[slug].Enabled {
		t.Fatalf("expected vhost rolled back to Enabled=true after failed disable")
	}
}

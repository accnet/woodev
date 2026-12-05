package site

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/accnet/woodev/internal/jobs"
)

func TestDeleteSiteUnlinksExternalSymlinksWithoutTouchingTargetsAndReleasesAllocations(t *testing.T) {
	ctx := context.Background()
	orch, st, eng, paths, db, pools, web, dns, _ := newTestOrchestratorEnv(t)

	// 1. Create site.
	cid, slug, err := orch.Create(ctx, CreateRequest{Name: "Delete Safe Shop", Kind: KindBlank}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if j, _ := eng.Wait(ctx, cid); j.Status != jobs.StatusSucceeded {
		t.Fatalf("create failed: %+v", j)
	}
	sBefore, err := orch.Get(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Create an external repository OUTSIDE the workspace and symlink it into sites/<slug>/public.
	externalDir := t.TempDir()
	externalFile := filepath.Join(externalDir, "precious-plugin.php")
	if err := os.WriteFile(externalFile, []byte("<?php // DO NOT DELETE"), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginsDir := filepath.Join(paths.SiteDir(slug), "public", "wp-content", "plugins")
	if err := os.MkdirAll(pluginsDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(externalDir, filepath.Join(pluginsDir, "my-external-plugin")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(externalFile, filepath.Join(paths.SiteDir(slug), "public", "single-link.php")); err != nil {
		t.Fatal(err)
	}

	// 3. Delete site.
	did, err := orch.Delete(ctx, slug, false, "test")
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	dj, err := eng.Wait(ctx, did)
	if err != nil || dj.Status != jobs.StatusSucceeded {
		t.Fatalf("delete failed: %+v err=%v", dj, err)
	}

	// 4. Verify site completely gone (SQLite, allocations, secrets, FS, DB, pool, vhost, DNS).
	if _, err := orch.Get(ctx, slug); err == nil {
		t.Fatalf("deleted site still in SQLite")
	}
	var allocCount int
	if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM allocations`).Scan(&allocCount); err != nil {
		t.Fatal(err)
	}
	if allocCount != 0 {
		t.Fatalf("allocations not released: %d", allocCount)
	}
	if _, err := os.Stat(paths.SiteDir(slug)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("site directory still exists: %s", paths.SiteDir(slug))
	}
	if db.Count() != 0 || pools.Count() != 0 || web.Count() != 0 || len(dns.Domains()) != 0 {
		t.Fatalf("leftover infra: db=%d pools=%d web=%d dns=%v", db.Count(), pools.Count(), web.Count(), dns.Domains())
	}

	// 5. CRITICAL SAFETY CHECK: external directory and file outside workspace are 100% UNTOUCHED!
	raw, err := os.ReadFile(externalFile)
	if err != nil || string(raw) != "<?php // DO NOT DELETE" {
		t.Fatalf("CRITICAL: external symlink target was modified or deleted! err=%v content=%q", err, string(raw))
	}

	// 6. Verify freed UID & RedisDB are reusable by a subsequent site creation.
	cid2, slug2, err := orch.Create(ctx, CreateRequest{Name: "Reuse Slot Shop", Kind: KindBlank}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if j, _ := eng.Wait(ctx, cid2); j.Status != jobs.StatusSucceeded {
		t.Fatalf("second create failed: %+v", j)
	}
	sAfter, _ := orch.Get(ctx, slug2)
	if sAfter.UID != sBefore.UID || sAfter.RedisDB != sBefore.RedisDB {
		t.Fatalf("expected released allocations reused: got uid=%d redis=%d, want uid=%d redis=%d", sAfter.UID, sAfter.RedisDB, sBefore.UID, sBefore.RedisDB)
	}
}

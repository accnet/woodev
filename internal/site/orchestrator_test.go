package site

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/settings"
	"github.com/accnet/woodev/internal/store"
	"github.com/accnet/woodev/internal/webserver"
)

type fakeDB struct {
	mu  sync.Mutex
	dbs map[string]string // dbName -> dbUser
}

func newFakeDB() *fakeDB { return &fakeDB{dbs: map[string]string{}} }
func (f *fakeDB) ProvisionSiteDB(_ context.Context, dbName, dbUser, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dbs[dbName] = dbUser
	return nil
}
func (f *fakeDB) DropSiteDB(_ context.Context, dbName, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.dbs, dbName)
	return nil
}
func (f *fakeDB) ExportSQLGzip(_ context.Context, _, _ string) error { return nil }
func (f *fakeDB) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.dbs)
}

type fakePools struct {
	mu    sync.Mutex
	pools map[string]runtime.PoolSpec
}

func newFakePools() *fakePools { return &fakePools{pools: map[string]runtime.PoolSpec{}} }
func (f *fakePools) ApplyPool(_ context.Context, spec runtime.PoolSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pools[spec.Slug] = spec
	return nil
}
func (f *fakePools) RemovePool(_ context.Context, _, slug string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.pools, slug)
	return nil
}
func (f *fakePools) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.pools)
}

type fakeWeb struct {
	mu     sync.Mutex
	vhosts map[string]webserver.VhostSpec
}

func newFakeWeb() *fakeWeb { return &fakeWeb{vhosts: map[string]webserver.VhostSpec{}} }
func (f *fakeWeb) ApplyVhost(_ context.Context, spec webserver.VhostSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.vhosts[spec.Slug] = spec
	return nil
}
func (f *fakeWeb) RemoveVhost(_ context.Context, slug string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.vhosts, slug)
	return nil
}
func (f *fakeWeb) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.vhosts)
}

type fakeDNS struct {
	mu      sync.Mutex
	domains []string
}

func (f *fakeDNS) SyncNginxAliases(_ context.Context, domains []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.domains = append([]string(nil), domains...)
	return nil
}
func (f *fakeDNS) Domains() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.domains...)
}

type fakeWP struct {
	mu        sync.Mutex
	installed map[string]bool
}

func newFakeWP() *fakeWP { return &fakeWP{installed: map[string]bool{}} }
func (f *fakeWP) Install(_ context.Context, s Site, _ WPInstallOptions, sc *jobs.StepContext) error {
	f.mu.Lock()
	f.installed[s.Slug] = true
	f.mu.Unlock()
	sc.Logf("fake WP installed for %s", s.Slug)
	return nil
}

func newTestOrchestratorEnv(t *testing.T) (*Orchestrator, *store.Store, *jobs.Engine, core.Paths, *fakeDB, *fakePools, *fakeWeb, *fakeDNS, *fakeWP) {
	t.Helper()
	ctx := context.Background()
	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	if err := os.MkdirAll(paths.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Initialize workspace & default php-8.3 runtime via settings.InitWorkspace.
	if _, err := settings.InitWorkspace(ctx, st, settings.InitOptions{WorkspacePath: ws}); err != nil {
		t.Fatal(err)
	}

	bus := events.NewBus(nil, 64)
	locks := jobs.NewLockManager()
	eng := jobs.NewEngine(st, bus, nil, 4, locks)
	t.Cleanup(eng.Close)

	db := newFakeDB()
	pools := newFakePools()
	web := newFakeWeb()
	dns := &fakeDNS{}
	wp := newFakeWP()

	orch := NewOrchestrator(OrchestratorConfig{
		Paths:           paths,
		Project:         "woodev-unit-test",
		Repo:            NewRepository(st),
		Jobs:            eng,
		Bus:             bus,
		DB:              db,
		Pools:           pools,
		Web:             web,
		DNS:             dns,
		WP:              wp,
		SkipHealthProbe: true,
	})
	return orch, st, eng, paths, db, pools, web, dns, wp
}

func TestOrchestratorKillAtEveryStepRollsBackCleanly(t *testing.T) {
	allSteps := []string{
		StepValidateAndAllocate,
		StepCreateFilesystem,
		StepProvisionDatabase,
		StepApplyFPMPool,
		StepApplyNginxVhost,
		StepInstallWordPress,
		StepVerifyHealth,
	}

	for _, failStep := range allSteps {
		t.Run("fail_at_"+failStep, func(t *testing.T) {
			ctx := context.Background()
			orch, st, eng, paths, db, pools, web, dns, _ := newTestOrchestratorEnv(t)
			orch.cfg.FaultHook = func(step string) error {
				if step == failStep {
					return fmt.Errorf("injected failure at %s", step)
				}
				return nil
			}

			jobID, slug, err := orch.Create(ctx, CreateRequest{
				Name: "Fail Matrix Shop",
				Kind: KindWordPress,
			}, "test")
			if err != nil {
				t.Fatalf("Create: %v", err)
			}

			j, err := eng.Wait(ctx, jobID)
			if err != nil {
				t.Fatalf("Wait: %v", err)
			}
			if failStep == StepValidateAndAllocate {
				if j.Status != jobs.StatusFailed {
					t.Fatalf("step 0 fail status = %s, want failed", j.Status)
				}
			} else if j.Status != jobs.StatusRolledBack {
				t.Fatalf("status = %s (err=%q), want rolled_back", j.Status, j.ErrorMessage)
			}

			// Verify ZERO orphans across SQLite, filesystem, DB, pools, vhosts, and DNS!
			if _, err := orch.Get(ctx, slug); err == nil {
				t.Fatalf("orphan site record still exists in SQLite for %s", slug)
			}
			var allocCount int
			if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM allocations`).Scan(&allocCount); err != nil {
				t.Fatal(err)
			}
			if allocCount != 0 {
				t.Fatalf("orphan allocations remain: %d", allocCount)
			}
			var secretCount int
			if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM site_secrets`).Scan(&secretCount); err != nil {
				t.Fatal(err)
			}
			if secretCount != 0 {
				t.Fatalf("orphan site_secrets remain: %d", secretCount)
			}
			siteDir := filepath.Join(paths.SitesDir(), slug)
			if _, err := os.Stat(siteDir); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("orphan site directory still exists: %s", siteDir)
			}
			if db.Count() != 0 {
				t.Fatalf("orphan DB count = %d", db.Count())
			}
			if pools.Count() != 0 {
				t.Fatalf("orphan FPM pool count = %d", pools.Count())
			}
			if web.Count() != 0 {
				t.Fatalf("orphan Nginx vhost count = %d", web.Count())
			}
			if len(dns.Domains()) != 0 {
				t.Fatalf("orphan DNS aliases remain: %v", dns.Domains())
			}
		})
	}
}

func TestOrchestratorCrashRecoveryResumeAndRollback(t *testing.T) {
	ctx := context.Background()

	t.Run("resume_after_crash_completes_site", func(t *testing.T) {
		orch, st, eng, paths, db, pools, web, dns, wp := newTestOrchestratorEnv(t)
		// Run step 0..2 manually to simulate state right before a daemon crash at step 3.
		req, domain, err := NormalizeCreateRequest(CreateRequest{Name: "Crash Resume", Kind: KindWordPress}, ".localhost", "php-8.3")
		if err != nil {
			t.Fatal(err)
		}
		s, secrets, err := orch.cfg.Repo.AllocateAndInsert(ctx, req, ".localhost", "php-8.3")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := PrepareSiteDir(ctx, paths, s.Slug, s.UID); err != nil {
			t.Fatal(err)
		}
		if err := db.ProvisionSiteDB(ctx, s.DBName, s.DBUser, secrets[SecretDBPassword]); err != nil {
			t.Fatal(err)
		}

		// Insert an interrupted running job with steps 0..2 done and 3..6 pending.
		params := CreateJobParams{
			Request: req, Domain: domain, HTTPPort: 8080, HTTPSPort: 8443, Suffix: ".localhost", Runtime: "php-8.3",
		}
		spec, err := orch.buildCreateSpec(params, "web")
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		jobID := jobs.JobID("j_crash_resume")
		if _, err := st.Writer().ExecContext(ctx,
			`INSERT INTO jobs(id, type, target_type, target_id, status, locks_json, params_json, progress_pct, error_code, error_message, created_at, started_at, finished_at)
			 VALUES(?, 'site.create', 'site', ?, 'running', '[]', ?, 40, '', '', ?, ?, '')`,
			string(jobID), req.Slug, spec.ParamsJSON, now, now,
		); err != nil {
			t.Fatal(err)
		}
		for i, step := range spec.Steps {
			status := string(jobs.StepPending)
			if i <= 2 {
				status = string(jobs.StepDone)
			}
			if _, err := st.Writer().ExecContext(ctx,
				`INSERT INTO job_steps(job_id, seq, name, weight, resumable, status, output, error_message, started_at, finished_at)
				 VALUES(?, ?, ?, ?, 1, ?, '', '', '', '')`,
				string(jobID), i, step.Name, step.Weight, status,
			); err != nil {
				t.Fatal(err)
			}
		}

		rep, err := eng.RecoverOnStartup(ctx, orch.BuildRecoverySpec)
		if err != nil {
			t.Fatalf("RecoverOnStartup: %v", err)
		}
		if len(rep.Resumed) != 1 || rep.Resumed[0] != jobID {
			t.Fatalf("expected job resumed, got %+v", rep)
		}
		j, err := eng.Wait(ctx, jobID)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status != jobs.StatusSucceeded {
			t.Fatalf("resumed job status = %s (err=%q), want succeeded", j.Status, j.ErrorMessage)
		}
		got, err := orch.Get(ctx, s.Slug)
		if err != nil || got.Lifecycle != LifecycleReady {
			t.Fatalf("site after resume = %+v (err=%v), want ready", got, err)
		}
		if pools.Count() != 1 || web.Count() != 1 || !wp.installed[s.Slug] || len(dns.Domains()) != 1 {
			t.Fatalf("expected pool, vhost, wp, dns applied after resume")
		}
	})

	t.Run("non_resumable_crash_rolls_back_cleanly", func(t *testing.T) {
		orch, st, eng, paths, db, _, _, _, _ := newTestOrchestratorEnv(t)
		orch.cfg.NonResumableSteps = true

		req, domain, err := NormalizeCreateRequest(CreateRequest{Name: "Crash Rollback", Kind: KindWordPress}, ".localhost", "php-8.3")
		if err != nil {
			t.Fatal(err)
		}
		s, secrets, err := orch.cfg.Repo.AllocateAndInsert(ctx, req, ".localhost", "php-8.3")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := PrepareSiteDir(ctx, paths, s.Slug, s.UID); err != nil {
			t.Fatal(err)
		}
		if err := db.ProvisionSiteDB(ctx, s.DBName, s.DBUser, secrets[SecretDBPassword]); err != nil {
			t.Fatal(err)
		}

		params := CreateJobParams{
			Request: req, Domain: domain, HTTPPort: 8080, HTTPSPort: 8443, Suffix: ".localhost", Runtime: "php-8.3",
		}
		spec, err := orch.buildCreateSpec(params, "web")
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		jobID := jobs.JobID("j_crash_rb")
		if _, err := st.Writer().ExecContext(ctx,
			`INSERT INTO jobs(id, type, target_type, target_id, status, locks_json, params_json, progress_pct, error_code, error_message, created_at, started_at, finished_at)
			 VALUES(?, 'site.create', 'site', ?, 'running', '[]', ?, 40, '', '', ?, ?, '')`,
			string(jobID), req.Slug, spec.ParamsJSON, now, now,
		); err != nil {
			t.Fatal(err)
		}
		for i, step := range spec.Steps {
			status := string(jobs.StepPending)
			if i <= 2 {
				status = string(jobs.StepDone)
			}
			if _, err := st.Writer().ExecContext(ctx,
				`INSERT INTO job_steps(job_id, seq, name, weight, resumable, status, output, error_message, started_at, finished_at)
				 VALUES(?, ?, ?, ?, 0, ?, '', '', '', '')`,
				string(jobID), i, step.Name, step.Weight, status,
			); err != nil {
				t.Fatal(err)
			}
		}

		rep, err := eng.RecoverOnStartup(ctx, orch.BuildRecoverySpec)
		if err != nil {
			t.Fatalf("RecoverOnStartup: %v", err)
		}
		if len(rep.RolledBack) != 1 || rep.RolledBack[0] != jobID {
			t.Fatalf("expected rollback, got %+v", rep)
		}
		j, err := eng.Wait(ctx, jobID)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status != jobs.StatusRolledBack {
			t.Fatalf("rolled back job status = %s, want rolled_back", j.Status)
		}
		if _, err := orch.Get(ctx, s.Slug); err == nil {
			t.Fatalf("site still exists after crash rollback")
		}
		if _, err := os.Stat(filepath.Join(paths.SitesDir(), s.Slug)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("site dir still exists after crash rollback")
		}
		if db.Count() != 0 {
			t.Fatalf("db still exists after crash rollback")
		}
	})
}

func TestOrchestratorThreeConcurrentSiteCreations(t *testing.T) {
	ctx := context.Background()
	orch, _, eng, _, db, pools, web, dns, _ := newTestOrchestratorEnv(t)

	names := []string{"Alpha Shop", "Beta Store", "Gamma Blog"}
	var wg sync.WaitGroup
	errs := make(chan error, len(names))

	for _, name := range names {
		wg.Add(1)
		go func(n string) {
			defer wg.Done()
			id, slug, err := orch.Create(ctx, CreateRequest{Name: n, Kind: KindWordPress}, "test")
			if err != nil {
				errs <- fmt.Errorf("Create(%s): %w", n, err)
				return
			}
			j, err := eng.Wait(ctx, id)
			if err != nil {
				errs <- fmt.Errorf("Wait(%s): %w", slug, err)
				return
			}
			if j.Status != jobs.StatusSucceeded {
				errs <- fmt.Errorf("job(%s) status=%s err=%s", slug, j.Status, j.ErrorMessage)
			}
		}(name)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	sites, err := orch.List(ctx, ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 3 {
		t.Fatalf("got %d sites, want 3", len(sites))
	}
	uids := map[int]bool{}
	for _, s := range sites {
		if s.Lifecycle != LifecycleReady {
			t.Fatalf("site %s lifecycle = %s, want ready", s.Slug, s.Lifecycle)
		}
		if uids[s.UID] {
			t.Fatalf("duplicate UID %d", s.UID)
		}
		uids[s.UID] = true
	}
	if db.Count() != 3 || pools.Count() != 3 || web.Count() != 3 || len(dns.Domains()) != 3 {
		t.Fatalf("mismatch counts: db=%d pools=%d web=%d dns=%v", db.Count(), pools.Count(), web.Count(), dns.Domains())
	}
}

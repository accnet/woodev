package site

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/store"
)

func TestSwitchRuntimeSuccessAndRollbackOnProbeFailure(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(ws, "state", "woodev.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, ver := range []string{"8.2", "8.3"} {
		_, err := st.Writer().ExecContext(ctx,
			`INSERT INTO runtimes(id, php_version, profile, image_tag, dockerfile_hash, is_default, config_json, status, created_at, updated_at)
			 VALUES(?, ?, 'standard', 'woodev/php-'||?||':test', 'h', ?, '{}', 'ready', ?, ?)`,
			"php-"+ver, ver, ver, map[string]int{"8.3": 1, "8.2": 0}[ver], now, now,
		)
		if err != nil {
			t.Fatal(err)
		}
	}

	repo := NewRepository(st)
	eng := jobs.NewEngine(st, nil, nil, 2, jobs.NewLockManager())
	pools := newFakePools()
	web := newFakeWeb()
	var faultStep string

	orch := NewOrchestrator(OrchestratorConfig{
		Paths: core.Paths{Root: ws},
		Repo:  repo,
		Jobs:  eng,
		Pools: pools,
		Web:   web,
		ConfigProvider: func(context.Context) RuntimeConfig {
			return RuntimeConfig{DefaultSuffix: ".localhost", DefaultRuntime: "php-8.3", HTTPPort: 0}
		},
		FaultHook: func(step string) error {
			if faultStep != "" && step == faultStep {
				return errors.New("injected probe failure")
			}
			return nil
		},
	})

	// Create blank site on php-8.3.
	jid, slug, err := orch.Create(ctx, CreateRequest{Name: "Switch Demo", Slug: "switch-demo", Kind: KindBlank}, "test")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitSiteJobOK(t, ctx, eng, jid)

	// 1. Fault on probe -> MUST roll back vhost to php-8.3, remove php-8.2 pool, and keep DB runtime_id=php-8.3!
	faultStep = StepProbeSwitchedSite
	failID, err := orch.SwitchRuntime(ctx, slug, "php-8.2", "test")
	if err != nil {
		t.Fatalf("SwitchRuntime(fault): %v", err)
	}
	jFail := waitSiteJobTerminal(t, ctx, eng, failID)
	if jFail.Status != jobs.StatusRolledBack {
		t.Fatalf("expected rolled_back on probe failure, got %s", jFail.Status)
	}
	sAfterFail, _ := repo.GetBySlug(ctx, slug)
	if sAfterFail.RuntimeID != "php-8.3" {
		t.Fatalf("expected runtime_id preserved as php-8.3 after rollback, got %s", sAfterFail.RuntimeID)
	}
	if web.vhosts[slug].RuntimeID != "php-8.3" {
		t.Fatalf("expected Nginx vhost rolled back to php-8.3, got %s", web.vhosts[slug].RuntimeID)
	}

	// 2. Clear fault -> Switch php-8.3 -> php-8.2 succeeds!
	faultStep = ""
	okID, err := orch.SwitchRuntime(ctx, slug, "8.2", "test")
	if err != nil {
		t.Fatalf("SwitchRuntime(8.2): %v", err)
	}
	waitSiteJobOK(t, ctx, eng, okID)
	sAfterOK, _ := repo.GetBySlug(ctx, slug)
	if sAfterOK.RuntimeID != "php-8.2" {
		t.Fatalf("expected runtime_id=php-8.2, got %s", sAfterOK.RuntimeID)
	}
	if web.vhosts[slug].RuntimeID != "php-8.2" {
		t.Fatalf("expected Nginx vhost=php-8.2, got %s", web.vhosts[slug].RuntimeID)
	}
}

func waitSiteJobOK(t *testing.T, ctx context.Context, eng *jobs.Engine, id jobs.JobID) {
	t.Helper()
	j := waitSiteJobTerminal(t, ctx, eng, id)
	if j.Status != jobs.StatusSucceeded {
		t.Fatalf("job %s ended %s: %s", id, j.Status, j.ErrorMessage)
	}
}

func waitSiteJobTerminal(t *testing.T, ctx context.Context, eng *jobs.Engine, id jobs.JobID) *jobs.Job {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		j, err := eng.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status.IsTerminal() {
			return j
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job %s", id)
	return nil
}

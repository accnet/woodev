package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/store"
)

type fakeDockerForManager struct {
	docker.Engine
	builtTags []string
}

func (f *fakeDockerForManager) ImageExists(_ context.Context, _ string) (bool, error) {
	return false, nil
}
func (f *fakeDockerForManager) BuildImage(_ context.Context, _ io.Reader, tag string, _ map[string]string, _ func(string)) error {
	f.builtTags = append(f.builtTags, tag)
	return nil
}

type fakeStackSyncer struct {
	started []string
	removed []string
	failOn  string
}

func (f *fakeStackSyncer) SyncComposeAndStartService(_ context.Context, svc string) error {
	if f.failOn == svc {
		return errors.New("simulated compose up failure")
	}
	f.started = append(f.started, svc)
	return nil
}
func (f *fakeStackSyncer) SyncComposeAndRemoveService(_ context.Context, svc string) error {
	f.removed = append(f.removed, svc)
	return nil
}
func (f *fakeStackSyncer) SyncComposeAndRestartService(_ context.Context, _ string) error {
	return nil
}

func TestRuntimeManagerInstallImpactDefaultAndRemove(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(ws, "state", "woodev.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// Seed default php-8.3 row.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = st.Writer().ExecContext(ctx,
		`INSERT INTO runtimes(id, php_version, profile, image_tag, dockerfile_hash, is_default, config_json, status, created_at, updated_at)
		 VALUES('php-8.3', '8.3', 'standard', 'woodev/php-8.3:abc', 'abc', 1, '{}', 'ready', ?, ?)`,
		now, now,
	)
	if err != nil {
		t.Fatal(err)
	}

	eng := jobs.NewEngine(st, nil, nil, 2, jobs.NewLockManager())
	dock := &fakeDockerForManager{}
	syncer := &fakeStackSyncer{}
	mgr := NewManager(ManagerConfig{
		Paths:  core.Paths{Root: ws},
		Store:  st,
		Jobs:   eng,
		Docker: dock,
		Stack:  syncer,
	})

	// 1. Cannot remove the only installed runtime.
	impOnly, err := mgr.ImpactAnalysis(ctx, "php-8.3", "remove")
	if err != nil {
		t.Fatal(err)
	}
	if impOnly.Allowed {
		t.Fatalf("expected removal of last runtime to be disallowed")
	}

	// 2. Install php-8.2 -> succeeds and creates per-runtime socket pool config.
	jid, err := mgr.Install(ctx, "8.2", "test")
	if err != nil {
		t.Fatalf("Install(8.2): %v", err)
	}
	waitRuntimeJob(t, ctx, eng, jid)

	poolRaw, err := os.ReadFile(filepath.Join(ws, "generated", "php", "php-8.2", "pools", "01-default.conf"))
	if err != nil || !strings.Contains(string(poolRaw), "/run/woodev-fpm/php-8.2-default.sock") {
		t.Fatalf("expected per-runtime non-colliding socket in 01-default.conf, err=%v content=%s", err, string(poolRaw))
	}

	// 3. Attach a site to php-8.2 -> Remove MUST be rejected with impact listing the site!
	_, err = st.Writer().ExecContext(ctx,
		`INSERT INTO sites(id, slug, name, domain, kind, runtime_id, uid, db_name, db_user, redis_db, lifecycle, created_at, updated_at)
		 VALUES('s1', 'shop82', 'Shop 82', 'shop82.localhost', 'wp', 'php-8.2', 20001, 'wp_shop82', 'u_shop82', 1, 'ready', ?, ?)`,
		now, now,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Remove(ctx, "php-8.2", "test"); !errors.Is(err, core.ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition removing runtime with active site, got %v", err)
	}
	impBusy, _ := mgr.ImpactAnalysis(ctx, "php-8.2", "remove")
	if impBusy.Allowed || impBusy.SiteCount != 1 || impBusy.AffectedSites[0] != "shop82" {
		t.Fatalf("unexpected impact for busy runtime: %+v", impBusy)
	}

	// 4. Delete site, set php-8.2 as default -> removing php-8.2 blocked while default, allowed after switching default back to php-8.3!
	_, _ = st.Writer().ExecContext(ctx, `DELETE FROM sites WHERE id = 's1'`)
	if err := mgr.SetDefault(ctx, "php-8.2"); err != nil {
		t.Fatalf("SetDefault(php-8.2): %v", err)
	}
	if _, err := mgr.Remove(ctx, "php-8.2", "test"); !errors.Is(err, core.ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition removing default runtime, got %v", err)
	}
	if err := mgr.SetDefault(ctx, "php-8.3"); err != nil {
		t.Fatalf("SetDefault(php-8.3): %v", err)
	}

	remID, err := mgr.Remove(ctx, "php-8.2", "test")
	if err != nil {
		t.Fatalf("Remove(php-8.2): %v", err)
	}
	waitRuntimeJob(t, ctx, eng, remID)

	list, err := mgr.List(ctx)
	if err != nil || len(list) != 1 || list[0].ID != "php-8.3" {
		t.Fatalf("expected only php-8.3 remaining, got %+v (err=%v)", list, err)
	}
}

func waitRuntimeJob(t *testing.T, ctx context.Context, eng *jobs.Engine, id jobs.JobID) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		j, err := eng.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == jobs.StatusSucceeded {
			return
		}
		if j.Status.IsTerminal() {
			t.Fatalf("job %s ended %s: %s", id, j.Status, j.ErrorMessage)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job %s", id)
}

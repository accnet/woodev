package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
)

func TestPoolPipelineRollbackOnValidationFailureAndStoppedContainer(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	paths := core.Paths{Root: ws}

	fe := &docker.FakeEngine{
		Containers: []docker.ContainerSummary{
			{
				ID: "c_php83", State: "running",
				Labels: map[string]string{
					docker.ManagedLabelKey: docker.ManagedLabelValue,
					docker.ProjectLabelKey: "woodev",
					docker.ServiceLabelKey: "php-8.3",
				},
			},
		},
	}

	mgr := NewPoolManager(paths, "woodev", fe)
	mgr.ProbeWait = 200 * time.Millisecond

	// 1. Apply valid pool succeeds, triggers USR2, updates users file
	if err := mgr.ApplyPool(ctx, PoolSpec{Slug: "shop-a", RuntimeID: "php-8.3", UID: 20001}); err != nil {
		t.Fatalf("ApplyPool valid: %v", err)
	}
	poolPath := filepath.Join(paths.PHPDir(), "php-8.3", "pools", "shop-a.conf")
	origBytes, err := os.ReadFile(poolPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(fe.Killed) != 1 || fe.Killed[0] != "c_php83:USR2" {
		t.Fatalf("expected USR2 signal, got %+v", fe.Killed)
	}

	// 2. Inject php-fpm -t failure on update -> old valid pool config MUST be restored byte-for-byte!
	fe.ExecFn = func(_ context.Context, _ string, cfg docker.ExecConfig) (docker.ExecResult, error) {
		if len(cfg.Cmd) >= 2 && cfg.Cmd[0] == "php-fpm" && cfg.Cmd[1] == "-t" {
			return docker.ExecResult{ExitCode: 78, Stderr: "ERROR: syntax error in shop-a.conf line 1"}, nil
		}
		return docker.ExecResult{ExitCode: 0}, nil
	}
	err = mgr.applyPoolBytes(ctx, "php-8.3", "shop-a", 20001, []byte("INVALID POOL SYNTAX"))
	if err == nil || !strings.Contains(err.Error(), "syntax error") {
		t.Fatalf("expected php-fpm -t failure, got %v", err)
	}
	restored, _ := os.ReadFile(poolPath)
	if string(restored) != string(origBytes) {
		t.Fatalf("expected rollback to restore original pool bytes, got:\n%s", string(restored))
	}

	// 3. Stopped container returns PreconditionError cleanly
	fe.Containers[0].State = "exited"
	if err := mgr.ApplyPool(ctx, PoolSpec{Slug: "shop-b", RuntimeID: "php-8.3", UID: 20002}); !errors.Is(err, core.ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition when PHP container stopped, got %v", err)
	}
}

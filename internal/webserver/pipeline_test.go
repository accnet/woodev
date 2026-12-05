package webserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
)

func TestNginxPipelineRollbackOnSyntaxError(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	paths := core.Paths{Root: ws}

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
	}

	mgr := NewManager(paths, "woodev", fe)
	mgr.SkipProbe = true

	// 1. Apply valid vhost
	spec := VhostSpec{Slug: "shop-a", Domain: "shop-a.localhost", RuntimeID: "php-8.3", HTTPPort: 8080, Enabled: true}
	if err := mgr.ApplyVhost(ctx, spec); err != nil {
		t.Fatalf("ApplyVhost valid: %v", err)
	}
	vhostPath := filepath.Join(paths.NginxDir(), "shop-a.conf")
	orig, _ := os.ReadFile(vhostPath)

	// 2. Inject nginx -t failure (simulating broken user custom.conf) -> rolls back original vhost!
	fe.ExecFn = func(_ context.Context, _ string, cfg docker.ExecConfig) (docker.ExecResult, error) {
		if len(cfg.Cmd) >= 2 && cfg.Cmd[0] == "nginx" && cfg.Cmd[1] == "-t" {
			return docker.ExecResult{ExitCode: 1, Stderr: `nginx: [emerg] unknown directive "boom" in /srv/sites/shop-a/conf/nginx/custom.conf:2`}, nil
		}
		return docker.ExecResult{ExitCode: 0}, nil
	}
	err := mgr.applyVhostBytes(ctx, spec, []byte("broken {"))
	if err == nil || !strings.Contains(err.Error(), "custom.conf:2") {
		t.Fatalf("expected custom.conf:2 error, got %v", err)
	}
	after, _ := os.ReadFile(vhostPath)
	if string(after) != string(orig) {
		t.Fatalf("expected original vhost restored after nginx -t failure")
	}
}

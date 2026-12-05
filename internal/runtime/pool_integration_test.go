//go:build integration

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
)

func TestRenderedPoolPassesPHPFPMConfigTestInContainer(t *testing.T) {
	ctx := context.Background()
	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}

	art, err := RenderBuildContext("8.3")
	if err != nil {
		t.Fatal(err)
	}
	img := art.ImageTag
	if ok, _ := dock.ImageExists(ctx, img); !ok {
		img = "php:8.3-fpm"
	}

	tmp := t.TempDir()
	poolsDir := filepath.Join(tmp, "pools")
	sitesDir := filepath.Join(tmp, "sites")
	_ = os.MkdirAll(poolsDir, 0o755)
	_ = os.MkdirAll(filepath.Join(sitesDir, "my-shop", "public"), 0o755)
	_ = os.MkdirAll(filepath.Join(sitesDir, "my-shop", "logs"), 0o755)
	_ = os.MkdirAll(filepath.Join(sitesDir, "my-shop", "tmp"), 0o755)

	if err := os.WriteFile(filepath.Join(poolsDir, "00-global.conf"), []byte("[global]\ndaemonize = no\nerror_log = /proc/self/fd/2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	poolBytes, err := RenderPool(PoolSpec{
		Slug:             "my-shop",
		RuntimeID:        "php-8.3",
		UID:              20001,
		CustomINIContent: "max_input_vars = 5000\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(poolsDir, "my-shop.conf"), poolBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := execx.Run(ctx, execx.Options{Timeout: 20 * time.Second},
		"docker", "run", "--rm",
		"-v", poolsDir+":/usr/local/etc/php-fpm.d:ro",
		"-v", sitesDir+":/srv/sites:ro",
		"--entrypoint", "php-fpm",
		img, "-t",
	)
	if err != nil {
		t.Fatalf("php-fpm -t failed: %v\nstdout:\n%s\nstderr:\n%s", err, res.Stdout, res.Stderr)
	}
	t.Logf("php-fpm -t (%s): %s", img, res.Stderr)
}

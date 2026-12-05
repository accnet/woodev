//go:build integration

package webserver

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
)

func TestRenderedVhostsPassNginxConfigTestInContainer(t *testing.T) {
	ctx := context.Background()
	if err := docker.NewClient("").Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}

	tmp := t.TempDir()
	confDir := filepath.Join(tmp, "nginx")
	sitesDir := filepath.Join(tmp, "sites")
	for _, d := range []string{
		confDir,
		filepath.Join(sitesDir, "my-shop", "public"),
		filepath.Join(sitesDir, "my-shop", "logs"),
		filepath.Join(sitesDir, "my-shop", "conf", "nginx"),
	} {
		_ = os.MkdirAll(d, 0o755)
	}
	_ = os.WriteFile(filepath.Join(sitesDir, "my-shop", "conf", "nginx", "custom.conf"), []byte("# empty custom\n"), 0o644)

	activeBytes, err := RenderVhost(VhostSpec{
		Slug:      "my-shop",
		Name:      "My Shop",
		Domain:    "my-shop.localhost",
		RuntimeID: "php-8.3",
		HTTPPort:  8080,
		Enabled:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	disabledBytes, err := RenderVhost(VhostSpec{
		Slug:     "paused-blog",
		Name:     "Paused Blog",
		Domain:   "paused-blog.localhost",
		HTTPPort: 8080,
		Enabled:  false,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(confDir, "my-shop.conf"), activeBytes, 0o644)
	_ = os.WriteFile(filepath.Join(confDir, "paused-blog.conf"), disabledBytes, 0o644)

	res, err := execx.Run(ctx, execx.Options{Timeout: 20 * time.Second},
		"docker", "run", "--rm",
		"-v", confDir+":/etc/nginx/conf.d:ro",
		"-v", sitesDir+":/srv/sites",
		"nginx:1.27-alpine", "nginx", "-t",
	)
	if err != nil {
		t.Fatalf("nginx -t failed: %v\nstdout:\n%s\nstderr:\n%s", err, res.Stdout, res.Stderr)
	}
	t.Logf("nginx -t: %s", res.Stderr)
}

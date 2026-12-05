//go:build integration

package runtime

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
)

func TestBuildRealPHP83RuntimeImageAndVerifyExtensions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}

	var lines int
	art, built, err := EnsureImage(ctx, dock, "8.3", func(line string) {
		lines++
	})
	if err != nil {
		t.Fatalf("EnsureImage(8.3) failed: %v", err)
	}
	t.Logf("Image=%s built=%v stream_lines=%d", art.ImageTag, built, lines)

	// Re-run EnsureImage -> must hit local cache without rebuilding!
	_, built2, err := EnsureImage(ctx, dock, "8.3", nil)
	if err != nil || built2 {
		t.Fatalf("expected second EnsureImage to skip build, built=%v err=%v", built2, err)
	}

	// Verify all required WP/Woo extensions, OPcache hardening, WP-CLI, Composer, msmtp, and setfacl!
	res, err := execx.Run(ctx, execx.Options{Timeout: 30 * time.Second},
		"docker", "run", "--rm", "--entrypoint", "sh", art.ImageTag, "-c",
		"php -m && echo '---OPCACHE---' && php -i | grep -E 'opcache.validate_(permission|root)' && echo '---TOOLS---' && wp --version --allow-root && composer --version && msmtp --version | head -n 1 && setfacl --version",
	)
	if err != nil {
		t.Fatalf("verify container failed: %v\nstdout:\n%s\nstderr:\n%s", err, res.Stdout, res.Stderr)
	}
	out := res.Stdout
	for _, ext := range []string{
		"bcmath", "exif", "gd", "imagick", "intl", "mysqli",
		"Zend OPcache", "pdo_mysql", "redis", "soap", "zip",
		"opcache.validate_permission => On",
		"opcache.validate_root => On",
		"WP-CLI", "Composer version", "msmtp version", "setfacl",
	} {
		if !strings.Contains(out, ext) {
			t.Errorf("PHP 8.3 image missing expected extension/tool %q", ext)
		}
	}
}

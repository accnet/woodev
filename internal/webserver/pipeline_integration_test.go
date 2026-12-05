//go:build integration

package webserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return p
}

func randHex3() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func TestNginxApplyPipelineAndBrokenCustomConfRollbackRealContainer(t *testing.T) {
	ctx := context.Background()
	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}
	comp := docker.NewComposeRunner()

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	project := "woodev-test-gemini-web02-" + randHex3()
	httpPort := freePort(t)

	_ = os.MkdirAll(paths.ComposeDir(), 0o750)
	_ = os.MkdirAll(paths.NginxDir(), 0o755)
	_ = os.MkdirAll(paths.SitesDir(), 0o751)
	for _, slug := range []string{"site-a", "site-b"} {
		for _, sub := range []string{"public", "logs", "conf/nginx"} {
			_ = os.MkdirAll(filepath.Join(paths.SitesDir(), slug, sub), 0o750)
		}
		if err := fsutil.ApplySiteACL(ctx, filepath.Join(paths.SitesDir(), slug), os.Getuid(), 20001, fsutil.NginxAlpineUID); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(paths.SitesDir(), "site-a", "public", "index.html"), []byte("HELLO-SITE-A"), 0o644)
	_ = os.WriteFile(filepath.Join(paths.SitesDir(), "site-a", "conf", "nginx", "custom.conf"), []byte("# ok\n"), 0o644)
	_ = os.WriteFile(filepath.Join(paths.SitesDir(), "site-b", "conf", "nginx", "custom.conf"), []byte("unknown_user_directive broken_value;\n"), 0o644)

	_ = os.WriteFile(filepath.Join(paths.NginxDir(), "00-default.conf"),
		[]byte(fmt.Sprintf("server {\n  listen %d default_server;\n  listen [::]:%d default_server;\n  return 404 \"WooDev: no site configured for this host.\\n\";\n}\n", httpPort, httpPort)), 0o644)

	composeYAML := fmt.Sprintf(`name: %q
services:
  nginx:
    image: "nginx:1.27-alpine"
    labels:
      dev.woodev.managed: "true"
      dev.woodev.project: %q
      dev.woodev.service: "nginx"
    ports:
      - "127.0.0.1:%d:%d"
    volumes:
      - "%s:/etc/nginx/conf.d:ro"
      - "%s:/srv/sites"
`, project, project, httpPort, httpPort, paths.NginxDir(), paths.SitesDir())
	_ = os.WriteFile(paths.ComposeFile(), []byte(composeYAML), 0o640)
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = comp.Down(cleanCtx, project, paths.ComposeFile(), true)
	})

	if err := comp.Up(ctx, project, paths.ComposeFile(), false); err != nil {
		t.Fatalf("compose up: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	mgr := NewManager(paths, project, dock)

	getHost := func(host string) (int, string) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("HTTP GET %s: %v", host, err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}

	// 1. Apply valid site-a -> nginx -t + reload + probe PASS -> serves HELLO-SITE-A (200)
	if err := mgr.ApplyVhost(ctx, VhostSpec{
		Slug: "site-a", Name: "Site A", Domain: "site-a.localhost", RuntimeID: "php-8.3", HTTPPort: httpPort, Enabled: true,
	}); err != nil {
		t.Fatalf("ApplyVhost site-a: %v", err)
	}
	code, body := getHost("site-a.localhost")
	if code != 200 || !strings.Contains(body, "HELLO-SITE-A") {
		t.Fatalf("site-a response = %d %q, want 200 HELLO-SITE-A", code, body)
	}

	// 2. Apply site-b with broken user custom.conf -> fails with exact directive error, rolls back site-b.conf, site-a STILL serves 200!
	err := mgr.ApplyVhost(ctx, VhostSpec{
		Slug: "site-b", Name: "Site B", Domain: "site-b.localhost", RuntimeID: "php-8.3", HTTPPort: httpPort, Enabled: true,
	})
	if err == nil || !strings.Contains(err.Error(), "unknown_user_directive") {
		t.Fatalf("expected custom.conf syntax error, got %v", err)
	}
	if mgr.VhostExists("site-b") {
		t.Error("broken site-b.conf was not removed on rollback")
	}
	code2, body2 := getHost("site-a.localhost")
	if code2 != 200 || !strings.Contains(body2, "HELLO-SITE-A") {
		t.Fatalf("site-a disrupted after site-b failure: %d %q", code2, body2)
	}

	// 3. Switch site-a to disabled -> serves 503 Site Disabled
	if err := mgr.ApplyVhost(ctx, VhostSpec{
		Slug: "site-a", Name: "Site A", Domain: "site-a.localhost", HTTPPort: httpPort, Enabled: false,
	}); err != nil {
		t.Fatalf("ApplyVhost site-a disabled: %v", err)
	}
	code3, body3 := getHost("site-a.localhost")
	if code3 != 503 || !strings.Contains(body3, "Site Disabled") {
		t.Fatalf("disabled site-a response = %d %q, want 503 Site Disabled", code3, body3)
	}

	// 4. RemoveVhost removes site-a.conf cleanly
	if err := mgr.RemoveVhost(ctx, "site-a"); err != nil {
		t.Fatalf("RemoveVhost: %v", err)
	}
	if mgr.VhostExists("site-a") {
		t.Error("site-a.conf still exists after RemoveVhost")
	}
}

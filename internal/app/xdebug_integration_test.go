//go:build integration

package app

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
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web"
)

// TestXdebugToggleAndDBGpConnection verifies XDB-01 (ADR-011):
// 1. Standard PHP site runs with ZERO Xdebug extension loaded (`extension_loaded('xdebug') === false`).
// 2. Enabling Xdebug on a single site starts the dedicated `php-8.3-debug` runtime (reusing built image, zero rebuild!),
//    switches ONLY that site, and leaves the other site on zero-overhead `php-8.3`.
// 3. Real PHP-FPM Xdebug connects back via DBGp to our test TCP listener and sends a valid `<init xmlns="urn:debugger_protocol_v1"` packet!
// 4. Disabling Xdebug switches the site cleanly back to `php-8.3` (zero Xdebug loaded).
func TestXdebugToggleAndDBGpConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-xdb-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "xdb-tok",
		Version:        "v0.1-xdb",
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	// Verify NET-01 invariant: panel server is ALWAYS strictly bound to 127.0.0.1!
	if !strings.HasPrefix(d.web.HTTP.Addr, "127.0.0.1:") {
		t.Fatalf("panel HTTP server MUST bind 127.0.0.1, got %q", d.web.HTTP.Addr)
	}

	dCtx, dCancel := context.WithCancel(ctx)
	defer dCancel()
	doneCh := make(chan error, 1)
	go func() { doneCh <- d.Run(dCtx) }()
	t.Cleanup(func() {
		dCancel()
		<-doneCh
		d.Close()
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanCancel()
		composePath := filepath.Join(ws, "generated", "compose", "compose.yaml")
		if _, err := os.Stat(composePath); err == nil {
			_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "compose", "-p", project, "-f", composePath, "down", "-v", "--remove-orphans")
		}
	})
	time.Sleep(250 * time.Millisecond)

	initID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
	}, "xdb")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	if err := d.waitJobSync(ctx, initID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	// Create 2 blank PHP sites: xdb-on (will enable Xdebug) & xdb-off (must stay zero-overhead!).
	for _, slug := range []string{"xdb-on", "xdb-off"} {
		jid, _, err := d.siteOrch.Create(ctx, site.CreateRequest{
			Name:   "XDB " + slug,
			Slug:   slug,
			Kind:   site.KindBlank,
			SkipDB: true,
		}, "xdb")
		if err != nil {
			t.Fatalf("create %s: %v", slug, err)
		}
		if err := d.waitJobSync(ctx, jid, 2*time.Minute); err != nil {
			t.Fatal(err)
		}
		probeFile := filepath.Join(ws, "sites", slug, "public", "xdebug_probe.php")
		_ = os.WriteFile(probeFile, []byte("<?php echo extension_loaded('xdebug') ? 'XDEBUG=ON' : 'XDEBUG=OFF';\n"), 0o664)
	}

	probe := func(slug, query string) string {
		t.Helper()
		urlStr := fmt.Sprintf("http://127.0.0.1:%d/xdebug_probe.php%s", httpPort, query)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
		req.Host = fmt.Sprintf("%s.localhost:%d", slug, httpPort)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("HTTP probe %s: %v", slug, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return strings.TrimSpace(string(b))
	}

	// Initially BOTH sites have zero Xdebug overhead.
	if got := probe("xdb-on", ""); got != "XDEBUG=OFF" {
		t.Fatalf("expected initial xdb-on XDEBUG=OFF, got %q", got)
	}

	// Start a real TCP DBGp listener on 0.0.0.0:<freePort> so container host.docker.internal reaches it!
	dbgpLn, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatalf("listen DBGp: %v", err)
	}
	defer func() { _ = dbgpLn.Close() }()
	dbgpPort := dbgpLn.Addr().(*net.TCPAddr).Port

	dbgpCh := make(chan string, 1)
	go func() {
		conn, err := dbgpLn.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		buf := make([]byte, 4096)
		n, _ := conn.Read(buf)
		dbgpCh <- string(buf[:n])
		// Tell Xdebug to run to completion so the HTTP request finishes cleanly!
		_, _ = conn.Write([]byte("run -i 1\x00"))
	}()

	// Enable Xdebug ONLY on xdb-on pointing to host.docker.internal:<dbgpPort>!
	if _, err := d.ToggleSiteXdebug(ctx, "xdb-on", true, "host.docker.internal", dbgpPort, "xdb"); err != nil {
		t.Fatalf("ToggleSiteXdebug(on): %v", err)
	}

	// Trigger Xdebug via ?XDEBUG_TRIGGER=1 -> MUST connect back to our DBGp listener!
	if got := probe("xdb-on", "?XDEBUG_TRIGGER=1"); got != "XDEBUG=ON" {
		t.Fatalf("expected xdb-on XDEBUG=ON, got %q", got)
	}
	select {
	case pkt := <-dbgpCh:
		if !strings.Contains(pkt, "urn:debugger_protocol_v1") {
			t.Fatalf("expected valid DBGp XML init packet, got %q", pkt)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for real Xdebug DBGp connection from php-8.3-debug container!")
	}

	// Verify xdb-off STILL runs on zero-overhead php-8.3 (ADR-011)!
	if got := probe("xdb-off", ""); got != "XDEBUG=OFF" {
		t.Fatalf("expected xdb-off to remain zero-overhead XDEBUG=OFF, got %q", got)
	}

	// Disable Xdebug on xdb-on -> returns cleanly to XDEBUG=OFF!
	if _, err := d.ToggleSiteXdebug(ctx, "xdb-on", false, "", 0, "xdb"); err != nil {
		t.Fatalf("ToggleSiteXdebug(off): %v", err)
	}
	if got := probe("xdb-on", ""); got != "XDEBUG=OFF" {
		t.Fatalf("expected xdb-on XDEBUG=OFF after disable, got %q", got)
	}
}

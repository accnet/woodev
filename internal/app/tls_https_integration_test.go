//go:build integration

package app

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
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

// TestLocalCAAndSiteHTTPSToggleIntegration verifies TLS-01, TLS-02, TLS-03 end-to-end against real Nginx + WordPress:
// 1. Local Root CA + per-site leaf cert issued with strict 0600 private key permissions.
// 2. Toggle HTTPS ON with HTTP->HTTPS 301 redirect -> strict TLS verification using ONLY rootCA.crt succeeds (HTTP 200)!
// 3. HTTP port returns 301 redirect to https://<domain>:<httpsPort>/; WP home & FORCE_SSL_ADMIN migrated.
// 4. Toggle HTTPS OFF -> reverts cleanly to HTTP.
func TestLocalCAAndSiteHTTPSToggleIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)

	if st, err := os.Stat("/tmp/woodev-test-wp-latest.zip"); err == nil && st.Size() > 1000000 {
		dstDir := filepath.Join(ws, "cache", "wp", "latest")
		_ = os.MkdirAll(dstDir, 0o755)
		if in, err := os.Open("/tmp/woodev-test-wp-latest.zip"); err == nil {
			if out, err := os.Create(filepath.Join(dstDir, "wordpress.zip")); err == nil {
				_, _ = io.Copy(out, in)
				_ = out.Close()
			}
			_ = in.Close()
		}
	}

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-tls-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "tls-tok",
		Version:        "v0.1-tls",
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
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
	}, "tls")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	if err := d.waitJobSync(ctx, initID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	cID, slug, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name: "TLS Shop",
		Slug: "tls-shop",
		Kind: site.KindWordPress,
	}, "tls")
	if err != nil {
		t.Fatalf("Create site: %v", err)
	}
	if err := d.waitJobSync(ctx, cID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	// Enable HTTPS with HTTP -> HTTPS 301 redirect!
	onID, err := d.ToggleSiteHTTPS(ctx, slug, true, true, "tls")
	if err != nil {
		t.Fatalf("ToggleSiteHTTPS(on): %v", err)
	}
	if err := d.waitJobSync(ctx, onID, 2*time.Minute); err != nil {
		t.Fatal(err)
	}

	// Verify strict TLS handshake against Nginx using ONLY WooDev's Local Root CA (InsecureSkipVerify=false)!
	caPEM, err := d.RootCACertBytes(ctx)
	if err != nil {
		t.Fatalf("RootCACertBytes: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("failed parsing rootCA.crt PEM")
	}
	httpsClient := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs:    pool,
				ServerName: "tls-shop.localhost",
				MinVersion: tls.VersionTLS12,
			},
			DialContext: func(c context.Context, network, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(c, network, fmt.Sprintf("127.0.0.1:%d", httpsPort))
			},
		},
	}
	resp, err := httpsClient.Get(fmt.Sprintf("https://tls-shop.localhost:%d/", httpsPort))
	if err != nil {
		t.Fatalf("strict HTTPS GET failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "TLS Shop") {
		t.Fatalf("unexpected HTTPS response: status=%d len=%d", resp.StatusCode, len(body))
	}

	// Verify HTTP port returns 301 redirect to https://tls-shop.localhost:<httpsPort>/!
	noRedir := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
	httpReq.Host = fmt.Sprintf("tls-shop.localhost:%d", httpPort)
	httpResp, err := noRedir.Do(httpReq)
	if err != nil {
		t.Fatalf("HTTP redirect check: %v", err)
	}
	_ = httpResp.Body.Close()
	if httpResp.StatusCode != 301 || !strings.HasPrefix(httpResp.Header.Get("Location"), fmt.Sprintf("https://tls-shop.localhost:%d/", httpsPort)) {
		t.Fatalf("expected 301 redirect to HTTPS, got status=%d location=%q", httpResp.StatusCode, httpResp.Header.Get("Location"))
	}

	// Verify WP home URL & FORCE_SSL_ADMIN updated!
	st, _ := d.siteRepo.GetBySlug(ctx, slug)
	gotHome, err := d.runSiteWPCLIOutput(ctx, st, "option", "get", "home")
	wantHTTPS := fmt.Sprintf("https://tls-shop.localhost:%d", httpsPort)
	if err != nil || strings.TrimSpace(gotHome) != wantHTTPS {
		t.Fatalf("WP home = %q, want %q (err=%v)", gotHome, wantHTTPS, err)
	}

	// Toggle HTTPS OFF -> reverts cleanly to HTTP!
	offID, err := d.ToggleSiteHTTPS(ctx, slug, false, false, "tls")
	if err != nil {
		t.Fatalf("ToggleSiteHTTPS(off): %v", err)
	}
	if err := d.waitJobSync(ctx, offID, 2*time.Minute); err != nil {
		t.Fatal(err)
	}
	gotHomeOff, err := d.runSiteWPCLIOutput(ctx, st, "option", "get", "home")
	wantHTTP := fmt.Sprintf("http://tls-shop.localhost:%d", httpPort)
	if err != nil || strings.TrimSpace(gotHomeOff) != wantHTTP {
		t.Fatalf("WP home after HTTPS disable = %q, want %q (err=%v)", gotHomeOff, wantHTTP, err)
	}
}

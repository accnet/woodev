//go:build integration

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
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

// TestHardeningDriftStatsRecoveryAndPortMigration verifies HRD-01, HRD-02, HRD-03, and HRD-04 end-to-end against real containers:
// 1. HRD-01: Drift detection on modified compose.yaml & missing Nginx vhost -> RepairDrift restores 0 drift.
// 2. HRD-03: Sparse CPU/RAM monitoring reports live Memory > 0 for running managed services.
// 3. HRD-02: Stopping a desired service triggers DetectServiceRecoveryAlerts with guided recovery.
// 4. HRD-04: Safe port migration with existing WP site -> pre-migration DB backup -> WP search-replace -> Nginx on new port serves HTTP 200!
func TestHardeningDriftStatsRecoveryAndPortMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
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
	project := "woodev-test-gemini-hrd-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)
	newHTTPPort := freeLoopbackPort(t)
	newHTTPSPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "hrd-tok",
		Version:        "v0.1-hrd",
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
	}, "hrd")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	if err := d.waitJobSync(ctx, initID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	cID, slug, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name: "Hardening WP",
		Slug: "hrd-wp",
		Kind: site.KindWordPress,
	}, "hrd")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	if err := d.waitJobSync(ctx, cID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	// === 1. HRD-01: Drift Detection & Repair ===
	// Introduce deliberate drift in compose.yaml and site Nginx vhost!
	if err := os.WriteFile(d.cfg.Paths.ComposeFile(), []byte("# drifted compose\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	vhostPath := filepath.Join(ws, "generated", "nginx", slug+".conf")
	_ = os.Remove(vhostPath)

	drifted, err := d.DetectDrift(ctx)
	if err != nil || len(drifted) < 2 {
		t.Fatalf("expected >=2 drifted items (compose + vhost), got %+v (err=%v)", drifted, err)
	}
	repID, err := d.RepairDrift(ctx, "hrd")
	if err != nil {
		t.Fatalf("RepairDrift: %v", err)
	}
	if err := d.waitJobSync(ctx, repID, 2*time.Minute); err != nil {
		t.Fatal(err)
	}
	afterRepair, err := d.DetectDrift(ctx)
	if err != nil || len(afterRepair) != 0 {
		t.Fatalf("expected 0 drift after RepairDrift, got %+v (err=%v)", afterRepair, err)
	}

	// === 2. HRD-03: CPU/RAM Stats Sampling ===
	stats := d.SampleServiceStats(ctx)
	if len(stats) < 3 {
		t.Fatalf("expected live CPU/RAM stats for running services, got %+v", stats)
	}
	if st, ok := stats["nginx"]; !ok || st.MemBytes == 0 || st.Display == "" {
		t.Fatalf("expected valid nginx CPU/RAM stat, got %+v", st)
	}

	// === 3. HRD-02: Service Recovery Detection ===
	// Stop mailpit directly while stack desired state is running -> DetectServiceRecoveryAlerts flags it!
	if err := d.compose.Stop(ctx, project, d.cfg.Paths.ComposeFile(), "mailpit"); err != nil {
		t.Fatalf("stop mailpit: %v", err)
	}
	_ = d.watcher.Refresh(ctx)
	alerts := d.DetectServiceRecoveryAlerts(ctx)
	foundMailpit := false
	for _, a := range alerts {
		if a.Service == "mailpit" && a.Guidance != "" {
			foundMailpit = true
		}
	}
	if !foundMailpit {
		t.Fatalf("expected recovery alert for stopped mailpit, got %+v", alerts)
	}
	// Recover via RepairDrift!
	recID, err := d.RepairDrift(ctx, "hrd")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.waitJobSync(ctx, recID, 2*time.Minute); err != nil {
		t.Fatal(err)
	}

	// === 4. HRD-04: Safe Port Change Migration with Live WP Site ===
	migID, err := d.MigratePorts(ctx, newHTTPPort, newHTTPSPort, mailpitPort, "hrd")
	if err != nil {
		t.Fatalf("MigratePorts: %v", err)
	}
	if err := d.waitJobSync(ctx, migID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	// Verify pre-port-migrate DB backup exists!
	bkps, err := d.ListBackups(ctx, slug)
	if err != nil || len(bkps) == 0 {
		t.Fatalf("expected pre-port-migrate DB backup saved, got %d (err=%v)", len(bkps), err)
	}
	// Verify WordPress home URL migrated to newHTTPPort!
	siteRow, _ := d.siteRepo.GetBySlug(ctx, slug)
	gotHome, err := d.runSiteWPCLIOutput(ctx, siteRow, "option", "get", "home")
	wantHome := fmt.Sprintf("http://%s:%d", siteRow.Domain, newHTTPPort)
	if err != nil || strings.TrimSpace(gotHome) != wantHome {
		t.Fatalf("WP home after port migration = %q, want %q (err=%v)", gotHome, wantHome, err)
	}
	// Verify live HTTP 200 on newHTTPPort!
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", newHTTPPort), nil)
	req.Host = fmt.Sprintf("%s:%d", siteRow.Domain, newHTTPPort)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP GET on migrated port %d: %v", newHTTPPort, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Hardening WP") {
		t.Fatalf("migrated port HTTP status=%d len=%d", resp.StatusCode, len(body))
	}
}

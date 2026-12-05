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
	"sort"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/database"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web"
)

// TestV1ResourceBenchmarkAndLatency runs HRD-07 real measurements against the v1.0 shared LEMP stack:
// 1. Idle shared stack RAM (0 sites) across all 5 containers.
// 2. Site creation time (WP site).
// 3. Warm HTTP response latency (p50 & p95 over 20 requests to live WP site).
// 4. Shared stack RAM with 5 active sites (1 WP + 4 Blank PHP pools) proving ondemand memory efficiency!
func TestV1ResourceBenchmarkAndLatency(t *testing.T) {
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
	project := "woodev-test-gemini-bench-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "bench-tok",
		Version:        "v1.0.0-bench",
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

	tInitStart := time.Now()
	initID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
	}, "bench")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	if err := d.waitJobSync(ctx, initID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	initDur := time.Since(tInitStart)

	// Measure idle stack RAM (0 sites).
	_ = d.watcher.Refresh(ctx)
	idleStats := d.SampleServiceStats(ctx)
	var idleTotal uint64
	for name, st := range idleStats {
		idleTotal += st.MemBytes
		t.Logf("[BENCH-IDLE]  %-10s %s", name, st.Display)
	}
	t.Logf("[BENCH-IDLE]  TOTAL_RAM=%s STACK_INIT=%s", database.FormatBytes(int64(idleTotal)), initDur.Round(time.Millisecond))

	// Measure WP site creation time.
	tWPStart := time.Now()
	wpID, wpSlug, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name: "Bench WP",
		Slug: "bench-wp",
		Kind: site.KindWordPress,
	}, "bench")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.waitJobSync(ctx, wpID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	wpCreateDur := time.Since(tWPStart)
	t.Logf("[BENCH-CREATE] WP_SITE_CREATE=%s", wpCreateDur.Round(time.Millisecond))

	// Warm-up + measure 20 warm HTTP requests to WP homepage.
	doGet := func() time.Duration {
		t0 := time.Now()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
		req.Host = fmt.Sprintf("%s.localhost:%d", wpSlug, httpPort)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("HTTP GET bench-wp: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("unexpected status %d", resp.StatusCode)
		}
		return time.Since(t0)
	}
	_ = doGet() // cold warmup
	latencies := make([]time.Duration, 20)
	for i := 0; i < 20; i++ {
		latencies[i] = doGet()
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p50 := latencies[10]
	p95 := latencies[19]
	t.Logf("[BENCH-HTTP]   WARM_WP_P50=%s WARM_WP_P95=%s (n=20)", p50.Round(time.Microsecond), p95.Round(time.Microsecond))

	// Provision 4 additional sites (total 5 sites on shared stack) and re-measure total RAM!
	for i := 2; i <= 5; i++ {
		jid, _, err := d.siteOrch.Create(ctx, site.CreateRequest{
			Name:   fmt.Sprintf("Bench Site %d", i),
			Slug:   fmt.Sprintf("bench-s%d", i),
			Kind:   site.KindBlank,
			SkipDB: true,
		}, "bench")
		if err != nil {
			t.Fatal(err)
		}
		if err := d.waitJobSync(ctx, jid, 2*time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	// Bust 5s cache by waiting 5.1s or clearing statsAt directly.
	d.statsMu.Lock()
	d.statsAt = time.Time{}
	d.statsMu.Unlock()
	fiveStats := d.SampleServiceStats(ctx)
	var fiveTotal uint64
	for name, st := range fiveStats {
		fiveTotal += st.MemBytes
		t.Logf("[BENCH-5SITE] %-10s %s", name, st.Display)
	}
	t.Logf("[BENCH-5SITE] TOTAL_RAM=%s (5 active sites on shared LEMP)", database.FormatBytes(int64(fiveTotal)))
}

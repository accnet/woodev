//go:build integration

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web"
)

func TestPoolSlowlogCapturedAndStreamedViaLogSources(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-rt14-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "rt14-tok",
		Version:        "v0.1-rt14",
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

	// 1. Init stack & create site.
	initID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
		AutoStart:        false,
	}, "rt14")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	waitJobDone(t, ctx, d, initID, 3*time.Minute)

	siteJobID, _, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name:         "Slow Site",
		Slug:         "slow-site",
		Kind:         site.KindBlank,
		DomainSuffix: ".localhost",
		RuntimeID:    "php-8.3",
	}, "rt14")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitJobDone(t, ctx, d, jobs.JobID(siteJobID), 60*time.Second)

	// 2. Enable slowlog with 1s threshold.
	ps := runtime.DefaultPoolSettings()
	ps.SlowlogEnabled = true
	ps.SlowlogTimeout = "1s"
	updID, err := d.UpdateSitePHPSettings(ctx, "slow-site", ps, "rt14")
	if err != nil {
		t.Fatalf("UpdateSitePHPSettings: %v", err)
	}
	waitJobDone(t, ctx, d, updID, 60*time.Second)

	// 3. Verify `site:slow-site:php-slow` is registered in LogSources.
	sources, err := d.ListLogSources(ctx, "slow-site")
	if err != nil {
		t.Fatalf("ListLogSources: %v", err)
	}
	foundSlow := false
	for _, s := range sources {
		if s.ID == "site:slow-site:php-slow" {
			foundSlow = true
			break
		}
	}
	if !foundSlow {
		t.Fatalf("expected site:slow-site:php-slow in log sources, got %+v", sources)
	}

	// 4. Trigger a 2-second PHP request -> PHP-FPM writes real stack trace to sites/slow-site/logs/php-slow.log!
	slowPHP := filepath.Join(ws, "sites", "slow-site", "public", "slow.php")
	if err := os.WriteFile(slowPHP, []byte("<?php sleep(2); echo 'done';"), 0o644); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/slow.php", httpPort), nil)
	req.Host = fmt.Sprintf("slow-site.localhost:%d", httpPort)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("GET slow.php: %v", err)
	}
	_ = resp.Body.Close()
	time.Sleep(250 * time.Millisecond)

	// 5. Stream `site:slow-site:php-slow` via logs.Service and verify the slowlog trace (`slow.php` / `sleep`) appears!
	var lines []string
	if err := d.StreamLogs(ctx, "site:slow-site:php-slow", logs.Filter{Tail: 50}, func(e logs.LogEntry) error {
		lines = append(lines, e.Text)
		return nil
	}); err != nil {
		t.Fatalf("StreamLogs(php-slow): %v", err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "slow.php") && !strings.Contains(joined, "sleep()") {
		t.Fatalf("expected PHP-FPM slowlog trace containing slow.php/sleep(), got:\n%s", joined)
	}
}

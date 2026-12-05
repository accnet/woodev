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
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web"
)

func TestRuntimeAndSitePoolSettingsLiveEffectInFPM(t *testing.T) {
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
	project := "woodev-test-gemini-rt12-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "rt12-tok",
		Version:        "v0.1-rt12",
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

	// 1. Start default stack (php-8.3) and create a site.
	initID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
		AutoStart:        false,
	}, "rt12")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	waitJobDone(t, ctx, d, initID, 3*time.Minute)

	siteJobID, _, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name:         "Tuned Site",
		Slug:         "tuned-site",
		Kind:         site.KindBlank,
		DomainSuffix: ".localhost",
		RuntimeID:    "php-8.3",
	}, "rt12")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitJobDone(t, ctx, d, jobs.JobID(siteJobID), 60*time.Second)

	// Write a probe script returning active pool INI + OPcache + extension state.
	probePath := filepath.Join(ws, "sites", "tuned-site", "public", "ini.php")
	probeCode := `<?php
echo json_encode([
  'memory_limit' => ini_get('memory_limit'),
  'upload_max_filesize' => ini_get('upload_max_filesize'),
  'max_execution_time' => ini_get('max_execution_time'),
  'opcache_mem' => ini_get('opcache.memory_consumption'),
  'soap' => extension_loaded('soap'),
]);`
	if err := os.WriteFile(probePath, []byte(probeCode), 0o644); err != nil {
		t.Fatal(err)
	}

	fetchProbe := func() string {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/ini.php", httpPort), nil)
		req.Host = fmt.Sprintf("tuned-site.localhost:%d", httpPort)
		resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("GET ini.php: %v", err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET ini.php HTTP %d: %s", resp.StatusCode, string(b))
		}
		return string(b)
	}

	// 2. Update site-level PHP pool settings -> verify live effect in PHP-FPM pool!
	ps := runtime.DefaultPoolSettings()
	ps.MemoryLimit = "512M"
	ps.UploadMaxFilesize = "128M"
	ps.PostMaxSize = "128M"
	ps.MaxExecutionTime = 240
	ps.PM = "dynamic"
	ps.MaxChildren = 6
	psJobID, err := d.UpdateSitePHPSettings(ctx, "tuned-site", ps, "rt12")
	if err != nil {
		t.Fatalf("UpdateSitePHPSettings: %v", err)
	}
	waitJobDone(t, ctx, d, psJobID, 60*time.Second)

	gotSite := fetchProbe()
	for _, want := range []string{`"memory_limit":"512M"`, `"upload_max_filesize":"128M"`, `"max_execution_time":"240"`, `"soap":true`} {
		if !strings.Contains(gotSite, want) {
			t.Fatalf("pool probe missing %s; got %s", want, gotSite)
		}
	}

	// 3. Update runtime-level settings (opcache memory 256MB, disable soap) -> verify live effect in php-8.3!
	rtSet := runtime.DefaultRuntimeSettings()
	rtSet.OPcacheMemoryMB = 256
	rtSet.DisabledExtensions = []string{"soap"}
	rtJobID, err := d.UpdateRuntimeSettings(ctx, "php-8.3", rtSet, "rt12")
	if err != nil {
		t.Fatalf("UpdateRuntimeSettings: %v", err)
	}
	waitJobDone(t, ctx, d, rtJobID, 90*time.Second)

	gotRT := fetchProbe()
	for _, want := range []string{`"opcache_mem":"256"`, `"soap":false`} {
		if !strings.Contains(gotRT, want) {
			t.Fatalf("runtime settings probe missing %s; got %s", want, gotRT)
		}
	}
}

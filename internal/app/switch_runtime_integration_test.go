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
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web"
)

func TestSwitchSitePHPRuntimeRoundTripAndNeighborIsolation(t *testing.T) {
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
	project := "woodev-test-gemini-rt11-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "rt11-tok",
		Version:        "v0.1-rt11",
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

	// 1. Start default stack (php-8.3) and install cached php-8.2.
	initID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
		AutoStart:        false,
	}, "rt11")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	waitJobDone(t, ctx, d, initID, 3*time.Minute)

	instID, err := d.InstallRuntime(ctx, "8.2", "rt11")
	if err != nil {
		t.Fatalf("InstallRuntime(8.2): %v", err)
	}
	waitJobDone(t, ctx, d, instID, 4*time.Minute)

	// 2. Create two sites on php-8.3: `site-a` (will switch) and `site-b` (control neighbor).
	for _, slug := range []string{"site-a", "site-b"} {
		jid, _, err := d.siteOrch.Create(ctx, site.CreateRequest{
			Name:         "Site " + slug,
			Slug:         slug,
			Kind:         site.KindBlank,
			DomainSuffix: ".localhost",
			RuntimeID:    "php-8.3",
		}, "rt11")
		if err != nil {
			t.Fatalf("Create(%s): %v", slug, err)
		}
		waitJobDone(t, ctx, d, jobs.JobID(jid), 60*time.Second)
		probe := filepath.Join(ws, "sites", slug, "public", "ver.php")
		if err := os.WriteFile(probe, []byte("<?php echo PHP_MAJOR_VERSION.'.'.PHP_MINOR_VERSION;"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	markerPath := filepath.Join(ws, "sites", "site-a", "public", "keep-data.txt")
	if err := os.WriteFile(markerPath, []byte("untouched-across-switch"), 0o644); err != nil {
		t.Fatal(err)
	}

	probePHP := func(slug string) string {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/ver.php", httpPort), nil)
		req.Host = fmt.Sprintf("%s.localhost:%d", slug, httpPort)
		resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("GET %s/ver.php: %v", slug, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s/ver.php HTTP %d: %s", slug, resp.StatusCode, string(b))
		}
		return strings.TrimSpace(string(b))
	}

	if v := probePHP("site-a"); v != "8.3" {
		t.Fatalf("site-a initial PHP = %q, want 8.3", v)
	}
	if v := probePHP("site-b"); v != "8.3" {
		t.Fatalf("site-b initial PHP = %q, want 8.3", v)
	}

	// 3. Switch site-a: php-8.3 -> php-8.2!
	sw1, err := d.SwitchSiteRuntime(ctx, "site-a", "8.2", "rt11")
	if err != nil {
		t.Fatalf("SwitchSiteRuntime(8.2): %v", err)
	}
	waitJobDone(t, ctx, d, sw1, 60*time.Second)

	if v := probePHP("site-a"); v != "8.2" {
		t.Fatalf("site-a after switch to 8.2 = %q, want 8.2", v)
	}
	if v := probePHP("site-b"); v != "8.3" {
		t.Fatalf("control neighbor site-b affected! PHP = %q, want 8.3", v)
	}
	// Old pool file on php-8.3 must be removed cleanly!
	oldPool := filepath.Join(ws, "generated", "php", "php-8.3", "pools", "site-a.conf")
	if _, err := os.Stat(oldPool); !os.IsNotExist(err) {
		t.Fatalf("expected old pool %s removed, stat err=%v", oldPool, err)
	}

	// 4. Switch site-a back: php-8.2 -> php-8.3!
	sw2, err := d.SwitchSiteRuntime(ctx, "site-a", "php-8.3", "rt11")
	if err != nil {
		t.Fatalf("SwitchSiteRuntime(php-8.3): %v", err)
	}
	waitJobDone(t, ctx, d, sw2, 60*time.Second)

	if v := probePHP("site-a"); v != "8.3" {
		t.Fatalf("site-a after switch back to 8.3 = %q, want 8.3", v)
	}
	if v := probePHP("site-b"); v != "8.3" {
		t.Fatalf("control neighbor site-b PHP = %q, want 8.3", v)
	}
	// Verify site data is 100% untouched.
	gotMarker, err := os.ReadFile(markerPath)
	if err != nil || string(gotMarker) != "untouched-across-switch" {
		t.Fatalf("site data damaged across switch: err=%v data=%q", err, string(gotMarker))
	}
}

//go:build integration

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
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

func TestMultiRuntimeInstallUseAndRemoveRealStack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-rt10-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "rt10-tok",
		Version:        "v0.1-rt10",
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

	// 1. Start default stack with php-8.3.
	initID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
		AutoStart:        false,
	}, "rt10")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	waitJobDone(t, ctx, d, initID, 3*time.Minute)

	// Capture php-8.3 image tag before installing php-8.2 so we verify it is untouched on remove.
	rtsBefore, err := d.ListRuntimes(ctx)
	if err != nil || len(rtsBefore) != 1 {
		t.Fatalf("ListRuntimes initial: %+v err=%v", rtsBefore, err)
	}
	php83Image := rtsBefore[0].ImageTag

	// 2. Install 2nd PHP runtime: php-8.2!
	instID, err := d.InstallRuntime(ctx, "8.2", "rt10")
	if err != nil {
		t.Fatalf("InstallRuntime(8.2): %v", err)
	}
	waitJobDone(t, ctx, d, instID, 10*time.Minute)

	rtsAfter, err := d.ListRuntimes(ctx)
	if err != nil || len(rtsAfter) != 2 {
		t.Fatalf("expected 2 runtimes installed, got %+v (err=%v)", rtsAfter, err)
	}

	// 3. Create a blank PHP site on php-8.2 and verify PHP_MAJOR_VERSION.PHP_MINOR_VERSION == "8.2"!
	siteJobID, _, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name:         "Site PHP 82",
		Slug:         "site-php82",
		Kind:         site.KindBlank,
		DomainSuffix: ".localhost",
		RuntimeID:    "php-8.2",
	}, "rt10")
	if err != nil {
		t.Fatalf("Create site on php-8.2: %v", err)
	}
	waitJobDone(t, ctx, d, jobs.JobID(siteJobID), 90*time.Second)

	// Write php version probe script.
	probePath := filepath.Join(ws, "sites", "site-php82", "public", "ver.php")
	if err := os.WriteFile(probePath, []byte("<?php echo PHP_MAJOR_VERSION . '.' . PHP_MINOR_VERSION;"), 0o644); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/ver.php", httpPort), nil)
	req.Host = fmt.Sprintf("site-php82.localhost:%d", httpPort)
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("HTTP probe site-php82: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "8.2" {
		t.Fatalf("expected PHP 8.2 response, got HTTP %d body=%q", resp.StatusCode, string(body))
	}

	// 4. Attempting to remove php-8.2 while site-php82 uses it MUST fail with ErrPrecondition!
	if _, err := d.RemoveRuntime(ctx, "php-8.2", "rt10"); !errors.Is(err, core.ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition removing busy php-8.2, got %v", err)
	}

	// 5. Delete site-php82, then remove php-8.2 -> succeeds & leaves php-8.3 container + image intact!
	delJobID, err := d.siteOrch.Delete(ctx, "site-php82", false, "rt10")
	if err != nil {
		t.Fatalf("Delete site-php82: %v", err)
	}
	waitJobDone(t, ctx, d, delJobID, 60*time.Second)

	remID, err := d.RemoveRuntime(ctx, "php-8.2", "rt10")
	if err != nil {
		t.Fatalf("RemoveRuntime(php-8.2): %v", err)
	}
	waitJobDone(t, ctx, d, remID, 90*time.Second)

	// Verify php-8.3 image still exists and php-8.2 container is gone.
	exists, err := dock.ImageExists(ctx, php83Image)
	if err != nil || !exists {
		t.Fatalf("php-8.3 image %s must NOT be deleted when removing php-8.2 (exists=%v err=%v)", php83Image, exists, err)
	}
	containers, err := dock.ListContainers(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range containers {
		if c.Labels[docker.ServiceLabelKey] == "php-8.2" {
			t.Fatalf("expected php-8.2 container removed, still found %+v", c)
		}
	}
}

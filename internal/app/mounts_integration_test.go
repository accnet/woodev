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
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/mounts"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web"
)

// TestExternalMountsMultiSiteAndMissingSourceSafety verifies MNT-01..MNT-03 against real containers:
// 1. Mount 1 external host directory into 2 independent sites simultaneously (ro & live edit reflection!).
// 2. Detaching / deleting site A NEVER deletes or alters the host repository!
// 3. Removing the host directory ("source mount bị mất") is detected as SourceMissing=true AND does NOT crash stack compose!
func TestExternalMountsMultiSiteAndMissingSourceSafety(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)

	// Host repository STRICTLY outside WooDev workspace.
	extParent := t.TempDir()
	_ = os.Chmod(extParent, 0o711)
	repoDir := filepath.Join(extParent, "shared-woo-plugin")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pluginFile := filepath.Join(repoDir, "hello.php")
	if err := os.WriteFile(pluginFile, []byte("<?php echo 'SHARED-REPO-V1';\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-mnt-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "mnt-tok",
		Version:        "v0.1-mnt",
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
	}, "mnt")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	if err := d.waitJobSync(ctx, initID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	// Create 2 blank PHP sites (fast, real Nginx + PHP-FPM with open_basedir + ADR-004).
	for _, slug := range []string{"mnt-a", "mnt-b"} {
		jid, _, err := d.siteOrch.Create(ctx, site.CreateRequest{
			Name:   "Mount " + slug,
			Slug:   slug,
			Kind:   site.KindBlank,
			SkipDB: true,
		}, "mnt")
		if err != nil {
			t.Fatalf("create %s: %v", slug, err)
		}
		if err := d.waitJobSync(ctx, jid, 2*time.Minute); err != nil {
			t.Fatal(err)
		}
	}

	// Verify rw mode without ConfirmACL is rejected!
	if _, err := d.AttachSiteMount(ctx, mounts.AttachRequest{
		SiteSlug:   "mnt-a",
		HostPath:   repoDir,
		Kind:       mounts.KindPlugin,
		Mode:       mounts.ModeRW,
		ConfirmACL: false,
	}, "mnt"); err == nil {
		t.Fatal("expected rw mount without ConfirmACL to fail")
	}

	// Mount the SAME host repo into BOTH mnt-a and mnt-b!
	for _, slug := range []string{"mnt-a", "mnt-b"} {
		jid, err := d.AttachSiteMount(ctx, mounts.AttachRequest{
			SiteSlug:   slug,
			HostPath:   repoDir,
			Kind:       mounts.KindPlugin,
			Mode:       mounts.ModeRO,
			ConfirmACL: false,
		}, "mnt")
		if err != nil {
			t.Fatalf("AttachSiteMount(%s): %v", slug, err)
		}
		if err := d.waitJobSync(ctx, jid, 2*time.Minute); err != nil {
			t.Fatalf("wait AttachSiteMount(%s): %v", slug, err)
		}
	}

	fetch := func(slug string) string {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/wp-content/plugins/shared-woo-plugin/hello.php", httpPort), nil)
		req.Host = fmt.Sprintf("%s.localhost:%d", slug, httpPort)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("HTTP GET %s: %v", slug, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("HTTP %s status=%d body=%s", slug, resp.StatusCode, string(b))
		}
		return strings.TrimSpace(string(b))
	}

	// Both sites execute live PHP from the single mounted host repo!
	if got := fetch("mnt-a"); got != "SHARED-REPO-V1" {
		t.Fatalf("mnt-a got %q, want SHARED-REPO-V1", got)
	}
	if got := fetch("mnt-b"); got != "SHARED-REPO-V1" {
		t.Fatalf("mnt-b got %q, want SHARED-REPO-V1", got)
	}

	// Edit host repo file -> BOTH sites immediately reflect V2!
	if err := os.WriteFile(pluginFile, []byte("<?php echo 'SHARED-REPO-V2';\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := fetch("mnt-a"); got != "SHARED-REPO-V2" {
		t.Fatalf("mnt-a after edit got %q", got)
	}
	if got := fetch("mnt-b"); got != "SHARED-REPO-V2" {
		t.Fatalf("mnt-b after edit got %q", got)
	}

	// Detach from mnt-a -> mnt-a symlink gone, host repo UNTOUCHED, mnt-b still works!
	attsA, err := d.ListSiteMounts(ctx, "mnt-a")
	if err != nil || len(attsA) != 1 {
		t.Fatalf("expected 1 mount on mnt-a, got %d (err=%v)", len(attsA), err)
	}
	detID, err := d.DetachSiteMount(ctx, "mnt-a", attsA[0].MountID, "mnt")
	if err != nil {
		t.Fatalf("DetachSiteMount: %v", err)
	}
	if err := d.waitJobSync(ctx, detID, 2*time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pluginFile); err != nil {
		t.Fatalf("host repo file was touched after detach! err=%v", err)
	}
	if got := fetch("mnt-b"); got != "SHARED-REPO-V2" {
		t.Fatalf("mnt-b broke after detaching mnt-a: %q", got)
	}

	// Mandatory MNT-02 scenario: "source mount bị mất" (host repo deleted/moved on host).
	if err := fsutil.SafeRemoveAll(extParent, repoDir); err != nil {
		t.Fatal(err)
	}
	allMounts, err := d.ListMounts(ctx)
	if err != nil || len(allMounts) != 1 || !allMounts[0].SourceMissing {
		t.Fatalf("expected SourceMissing=true after host repo removed, got %+v (err=%v)", allMounts, err)
	}
	// Stack compose render MUST NOT crash when a registered host mount is missing!
	spec := d.buildCurrentSpec(ctx)
	if len(spec.ExternalMounts) != 0 {
		t.Fatalf("expected missing host mount omitted from active compose spec, got %+v", spec.ExternalMounts)
	}
	if _, err := d.stackMgr.ApplyCompose(ctx, spec); err != nil {
		t.Fatalf("stack ApplyCompose crashed when external mount disappeared: %v", err)
	}
}

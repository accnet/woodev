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

// TestSiteCloneEditAndBlankPHPIntegration verifies:
// - SITE-22: Blank PHP environment with SkipDB=true & generic PHP Nginx vhost (no WP rewrite -> 404 on missing path)
// - SITE-20: Clone WP site -> mutate clone DB & files -> source site 100% unchanged; external symlink referenced, not copied
// - SITE-21: Edit site display name, domain (pre-change backup + search-replace + vhost/alias), and WP_ENVIRONMENT_TYPE.
func TestSiteCloneEditAndBlankPHPIntegration(t *testing.T) {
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
	project := "woodev-test-gemini-s20-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "s20-tok",
		Version:        "v0.1-s20",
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
	}, "s20")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	if err := d.waitJobSync(ctx, initID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	// === 1. SITE-22: Two Blank PHP sites with SkipDB=true & generic PHP Nginx vhost ===
	for _, slug := range []string{"blank-one", "blank-two"} {
		jid, _, err := d.siteOrch.Create(ctx, site.CreateRequest{
			Name:   "Blank " + slug,
			Slug:   slug,
			Kind:   site.KindBlank,
			SkipDB: true,
		}, "s20")
		if err != nil {
			t.Fatalf("Create blank %s: %v", slug, err)
		}
		if err := d.waitJobSync(ctx, jid, 2*time.Minute); err != nil {
			t.Fatalf("wait blank %s: %v", slug, err)
		}
	}
	b1, err := d.siteRepo.GetBySlug(ctx, "blank-one")
	if err != nil || b1.HasDatabase() {
		t.Fatalf("expected blank-one HasDatabase()==false, got %+v (err=%v)", b1, err)
	}
	// Missing path on blank PHP vhost MUST return 404 (proves generic try_files $uri $uri/ =404, no WP rewrite!).
	req404, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/does-not-exist", httpPort), nil)
	req404.Host = fmt.Sprintf("blank-one.localhost:%d", httpPort)
	resp404, err := http.DefaultClient.Do(req404)
	if err != nil {
		t.Fatalf("blank 404 probe: %v", err)
	}
	_ = resp404.Body.Close()
	if resp404.StatusCode != 404 {
		t.Fatalf("expected HTTP 404 for missing route on blank PHP site, got %d", resp404.StatusCode)
	}

	// === 2. SITE-20: Clone WP site + strict isolation + external symlink mount reference ===
	origJobID, origSlug, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name: "Original Store",
		Slug: "orig-store",
		Kind: site.KindWordPress,
	}, "s20")
	if err != nil {
		t.Fatalf("create orig-store: %v", err)
	}
	if err := d.waitJobSync(ctx, origJobID, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	origSite, err := d.siteRepo.GetBySlug(ctx, origSlug)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := d.runSiteWPCLIOutput(ctx, origSite, "option", "update", "blogname", "Immutable Original Title"); err != nil {
		t.Fatalf("set orig blogname: %v", err)
	}
	origMarker := filepath.Join(ws, "sites", origSlug, "public", "wp-content", "uploads", "marker.txt")
	_ = os.MkdirAll(filepath.Dir(origMarker), 0o775)
	_ = os.WriteFile(origMarker, []byte("ORIGINAL-ONLY\n"), 0o664)

	// External host plugin repo referenced via symlink (must NOT be copied, must be re-referenced!).
	extPlugin := filepath.Join(t.TempDir(), "my-ext-plugin")
	_ = os.MkdirAll(extPlugin, 0o755)
	_ = os.WriteFile(filepath.Join(extPlugin, "plugin.php"), []byte("<?php // ext\n"), 0o644)
	origExtLink := filepath.Join(ws, "sites", origSlug, "public", "wp-content", "plugins", "my-ext-plugin")
	if err := os.Symlink(extPlugin, origExtLink); err != nil {
		t.Fatal(err)
	}

	cloneJobID, cloneSlug, err := d.CloneSite(ctx, site.CloneRequest{
		SourceSlug: origSlug,
		NewName:    "Cloned Store",
		NewSlug:    "cloned-store",
	}, "s20")
	if err != nil {
		t.Fatalf("CloneSite: %v", err)
	}
	if err := d.waitJobSync(ctx, cloneJobID, 3*time.Minute); err != nil {
		t.Fatalf("wait CloneSite: %v", err)
	}

	cloneSite, err := d.siteRepo.GetBySlug(ctx, cloneSlug)
	if err != nil {
		t.Fatal(err)
	}
	// Verify external mount symlink was re-referenced (symlink, NOT copied directory).
	cloneExtLink := filepath.Join(ws, "sites", cloneSlug, "public", "wp-content", "plugins", "my-ext-plugin")
	if fi, err := os.Lstat(cloneExtLink); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected external mount re-attached as symlink in clone, err=%v", err)
	}

	// Mutate BOTH DB and files on the clone!
	if _, err := d.runSiteWPCLIOutput(ctx, cloneSite, "option", "update", "blogname", "MODIFIED CLONE TITLE"); err != nil {
		t.Fatalf("mutate clone blogname: %v", err)
	}
	cloneMarker := filepath.Join(ws, "sites", cloneSlug, "public", "wp-content", "uploads", "marker.txt")
	if err := os.WriteFile(cloneMarker, []byte("CLONE-MUTATED\n"), 0o664); err != nil {
		t.Fatal(err)
	}

	// Verify ORIGINAL site is 100% UNCHANGED!
	origTitle, err := d.runSiteWPCLIOutput(ctx, origSite, "option", "get", "blogname")
	if err != nil || strings.TrimSpace(origTitle) != "Immutable Original Title" {
		t.Fatalf("source site DB mutated by clone! got %q (err=%v)", origTitle, err)
	}
	origMarkerBytes, _ := os.ReadFile(origMarker)
	if string(origMarkerBytes) != "ORIGINAL-ONLY\n" {
		t.Fatalf("source site file mutated by clone! got %q", string(origMarkerBytes))
	}

	// === 3. SITE-21: Edit site display name, domain (pre-change backup + search-replace + vhost), WP_ENVIRONMENT_TYPE ===
	editJobID, err := d.EditSite(ctx, cloneSlug, site.EditRequest{
		Name:      "Renamed Clone Store",
		Domain:    "renamed-store.localhost",
		WPEnvType: "staging",
	}, "s20")
	if err != nil {
		t.Fatalf("EditSite: %v", err)
	}
	if err := d.waitJobSync(ctx, editJobID, 3*time.Minute); err != nil {
		t.Fatalf("wait EditSite: %v", err)
	}

	editedSite, err := d.siteRepo.GetBySlug(ctx, cloneSlug)
	if err != nil {
		t.Fatal(err)
	}
	if editedSite.Name != "Renamed Clone Store" || editedSite.Domain != "renamed-store.localhost" || editedSite.WPEnvType != "staging" {
		t.Fatalf("unexpected edited site metadata: %+v", editedSite)
	}
	// Verify pre-domain-change backup was saved!
	bkps, err := d.ListBackups(ctx, cloneSlug)
	if err != nil || len(bkps) == 0 {
		t.Fatalf("expected mandatory pre-domain-change backup saved, got %d (err=%v)", len(bkps), err)
	}
	// Verify WP home URL & HTTP response on new domain!
	newHome, err := d.runSiteWPCLIOutput(ctx, editedSite, "option", "get", "home")
	wantHome := fmt.Sprintf("http://renamed-store.localhost:%d", httpPort)
	if err != nil || strings.TrimSpace(newHome) != wantHome {
		t.Fatalf("edited site home = %q, want %q (err=%v)", newHome, wantHome, err)
	}
	reqNew, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
	reqNew.Host = fmt.Sprintf("renamed-store.localhost:%d", httpPort)
	respNew, err := http.DefaultClient.Do(reqNew)
	if err != nil {
		t.Fatalf("HTTP GET renamed-store: %v", err)
	}
	bodyNew, _ := io.ReadAll(respNew.Body)
	_ = respNew.Body.Close()
	if respNew.StatusCode != 200 || !strings.Contains(string(bodyNew), "MODIFIED CLONE TITLE") {
		t.Fatalf("renamed domain HTTP status=%d, missing expected title", respNew.StatusCode)
	}
}

//go:build integration

package wordpress_test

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
	"github.com/accnet/woodev/internal/database"
	"github.com/accnet/woodev/internal/dns"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/settings"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/store"
	"github.com/accnet/woodev/internal/webserver"
	"github.com/accnet/woodev/internal/wordpress"
)

func TestWooCommerceShopAndWPConfigTogglesRealStack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	art, _, err := runtime.EnsureImage(ctx, dock, "8.3", nil)
	if err != nil {
		t.Fatalf("EnsureImage php-8.3: %v", err)
	}

	ws := t.TempDir()
	if err := os.Chmod(ws, 0o711); err != nil {
		t.Fatalf("chmod ws: %v", err)
	}
	paths := core.Paths{Root: ws}
	if err := os.MkdirAll(paths.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}

	// Reuse shared WP zip cache from WP-01 test if available.
	sharedCacheZip := "/tmp/woodev-test-wp-latest.zip"
	wsCacheDir := filepath.Join(paths.WPCacheDir(), "latest")
	_ = os.MkdirAll(wsCacheDir, 0o750)
	if raw, err := os.ReadFile(sharedCacheZip); err == nil && len(raw) > 100000 {
		_ = os.WriteFile(filepath.Join(wsCacheDir, "wordpress.zip"), raw, 0o644)
	}

	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-wp02-" + hex.EncodeToString(rnd[:])
	httpPort := freePort(t)
	httpsPort := freePort(t)
	mailpitPort := freePort(t)

	if _, err := settings.InitWorkspace(ctx, st, settings.InitOptions{
		WorkspacePath:    ws,
		ProjectName:      project,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
	}); err != nil {
		t.Fatalf("InitWorkspace: %v", err)
	}

	spec := stack.Spec{
		ProjectName:  project,
		WorkspaceDir: ws,
		HTTPPort:     httpPort,
		HTTPSPort:    httpsPort,
		MailpitPort:  mailpitPort,
		PHPRuntimes: []stack.PHPRuntimeSpec{
			{ID: "php-8.3", Version: "8.3", Image: art.ImageTag},
		},
	}

	bus := events.NewBus(nil, 128)
	locks := jobs.NewLockManager()
	eng := jobs.NewEngine(st, bus, nil, 4, locks)
	defer eng.Close()

	comp := docker.NewComposeRunner()
	stackMgr := stack.NewManager(paths, dock, comp, eng, nil)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cleanCancel()
		_ = comp.Down(cleanCtx, project, paths.ComposeFile(), true)
	})

	startJobID, err := stackMgr.StartStack(ctx, spec, "test")
	if err != nil {
		t.Fatalf("StartStack: %v", err)
	}
	sj, err := eng.Wait(ctx, startJobID)
	if err != nil || sj.Status != jobs.StatusSucceeded {
		t.Fatalf("stack.start failed: %+v err=%v", sj, err)
	}

	wpInst := wordpress.NewInstaller(paths, project, dock, nil)
	orch := site.NewOrchestrator(site.OrchestratorConfig{
		Paths:    paths,
		Project:  project,
		Repo:     site.NewRepository(st),
		Jobs:     eng,
		Bus:      bus,
		Docker:   dock,
		DB:       database.NewManager(paths, project, dock),
		Pools:    runtime.NewPoolManager(paths, project, dock),
		Web:      webserver.NewManager(paths, project, dock),
		DNS:      dns.NewManager(project, dock),
		WP:       wpInst,
		WPConfig: wpInst,
		ConfigProvider: func(context.Context) site.RuntimeConfig {
			return site.RuntimeConfig{
				DefaultSuffix:  ".localhost",
				DefaultRuntime: "php-8.3",
				HTTPPort:       httpPort,
				HTTPSPort:      httpsPort,
			}
		},
	})

	// 1. Create a real WooCommerce site (KindWooCommerce).
	jobID, slug, err := orch.Create(ctx, site.CreateRequest{
		Name:      "Woo Dev Store",
		Kind:      site.KindWooCommerce,
		WPVersion: "latest",
		WPDebug:   false,
	}, "test")
	if err != nil {
		t.Fatalf("Create Woo site: %v", err)
	}
	j, err := eng.Wait(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != jobs.StatusSucceeded {
		for _, step := range j.Steps {
			t.Logf("step %d %s (%s): err=%q output=%q", step.Seq, step.Name, step.Status, step.ErrorMessage, step.Output)
		}
		t.Fatalf("site.create Woo failed: status=%s err=%s", j.Status, j.ErrorMessage)
	}

	s, err := orch.Get(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Verify WooCommerce /shop/ page loads with HTTP 200!
	client := &http.Client{Timeout: 15 * time.Second}
	shopReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/shop/", httpPort), nil)
	shopReq.Host = fmt.Sprintf("%s:%d", s.Domain, httpPort)
	shopResp, err := client.Do(shopReq)
	if err != nil {
		t.Fatalf("GET /shop/: %v", err)
	}
	shopBody, _ := io.ReadAll(shopResp.Body)
	_ = shopResp.Body.Close()
	if shopResp.StatusCode != http.StatusOK || !strings.Contains(strings.ToLower(string(shopBody)), "woocommerce") {
		t.Fatalf("GET /shop/ status=%d, expected 200 containing woocommerce; snippet=%q", shopResp.StatusCode, string(shopBody[:min(400, len(shopBody))]))
	}

	// 3. Toggle WP_DEBUG, WP_DEBUG_LOG, WP_DEBUG_DISPLAY, WP_ENVIRONMENT_TYPE via SetWPConfig (`wp config set`) and verify!
	if _, err := orch.SetWPConfig(ctx, slug, site.WPConfigState{
		WPDebug:        true,
		WPDebugLog:     true,
		WPDebugDisplay: true,
		WPEnvType:      "development",
	}); err != nil {
		t.Fatalf("SetWPConfig(on): %v", err)
	}
	gotOn, err := orch.GetWPConfig(ctx, slug)
	if err != nil {
		t.Fatalf("GetWPConfig(on): %v", err)
	}
	if !gotOn.WPDebug || !gotOn.WPDebugLog || !gotOn.WPDebugDisplay || gotOn.WPEnvType != "development" {
		t.Fatalf("GetWPConfig(on) = %+v, expected all true + development", gotOn)
	}

	// Verify wp-config.php on disk points WP_DEBUG_LOG to sites/<slug>/logs/debug.log.
	rawCfg, err := os.ReadFile(filepath.Join(paths.SiteDir(slug), "public", "wp-config.php"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawCfg), "/srv/sites/"+slug+"/logs/debug.log") {
		t.Fatalf("wp-config.php missing per-site debug.log path")
	}

	// 4. Toggle back off and verify!
	if _, err := orch.SetWPConfig(ctx, slug, site.WPConfigState{
		WPDebug:        false,
		WPDebugLog:     false,
		WPDebugDisplay: false,
		WPEnvType:      "local",
	}); err != nil {
		t.Fatalf("SetWPConfig(off): %v", err)
	}
	gotOff, err := orch.GetWPConfig(ctx, slug)
	if err != nil {
		t.Fatalf("GetWPConfig(off): %v", err)
	}
	if gotOff.WPDebug || gotOff.WPDebugLog || gotOff.WPDebugDisplay || gotOff.WPEnvType != "local" {
		t.Fatalf("GetWPConfig(off) = %+v, expected all false + local", gotOff)
	}
}

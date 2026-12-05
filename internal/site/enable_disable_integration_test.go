//go:build integration

package site_test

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
)

func TestSiteEnableDisableRealStack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	art, _, err := runtime.EnsureImage(ctx, dock, "8.3", nil)
	if err != nil {
		t.Fatalf("EnsureImage: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)
	paths := core.Paths{Root: ws}
	_ = os.MkdirAll(paths.StateDir(), 0o700)

	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-site07-" + hex.EncodeToString(rnd[:])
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
		t.Fatal(err)
	}

	spec := stack.Spec{
		ProjectName:  project,
		WorkspaceDir: ws,
		HTTPPort:     httpPort,
		HTTPSPort:    httpsPort,
		MailpitPort:  mailpitPort,
		PHPRuntimes:  []stack.PHPRuntimeSpec{{ID: "php-8.3", Version: "8.3", Image: art.ImageTag}},
	}

	bus := events.NewBus(nil, 64)
	eng := jobs.NewEngine(st, bus, nil, 4, jobs.NewLockManager())
	defer eng.Close()

	comp := docker.NewComposeRunner()
	stackMgr := stack.NewManager(paths, dock, comp, eng, nil)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cleanCancel()
		_ = comp.Down(cleanCtx, project, paths.ComposeFile(), true)
	})

	startID, err := stackMgr.StartStack(ctx, spec, "test")
	if err != nil {
		t.Fatal(err)
	}
	if sj, _ := eng.Wait(ctx, startID); sj.Status != jobs.StatusSucceeded {
		t.Fatalf("stack.start failed: %+v", sj)
	}

	orch := site.NewOrchestrator(site.OrchestratorConfig{
		Paths:   paths,
		Project: project,
		Repo:    site.NewRepository(st),
		Jobs:    eng,
		Bus:     bus,
		Docker:  dock,
		DB:      database.NewManager(paths, project, dock),
		Pools:   runtime.NewPoolManager(paths, project, dock),
		Web:     webserver.NewManager(paths, project, dock),
		DNS:     dns.NewManager(project, dock),
		ConfigProvider: func(context.Context) site.RuntimeConfig {
			return site.RuntimeConfig{DefaultSuffix: ".localhost", DefaultRuntime: "php-8.3", HTTPPort: httpPort, HTTPSPort: httpsPort}
		},
	})

	// 1. Create site -> verify 200.
	cid, slug, err := orch.Create(ctx, site.CreateRequest{Name: "Pause Me", Kind: site.KindBlank}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if j, _ := eng.Wait(ctx, cid); j.Status != jobs.StatusSucceeded {
		t.Fatalf("create failed: %+v", j)
	}
	s, _ := orch.Get(ctx, slug)
	client := &http.Client{Timeout: 5 * time.Second}

	getBody := func() (int, string) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
		req.Host = fmt.Sprintf("%s:%d", s.Domain, httpPort)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", s.Domain, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, string(b)
	}

	if code, body := getBody(); code != http.StatusOK || !strings.Contains(body, "WooDev site: "+slug) {
		t.Fatalf("before disable: status=%d body=%q", code, body)
	}

	// 2. Disable site -> verify HTTP 503 Site Disabled & FPM pool removed, files preserved.
	did, err := orch.Disable(ctx, slug, "test")
	if err != nil {
		t.Fatal(err)
	}
	if j, _ := eng.Wait(ctx, did); j.Status != jobs.StatusSucceeded {
		t.Fatalf("disable failed: %+v", j)
	}
	if code, body := getBody(); code != http.StatusServiceUnavailable || !strings.Contains(body, "Site Disabled") {
		t.Fatalf("while disabled: status=%d body=%q", code, body)
	}
	poolFile := filepath.Join(paths.PHPDir(), "php-8.3", "pools", slug+".conf")
	if _, err := os.Stat(poolFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected pool file removed while disabled: %s", poolFile)
	}
	if _, err := os.Stat(filepath.Join(paths.SiteDir(slug), "public", "index.php")); err != nil {
		t.Fatalf("expected site files preserved while disabled: %v", err)
	}

	// 3. Re-enable site -> verify HTTP 200 & pool restored!
	eid, err := orch.Enable(ctx, slug, "test")
	if err != nil {
		t.Fatal(err)
	}
	if j, _ := eng.Wait(ctx, eid); j.Status != jobs.StatusSucceeded {
		t.Fatalf("enable failed: %+v", j)
	}
	if code, body := getBody(); code != http.StatusOK || !strings.Contains(body, "WooDev site: "+slug) {
		t.Fatalf("after re-enable: status=%d body=%q", code, body)
	}
}

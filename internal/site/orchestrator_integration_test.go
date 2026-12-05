//go:build integration

package site_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return p
}

func TestSiteOrchestratorConcurrentCreateAndRollbackRealStack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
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
	// Ensure TempDir itself is traversable (--x) so container site UIDs and nginx UID 101 can traverse sites/<slug>.
	if err := os.Chmod(ws, 0o711); err != nil {
		t.Fatalf("chmod ws: %v", err)
	}
	paths := core.Paths{Root: ws}
	if err := os.MkdirAll(paths.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-site03-" + hex.EncodeToString(rnd[:])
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
			return site.RuntimeConfig{
				DefaultSuffix:  ".localhost",
				DefaultRuntime: "php-8.3",
				HTTPPort:       httpPort,
				HTTPSPort:      httpsPort,
			}
		},
	})

	// 1. Create 3 sites concurrently against the real Docker stack.
	names := []string{"Alpha Site", "Beta Site", "Gamma Site"}
	var wg sync.WaitGroup
	errCh := make(chan error, len(names))
	slugs := make([]string, len(names))

	for i, name := range names {
		wg.Add(1)
		go func(idx int, n string) {
			defer wg.Done()
			id, slug, err := orch.Create(ctx, site.CreateRequest{
				Name: n,
				Kind: site.KindBlank,
			}, "test")
			if err != nil {
				errCh <- fmt.Errorf("Create(%s): %w", n, err)
				return
			}
			slugs[idx] = slug
			j, err := eng.Wait(ctx, id)
			if err != nil {
				errCh <- fmt.Errorf("Wait(%s): %w", slug, err)
				return
			}
			if j.Status != jobs.StatusSucceeded {
				errCh <- fmt.Errorf("site.create(%s) status=%s err=%s", slug, j.Status, j.ErrorMessage)
			}
		}(i, name)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	// Verify all 3 sites serve live PHP via Nginx + PHP-FPM Unix socket + ADR-004 ACLs.
	client := &http.Client{Timeout: 5 * time.Second}
	for _, slug := range slugs {
		s, err := orch.Get(ctx, slug)
		if err != nil {
			t.Fatalf("Get(%s): %v", slug, err)
		}
		if s.Lifecycle != site.LifecycleReady {
			t.Fatalf("site %s lifecycle = %s, want ready", slug, s.Lifecycle)
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
		req.Host = s.Domain
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", s.Domain, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "WooDev site: "+slug) {
			t.Fatalf("GET %s = %d body=%q", s.Domain, resp.StatusCode, string(body))
		}
	}

	// 2. Inject failure at StepVerifyHealth on a 4th site and verify real rollback leaves zero orphans.
	orchFail := site.NewOrchestrator(site.OrchestratorConfig{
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
			return site.RuntimeConfig{
				DefaultSuffix:  ".localhost",
				DefaultRuntime: "php-8.3",
				HTTPPort:       httpPort,
				HTTPSPort:      httpsPort,
			}
		},
		FaultHook: func(step string) error {
			if step == site.StepVerifyHealth {
				return errors.New("simulated health failure")
			}
			return nil
		},
	})

	rbID, rbSlug, err := orchFail.Create(ctx, site.CreateRequest{Name: "Rollback Site", Kind: site.KindBlank}, "test")
	if err != nil {
		t.Fatalf("Create rollback site: %v", err)
	}
	rbJob, err := eng.Wait(ctx, rbID)
	if err != nil {
		t.Fatal(err)
	}
	if rbJob.Status != jobs.StatusRolledBack {
		t.Fatalf("rollback job status = %s (err=%q), want rolled_back", rbJob.Status, rbJob.ErrorMessage)
	}
	if _, err := orchFail.Get(ctx, rbSlug); err == nil {
		t.Fatalf("rollback site still exists in SQLite")
	}
	if _, err := os.Stat(filepath.Join(paths.SitesDir(), rbSlug)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback site directory still exists")
	}
	if _, err := os.Stat(filepath.Join(paths.NginxDir(), rbSlug+".conf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback nginx vhost still exists")
	}
	if _, err := os.Stat(filepath.Join(paths.PHPDir(), "php-8.3", "pools", rbSlug+".conf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback fpm pool still exists")
	}
}

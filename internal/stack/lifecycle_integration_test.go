//go:build integration

package stack

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/store"
)

func allocFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return p
}

func randSuffix() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func TestStackLifecycleRealDockerIntegration(t *testing.T) {
	ctx := context.Background()
	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}
	comp := docker.NewComposeRunner()

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	project := "woodev-test-gemini-stk02-" + randSuffix()

	// Create directories required by compose bind mounts (directory-only, never single files)
	for _, d := range []string{
		paths.SitesDir(),
		paths.NginxDir(),
		paths.CADir(),
		filepath.Join(paths.StateDir(), "secrets"),
		paths.ValkeyDir(),
		filepath.Join(paths.PHPDir(), "php-8.3", "pools"),
		filepath.Join(paths.PHPDir(), "php-8.3", "conf"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	httpPort := allocFreePort(t)
	httpsPort := allocFreePort(t)
	mailpitPort := allocFreePort(t)

	// Minimal valid nginx, php-fpm pool, valkey.conf, and mariadb secret for real compose startup
	if err := os.WriteFile(filepath.Join(paths.NginxDir(), "default.conf"),
		[]byte(fmt.Sprintf("server {\n  listen %d default_server;\n  listen [::]:%d default_server;\n  location / { return 200 'ok'; }\n}\n", httpPort, httpPort)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.PHPDir(), "php-8.3", "pools", "www.conf"),
		[]byte("[www]\nuser = www-data\ngroup = www-data\nlisten = /run/woodev-fpm/www.sock\nlisten.mode = 0666\npm = ondemand\npm.max_children = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.ValkeyDir(), "valkey.conf"),
		[]byte("appendonly no\nsave \"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.StateDir(), "secrets", "mariadb_root_password"),
		[]byte("testrootpass123\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	bus := events.NewBus(nil, 64)
	eng := jobs.NewEngine(st, bus, nil, 2, jobs.NewLockManager())
	defer eng.Close()

	mgr := NewManager(paths, dock, comp, eng, nil)

	spec := Spec{
		ProjectName:   project,
		WorkspaceDir:  ws,
		HTTPPort:      httpPort,
		HTTPSPort:     httpsPort,
		MailpitPort:   mailpitPort,
		RestartPolicy: "no",
		PHPRuntimes: []PHPRuntimeSpec{
			{ID: "php-8.3", Version: "8.3", Image: "php:8.3-fpm"},
		},
		Images: ImagePins{
			Nginx:   "nginx:1.27-alpine",
			MariaDB: "mariadb:11.4",
			Valkey:  "valkey/valkey:8-alpine",
			Mailpit: "axllent/mailpit:latest",
		},
	}

	// Strictly clean up ONLY this test's compose project & volumes on exit.
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = comp.Down(cleanCtx, project, paths.ComposeFile(), true)
	})

	// 1. StartStack (initial)
	id1, err := mgr.StartStack(ctx, spec, "test")
	if err != nil {
		t.Fatalf("StartStack #1 submit: %v", err)
	}
	j1, err := eng.Wait(ctx, id1)
	if err != nil || j1.Status != jobs.StatusSucceeded {
		t.Fatalf("StartStack #1 failed: %+v, err=%v", j1, err)
	}

	containerIDs := func() map[string]string {
		list, err := dock.ListContainers(ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		m := make(map[string]string, len(list))
		for _, c := range list {
			m[c.Labels[docker.ServiceLabelKey]] = c.ID
		}
		return m
	}
	idsBefore := containerIDs()
	if len(idsBefore) != 5 {
		t.Fatalf("expected 5 managed containers, got %d: %+v", len(idsBefore), idsBefore)
	}

	// 2. StartStack (second time) -> idempotent, zero containers recreated
	id2, err := mgr.StartStack(ctx, spec, "test")
	if err != nil {
		t.Fatalf("StartStack #2 submit: %v", err)
	}
	j2, err := eng.Wait(ctx, id2)
	if err != nil || j2.Status != jobs.StatusSucceeded {
		t.Fatalf("StartStack #2 failed: %+v, err=%v", j2, err)
	}
	idsAfter2 := containerIDs()
	for svc, cid := range idsBefore {
		if idsAfter2[svc] != cid {
			t.Errorf("service %s recreated on idempotent StartStack: %s -> %s", svc, cid, idsAfter2[svc])
		}
	}

	// 3. RestartService("mailpit") -> other services untouched
	id3, err := mgr.RestartService(ctx, project, "mailpit", "test")
	if err != nil {
		t.Fatal(err)
	}
	j3, err := eng.Wait(ctx, id3)
	if err != nil || j3.Status != jobs.StatusSucceeded {
		t.Fatalf("RestartService mailpit failed: %+v", j3)
	}
	idsAfterRestart := containerIDs()
	for _, svc := range []string{"nginx", "php-8.3", "mariadb", "redis"} {
		if idsAfterRestart[svc] != idsBefore[svc] {
			t.Errorf("service %s recreated when restarting mailpit: %s -> %s", svc, idsBefore[svc], idsAfterRestart[svc])
		}
	}

	// 4. StopStack -> containers stopped, volumes PRESERVED
	id4, err := mgr.StopStack(ctx, project, "test")
	if err != nil {
		t.Fatal(err)
	}
	j4, err := eng.Wait(ctx, id4)
	if err != nil || j4.Status != jobs.StatusSucceeded {
		t.Fatalf("StopStack failed: %+v", j4)
	}
	vols, err := dock.ListVolumes(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	if len(vols) < 3 {
		t.Errorf("expected >=3 preserved volumes after StopStack, got %d", len(vols))
	}

	// 5. Failure case: nonexistent image triggers failed job with descriptive error
	badSpec := spec
	badSpec.Images.Mailpit = "nonexistent.invalid/woodev-missing:0.0.0"
	id5, err := mgr.StartStack(ctx, badSpec, "test")
	if err != nil {
		t.Fatal(err)
	}
	j5, err := eng.Wait(ctx, id5)
	if err != nil || j5.Status != jobs.StatusFailed {
		t.Fatalf("expected failed job for bad image, got %+v", j5)
	}
	if !strings.Contains(strings.ToLower(j5.ErrorMessage), "pull") && !strings.Contains(strings.ToLower(j5.ErrorMessage), "nonexistent") {
		t.Errorf("unexpected error message for bad image: %q", j5.ErrorMessage)
	}
}

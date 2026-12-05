//go:build integration

package site_test

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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

func TestSiteDeleteSafetyRealStackPreDeleteExportAndPHPOwned0700(t *testing.T) {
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
	project := "woodev-test-gemini-site08-" + hex.EncodeToString(rnd[:])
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

	// 1. Create site.
	cid, slug, err := orch.Create(ctx, site.CreateRequest{Name: "Safety Delete", Kind: site.KindBlank}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if j, _ := eng.Wait(ctx, cid); j.Status != jobs.StatusSucceeded {
		t.Fatalf("create failed: %+v", j)
	}
	s, err := orch.Get(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	dbPass, err := orch.RevealSecret(ctx, slug, site.SecretDBPassword)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Insert a real row into the site's MariaDB database so pre-delete export is verifiable.
	containers, _ := dock.ListContainers(ctx, project)
	var mariadbID, phpID string
	for _, c := range containers {
		switch c.Labels[docker.ServiceLabelKey] {
		case "mariadb":
			mariadbID = c.ID
		case "php-8.3":
			phpID = c.ID
		}
	}
	if mariadbID == "" || phpID == "" {
		t.Fatalf("missing mariadb or php-8.3 container")
	}
	if res, err := dock.Exec(ctx, mariadbID, docker.ExecConfig{
		User: "0:0",
		Env:  []string{"MYSQL_PWD=" + dbPass},
		Cmd: []string{
			"mariadb", "-u", s.DBUser, s.DBName, "-e",
			"CREATE TABLE woodev_check (note VARCHAR(64)); INSERT INTO woodev_check VALUES ('preserve_in_export');",
		},
	}); err != nil || res.ExitCode != 0 {
		t.Fatalf("seed DB failed: err=%v exit=%d stderr=%q", err, res.ExitCode, res.Stderr)
	}

	// 3. Create a restrictive 0700 directory owned by site UID inside the PHP container (hard case for deletion!).
	if res, err := dock.Exec(ctx, phpID, docker.ExecConfig{
		User: fmt.Sprintf("%d:%d", s.UID, s.UID),
		Cmd:  []string{"php", "-r", fmt.Sprintf(`mkdir("/srv/sites/%s/public/php-locked", 0700); file_put_contents("/srv/sites/%s/public/php-locked/secret.php", "<?php echo 1;");`, slug, slug)},
	}); err != nil || res.ExitCode != 0 {
		t.Fatalf("create php-owned 0700 dir failed: err=%v exit=%d stderr=%q", err, res.ExitCode, res.Stderr)
	}

	// 4. Create an external directory OUTSIDE workspace and symlink it inside sites/<slug>/public!
	externalRepo := t.TempDir()
	externalFile := filepath.Join(externalRepo, "do-not-delete.php")
	if err := os.WriteFile(externalFile, []byte("precious external repo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(externalRepo, filepath.Join(paths.SiteDir(slug), "public", "ext-mount")); err != nil {
		t.Fatal(err)
	}

	// 5. Run Delete with exportDB=true!
	did, err := orch.Delete(ctx, slug, true, "test")
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	dj, err := eng.Wait(ctx, did)
	if err != nil || dj.Status != jobs.StatusSucceeded {
		for _, step := range dj.Steps {
			t.Logf("step %d %s (%s): err=%q output=%q", step.Seq, step.Name, step.Status, step.ErrorMessage, step.Output)
		}
		t.Fatalf("site.delete failed: status=%s err=%s", dj.Status, dj.ErrorMessage)
	}

	// 6. Verify pre-delete .sql.gz backup exists and contains our row!
	matches, err := filepath.Glob(filepath.Join(paths.BackupsDir(), "pre-delete", slug+"-*.sql.gz"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected 1 pre-delete sql.gz backup, got %v (err=%v)", matches, err)
	}
	f, err := os.Open(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	sqlBytes, _ := io.ReadAll(gz)
	_ = gz.Close()
	_ = f.Close()
	if !strings.Contains(string(sqlBytes), "preserve_in_export") {
		t.Fatalf("pre-delete dump missing expected row")
	}

	// 7. Verify sites/<slug> (including 0700 PHP-owned dir), pool, vhost, and SQLite row are 100% gone!
	if _, err := os.Stat(paths.SiteDir(slug)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sites/%s still exists after delete", slug)
	}
	if _, err := os.Stat(filepath.Join(paths.NginxDir(), slug+".conf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("vhost still exists after delete")
	}
	if _, err := os.Stat(filepath.Join(paths.PHPDir(), "php-8.3", "pools", slug+".conf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pool still exists after delete")
	}
	if _, err := orch.Get(ctx, slug); err == nil {
		t.Fatalf("site still exists in SQLite after delete")
	}

	// 8. CRITICAL: external repo outside workspace is 100% UNTOUCHED!
	rawExt, err := os.ReadFile(externalFile)
	if err != nil || string(rawExt) != "precious external repo" {
		t.Fatalf("CRITICAL: external repo touched during delete! err=%v raw=%q", err, string(rawExt))
	}
}

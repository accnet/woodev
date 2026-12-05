//go:build integration

package app

import (
	"compress/gzip"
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
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/platform"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web"
)

// TestMVPFailureScenariosSuite verifies all 10 automated REL-01 MVP reliability & failure-handling scenarios
// against a real isolated Docker Compose stack (never touching project `woodev` or host services).
func TestMVPFailureScenariosSuite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)

	// Reuse cached WordPress archive when present on host.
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
	project := "woodev-test-gemini-rel01-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)
	sockPath := filepath.Join(ws, "woodev.sock")

	startTestDaemon := func(t *testing.T) (*Daemon, context.CancelFunc, <-chan error) {
		t.Helper()
		d, err := StartDaemon(ctx, DaemonConfig{
			Paths:          core.Paths{Root: ws},
			Port:           panelPort,
			SocketPath:     sockPath,
			BootstrapToken: "rel01-tok",
			Version:        "v0.1-rel01",
		})
		if err != nil {
			t.Fatalf("StartDaemon: %v", err)
		}
		dCtx, dCancel := context.WithCancel(ctx)
		doneCh := make(chan error, 1)
		go func() { doneCh <- d.Run(dCtx) }()
		time.Sleep(250 * time.Millisecond)
		return d, dCancel, doneCh
	}

	d, dCancel, doneCh := startTestDaemon(t)
	daemonStopped := false
	stopDaemon := func() {
		if daemonStopped {
			return
		}
		daemonStopped = true
		dCancel()
		<-doneCh
		d.Close()
	}
	t.Cleanup(func() {
		stopDaemon()
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cleanCancel()
		composePath := filepath.Join(ws, "generated", "compose", "compose.yaml")
		if _, err := os.Stat(composePath); err == nil {
			_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "compose", "-p", project, "-f", composePath, "down", "-v", "--remove-orphans")
		}
	})

	// Bootstrap shared stack once for the suite.
	initJobID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
		AutoStart:        false,
	}, "rel01")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	waitJobDone(t, ctx, d, initJobID, 3*time.Minute)

	httpGetSite := func(domain string) (int, string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
		if err != nil {
			return 0, "", err
		}
		req.Host = fmt.Sprintf("%s:%d", domain, httpPort)
		cl := &http.Client{
			Timeout:       8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		resp, err := cl.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 16384))
		return resp.StatusCode, string(b), nil
	}

	// =========================================================================
	// Scenario 1 & 2: Multiple sites & concurrent site creation
	// =========================================================================
	t.Run("01_MultiSiteAndConcurrentCreate", func(t *testing.T) {
		reqs := []site.CreateRequest{
			{Name: "Alpha WP", Slug: "alpha-wp", Kind: site.KindWordPress, DomainSuffix: ".localhost", RuntimeID: "php-8.3"},
			{Name: "Beta Blank", Slug: "beta-blank", Kind: site.KindBlank, DomainSuffix: ".localhost", RuntimeID: "php-8.3"},
			{Name: "Gamma Blank", Slug: "gamma-blank", Kind: site.KindBlank, DomainSuffix: ".localhost", RuntimeID: "php-8.3"},
		}
		var wg sync.WaitGroup
		jobIDs := make([]jobs.JobID, len(reqs))
		errs := make([]error, len(reqs))
		for i, r := range reqs {
			wg.Add(1)
			go func(idx int, cr site.CreateRequest) {
				defer wg.Done()
				jid, _, cErr := d.siteOrch.Create(ctx, cr, "rel01-concurrent")
				jobIDs[idx] = jid
				errs[idx] = cErr
			}(i, r)
		}
		wg.Wait()
		for i, cErr := range errs {
			if cErr != nil {
				t.Fatalf("concurrent Create[%d] (%s) failed: %v", i, reqs[i].Slug, cErr)
			}
		}
		for i, jid := range jobIDs {
			waitJobDone(t, ctx, d, jid, 2*time.Minute)
			_ = i
		}
		// Verify all 3 sites have distinct UIDs and serve HTTP 200.
		seenUID := map[int]string{}
		for _, r := range reqs {
			s, err := d.siteOrch.Get(ctx, r.Slug)
			if err != nil {
				t.Fatalf("Get(%s): %v", r.Slug, err)
			}
			if prev, dup := seenUID[s.UID]; dup {
				t.Fatalf("duplicate UID %d shared between %s and %s", s.UID, prev, s.Slug)
			}
			seenUID[s.UID] = s.Slug
			code, _, err := httpGetSite(s.Domain)
			if err != nil || code != http.StatusOK {
				t.Fatalf("GET %s = (%d, %v), want 200", s.Domain, code, err)
			}
		}
	})

	// =========================================================================
	// Scenario 3: Restart shared service (mariadb & php-8.3) -> zero data loss, sites recover
	// =========================================================================
	t.Run("02_RestartSharedServiceRecoversCleanly", func(t *testing.T) {
		for _, svc := range []string{"mariadb", "php-8.3"} {
			jid, err := d.RestartService(ctx, svc, "rel01")
			if err != nil {
				t.Fatalf("RestartService(%s): %v", svc, err)
			}
			waitJobDone(t, ctx, d, jid, 90*time.Second)
		}
		code, body, err := httpGetSite("alpha-wp.localhost")
		if err != nil || code != http.StatusOK || !strings.Contains(body, "Alpha WP") {
			t.Fatalf("alpha-wp after shared service restart: code=%d err=%v", code, err)
		}
	})

	// =========================================================================
	// Scenario 4: Occupied host port detected cleanly before start
	// =========================================================================
	t.Run("03_OccupiedPortDetectedCleanly", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		busyPort := ln.Addr().(*net.TCPAddr).Port

		err = platform.CheckPortsBeforeStart(ctx, map[string]int{"http": busyPort}, nil)
		if err == nil || !errors.Is(err, core.ErrConflict) {
			t.Fatalf("expected ErrConflict for busy port %d, got %v", busyPort, err)
		}
	})

	// =========================================================================
	// Scenario 5: Docker unreachable -> graceful docker_unavailable without panic
	// =========================================================================
	t.Run("04_DockerUnreachableGracefulDegradation", func(t *testing.T) {
		badDock := docker.NewClient(filepath.Join(ws, "nonexistent-docker.sock"))
		if err := badDock.Ping(ctx); err == nil {
			t.Fatal("expected ping error on nonexistent docker socket")
		}
		rep := platform.RunPreflight(ctx, ws, badDock, docker.NewComposeRunner())
		if !rep.HasBlockers {
			t.Fatalf("expected preflight blocker when docker socket is unreachable")
		}
		// Swap daemon docker client temporarily to verify Status() reports docker_unavailable without panicking.
		orig := d.docker
		d.docker = badDock
		st, err := d.Status(ctx)
		d.docker = orig
		if err != nil {
			t.Fatalf("Status() returned error when docker unreachable: %v", err)
		}
		if st.DockerReachable || st.StackHealth != "docker_unavailable" {
			t.Fatalf("unexpected status with unreachable docker: reachable=%v health=%q", st.DockerReachable, st.StackHealth)
		}
	})

	// =========================================================================
	// Scenario 6: Broken Nginx custom.conf & broken PHP custom.ini rejected, existing sites stay 200
	// =========================================================================
	t.Run("05_BrokenNginxAndPHPConfigRejectedWithoutDowntime", func(t *testing.T) {
		// 6a. Inject broken Nginx custom.conf into gamma-blank and trigger disable/enable (re-renders vhost + nginx -t).
		badNginx := filepath.Join(ws, "sites", "gamma-blank", "conf", "nginx", "custom.conf")
		if err := os.WriteFile(badNginx, []byte("invalid_nginx_directive_xyz {{{;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		jid, err := d.siteOrch.Disable(ctx, "gamma-blank", "rel01-badnginx")
		if err != nil {
			t.Fatalf("Disable(gamma-blank): %v", err)
		}
		waitJobDone(t, ctx, d, jid, 30*time.Second)

		// Enable must FAIL validation (nginx -t fails on custom.conf) and roll back!
		enID, err := d.siteOrch.Enable(ctx, "gamma-blank", "rel01-badnginx")
		if err != nil {
			t.Fatalf("Enable(gamma-blank): %v", err)
		}
		j := waitJobTerminal(t, ctx, d, enID, 30*time.Second)
		if j.Status != jobs.StatusFailed && j.Status != jobs.StatusRolledBack {
			t.Fatalf("expected Enable with broken custom.conf to fail/rollback, got %s", j.Status)
		}
		if !strings.Contains(j.ErrorMessage, "nginx") {
			t.Fatalf("expected nginx validation error in job ErrorMessage, got %q", j.ErrorMessage)
		}
		// Existing healthy site alpha-wp MUST remain HTTP 200 unaffected!
		if code, _, err := httpGetSite("alpha-wp.localhost"); err != nil || code != http.StatusOK {
			t.Fatalf("alpha-wp impacted by gamma-blank broken nginx config: code=%d err=%v", code, err)
		}
		// Restore valid custom.conf and verify gamma-blank enables cleanly again.
		_ = os.WriteFile(badNginx, []byte("# valid custom nginx config\n"), 0o644)
		enOK, err := d.siteOrch.Enable(ctx, "gamma-blank", "rel01-fixnginx")
		if err != nil {
			t.Fatalf("Enable after fix: %v", err)
		}
		waitJobDone(t, ctx, d, enOK, 30*time.Second)
		if code, _, err := httpGetSite("gamma-blank.localhost"); err != nil || code != http.StatusOK {
			t.Fatalf("gamma-blank after fix: code=%d err=%v", code, err)
		}

		// 6b. Inject broken PHP pool custom.ini (syntax error) and verify pool validation rejects it without killing alpha-wp!
		badPHP := filepath.Join(ws, "sites", "gamma-blank", "conf", "php", "custom.ini")
		if err := os.WriteFile(badPHP, []byte("broken_ini_line_without_equals\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		dis2, err := d.siteOrch.Disable(ctx, "gamma-blank", "rel01-badphp")
		if err != nil {
			t.Fatal(err)
		}
		waitJobDone(t, ctx, d, dis2, 30*time.Second)
		enBadPHP, err := d.siteOrch.Enable(ctx, "gamma-blank", "rel01-badphp")
		if err != nil {
			t.Fatal(err)
		}
		jPHP := waitJobTerminal(t, ctx, d, enBadPHP, 30*time.Second)
		if jPHP.Status != jobs.StatusFailed && jPHP.Status != jobs.StatusRolledBack {
			t.Fatalf("expected Enable with broken custom.ini to fail/rollback, got %s", jPHP.Status)
		}
		if code, _, err := httpGetSite("alpha-wp.localhost"); err != nil || code != http.StatusOK {
			t.Fatalf("alpha-wp impacted by broken PHP config: code=%d err=%v", code, err)
		}
		_ = os.WriteFile(badPHP, []byte("; valid custom php ini\n"), 0o644)
		enFixPHP, err := d.siteOrch.Enable(ctx, "gamma-blank", "rel01-fixphp")
		if err != nil {
			t.Fatal(err)
		}
		waitJobDone(t, ctx, d, enFixPHP, 30*time.Second)
	})

	// =========================================================================
	// Scenario 7: Permission isolation & host editability (ADR-004)
	// =========================================================================
	t.Run("06_PermissionIsolationAndHostEditability", func(t *testing.T) {
		alpha, err := d.siteOrch.Get(ctx, "alpha-wp")
		if err != nil {
			t.Fatal(err)
		}
		beta, err := d.siteOrch.Get(ctx, "beta-blank")
		if err != nil {
			t.Fatal(err)
		}

		// Find running php-8.3 container.
		psID, err := execx.Run(ctx, execx.Options{}, "docker", "ps", "-q",
			"--filter", "label=com.docker.compose.project="+project,
			"--filter", "label=com.docker.compose.service=php-8.3",
		)
		if err != nil || strings.TrimSpace(psID.Stdout) == "" {
			t.Fatalf("find php-8.3 container: %v", err)
		}
		cid := strings.TrimSpace(psID.Stdout)

		// 7a. File created inside container as alpha UID must be editable directly by host user (ADR-004 default ACL).
		phpCreated := filepath.Join(ws, "sites", "alpha-wp", "public", "rel01-php-created.txt")
		if _, err := execx.Run(ctx, execx.Options{}, "docker", "exec",
			"--user", fmt.Sprintf("%d:%d", alpha.UID, alpha.UID),
			cid, "php", "-r", "file_put_contents('/srv/sites/alpha-wp/public/rel01-php-created.txt', 'from-php');",
		); err != nil {
			t.Fatalf("php create file as alpha UID: %v", err)
		}
		if err := os.WriteFile(phpCreated, []byte("edited-by-host"), 0o644); err != nil {
			t.Fatalf("host user could not edit PHP-created file (ADR-004 broken): %v", err)
		}

		// 7b. Beta UID MUST NOT be able to write into alpha's public directory!
		res, err := execx.Run(ctx, execx.Options{}, "docker", "exec",
			"--user", fmt.Sprintf("%d:%d", beta.UID, beta.UID),
			cid, "sh", "-c", "touch /srv/sites/alpha-wp/public/cross-site-pwn 2>/dev/null && echo ALLOWED || echo DENIED",
		)
		if err != nil {
			t.Fatalf("cross-site check exec failed: %v", err)
		}
		if strings.TrimSpace(res.Stdout) != "DENIED" {
			t.Fatalf("cross-site isolation violated! beta UID (%d) wrote into alpha-wp: %q", beta.UID, res.Stdout)
		}
	})

	// =========================================================================
	// Scenario 8: Safe site delete (external symlink preserved, 0700 dir removed, pre-delete .sql.gz verified)
	// =========================================================================
	t.Run("07_SafeSiteDeleteSymlinkAnd0700AndDBExport", func(t *testing.T) {
		beta, err := d.siteOrch.Get(ctx, "beta-blank")
		if err != nil {
			t.Fatal(err)
		}
		extDir := t.TempDir()
		extSecret := filepath.Join(extDir, "do-not-delete.txt")
		if err := os.WriteFile(extSecret, []byte("keep-me-safe"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Place symlink inside beta-blank pointing to external dir.
		symPath := filepath.Join(ws, "sites", "beta-blank", "public", "external-link")
		if err := os.Symlink(extDir, symPath); err != nil {
			t.Fatal(err)
		}
		// Create PHP-owned 0700 subdirectory inside beta-blank!
		psID, _ := execx.Run(ctx, execx.Options{}, "docker", "ps", "-q",
			"--filter", "label=com.docker.compose.project="+project,
			"--filter", "label=com.docker.compose.service=php-8.3",
		)
		cid := strings.TrimSpace(psID.Stdout)
		if _, err := execx.Run(ctx, execx.Options{}, "docker", "exec",
			"--user", fmt.Sprintf("%d:%d", beta.UID, beta.UID),
			cid, "sh", "-c", "mkdir -m 0700 /srv/sites/beta-blank/public/locked && touch /srv/sites/beta-blank/public/locked/item",
		); err != nil {
			t.Fatalf("create php 0700 dir: %v", err)
		}

		delJobID, err := d.siteOrch.Delete(ctx, "beta-blank", true, "rel01-safedel")
		if err != nil {
			t.Fatalf("Delete(beta-blank): %v", err)
		}
		waitJobDone(t, ctx, d, delJobID, 60*time.Second)

		// External target MUST still exist untouched!
		data, err := os.ReadFile(extSecret)
		if err != nil || string(data) != "keep-me-safe" {
			t.Fatalf("external symlink target was damaged on delete: err=%v data=%q", err, string(data))
		}
		// Site dir MUST be completely gone!
		if _, err := os.Stat(filepath.Join(ws, "sites", "beta-blank")); !os.IsNotExist(err) {
			t.Fatalf("expected beta-blank directory removed, stat err=%v", err)
		}
		// Pre-delete .sql.gz dump MUST exist and be valid gzip!
		matches, _ := filepath.Glob(filepath.Join(ws, "backups", "pre-delete", "beta-blank-*.sql.gz"))
		if len(matches) == 0 {
			t.Fatalf("expected pre-delete .sql.gz dump for beta-blank")
		}
		f, err := os.Open(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		gz, err := gzip.NewReader(f)
		if err != nil {
			_ = f.Close()
			t.Fatalf("invalid gzip dump %s: %v", matches[0], err)
		}
		_, _ = io.ReadAll(gz)
		_ = gz.Close()
		_ = f.Close()
	})

	// =========================================================================
	// Scenario 9: Force-recreate all shared containers -> zero data loss!
	// =========================================================================
	t.Run("08_ForceRecreateContainersZeroDataLoss", func(t *testing.T) {
		composePath := filepath.Join(ws, "generated", "compose", "compose.yaml")
		if _, err := execx.Run(ctx, execx.Options{}, "docker", "compose", "-p", project, "-f", composePath, "up", "-d", "--force-recreate"); err != nil {
			t.Fatalf("docker compose --force-recreate failed: %v", err)
		}
		// Poll until alpha-wp returns 200 again (MariaDB + PHP-FPM + Nginx healthy after recreate).
		deadline := time.Now().Add(45 * time.Second)
		var lastCode int
		var lastErr error
		for time.Now().Before(deadline) {
			code, body, err := httpGetSite("alpha-wp.localhost")
			if err == nil && code == http.StatusOK && strings.Contains(body, "Alpha WP") {
				return
			}
			lastCode, lastErr = code, err
			time.Sleep(500 * time.Millisecond)
		}
		t.Fatalf("alpha-wp did not recover after --force-recreate (last code=%d err=%v)", lastCode, lastErr)
	})

	// =========================================================================
	// Scenario 10: Panel shutdown mid-provisioning -> startup RecoverOnStartup cleans up orphan job!
	// =========================================================================
	t.Run("09_DaemonShutdownMidProvisioningRecoveryOnRestart", func(t *testing.T) {
		// Simulate an interrupted in-flight site.create job left in SQLite as "running" when daemon died.
		orphanJobID := "job_rel01_interrupted"
		now := time.Now().UTC().Format(time.RFC3339)
		_, err := d.store.Writer().ExecContext(ctx,
			`INSERT INTO jobs (id, type, target_type, target_id, status, progress_pct, params_json, created_at, started_at)
			 VALUES (?, 'site.create', 'site', 'ghost-site', 'running', 35, '{"slug":"ghost-site","name":"Ghost Site"}', ?, ?)`,
			orphanJobID, now, now,
		)
		if err != nil {
			t.Fatalf("insert simulated interrupted job: %v", err)
		}

		// Shut down daemon and restart a fresh Daemon instance on the same workspace!
		stopDaemon()
		d2, d2Cancel, d2Done := startTestDaemon(t)
		d = d2
		dCancel = d2Cancel
		doneCh = d2Done
		daemonStopped = false

		// Startup recovery MUST have transitioned the interrupted job out of "running"!
		j, err := d.jobs.Get(ctx, jobs.JobID(orphanJobID))
		if err != nil {
			t.Fatalf("jobs.Get(%s) after restart: %v", orphanJobID, err)
		}
		if j.Status == jobs.StatusRunning || j.Status == jobs.StatusQueued {
			t.Fatalf("expected interrupted job to be recovered on startup, still %s", j.Status)
		}
		// Existing alpha-wp site remains healthy after daemon restart!
		if code, _, err := httpGetSite("alpha-wp.localhost"); err != nil || code != http.StatusOK {
			t.Fatalf("alpha-wp unhealthy after daemon restart: code=%d err=%v", code, err)
		}
	})
}

func waitJobTerminal(t *testing.T, ctx context.Context, d *Daemon, jobID jobs.JobID, timeout time.Duration) *jobs.Job {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		j, err := d.jobs.Get(ctx, jobID)
		if err != nil {
			t.Fatalf("jobs.Get(%s): %v", jobID, err)
		}
		if j.Status.IsTerminal() {
			return j
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for terminal state on job %s", jobID)
	return nil
}

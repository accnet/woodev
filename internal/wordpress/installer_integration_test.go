//go:build integration

package wordpress_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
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

func TestWordPressRealInstallLoginMailpitAndHostEdit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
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

	// Reuse shared /tmp WP cache across integration runs so we don't re-download 27MB repeatedly.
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
	project := "woodev-test-gemini-wp01-" + hex.EncodeToString(rnd[:])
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
		WP:      wpInst,
		ConfigProvider: func(context.Context) site.RuntimeConfig {
			return site.RuntimeConfig{
				DefaultSuffix:  ".localhost",
				DefaultRuntime: "php-8.3",
				HTTPPort:       httpPort,
				HTTPSPort:      httpsPort,
			}
		},
	})

	// 1. Create a real WordPress site end-to-end.
	jobID, slug, err := orch.Create(ctx, site.CreateRequest{
		Name:      "My Real WP Shop",
		Kind:      site.KindWordPress,
		WPVersion: "latest",
		AdminUser: "wpadmin",
	}, "test")
	if err != nil {
		t.Fatalf("Create WP site: %v", err)
	}
	j, err := eng.Wait(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != jobs.StatusSucceeded {
		for _, step := range j.Steps {
			t.Logf("step %d %s (%s): err=%q output=%q", step.Seq, step.Name, step.Status, step.ErrorMessage, step.Output)
		}
		t.Fatalf("site.create WP job failed: status=%s err=%s", j.Status, j.ErrorMessage)
	}

	// Persist downloaded WP zip to /tmp cache for future test speed.
	if _, err := os.Stat(sharedCacheZip); err != nil {
		if raw, rErr := os.ReadFile(wpInst.CoreArchivePath("latest")); rErr == nil {
			_ = os.WriteFile(sharedCacheZip, raw, 0o644)
		}
	}

	s, err := orch.Get(ctx, slug)
	if err != nil {
		t.Fatalf("Get site: %v", err)
	}
	adminPass, err := orch.RevealSecret(ctx, slug, site.SecretWPAdminPassword)
	if err != nil || adminPass == "" {
		t.Fatalf("RevealSecret wp_admin_password: %v", err)
	}

	noRedirectClient := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 2. Verify live WordPress homepage returns 200 with site title.
	hostWithPort := fmt.Sprintf("%s:%d", s.Domain, httpPort)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
	req.Host = hostWithPort
	resp, err := noRedirectClient.Do(req)
	if err != nil {
		t.Fatalf("GET homepage: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "My Real WP Shop") {
		t.Fatalf("homepage status=%d, expected 200 with site title; body snippet=%q", resp.StatusCode, string(body[:min(300, len(body))]))
	}

	// 3. Verify real WordPress admin login succeeds via POST /wp-login.php.
	loginForm := url.Values{
		"log":         {"wpadmin"},
		"pwd":         {adminPass},
		"wp-submit":   {"Log In"},
		"redirect_to": {fmt.Sprintf("http://%s:%d/wp-admin/", s.Domain, httpPort)},
		"testcookie":  {"1"},
	}
	loginReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/wp-login.php", httpPort), strings.NewReader(loginForm.Encode()))
	loginReq.Host = hostWithPort
	loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginReq.AddCookie(&http.Cookie{Name: "wordpress_test_cookie", Value: "WP%20Cookie%20check"})
	loginResp, err := noRedirectClient.Do(loginReq)
	if err != nil {
		t.Fatalf("POST wp-login.php: %v", err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusFound {
		t.Fatalf("wp-login.php status=%d, want 302 redirect to /wp-admin/", loginResp.StatusCode)
	}
	loggedInCookie := false
	for _, c := range loginResp.Cookies() {
		if strings.HasPrefix(c.Name, "wordpress_logged_in_") {
			loggedInCookie = true
			break
		}
	}
	if !loggedInCookie {
		t.Fatalf("expected wordpress_logged_in_* cookie after login; got cookies=%v", loginResp.Cookies())
	}

	// 4. Verify WordPress password reset email arrives in Mailpit!
	resetForm := url.Values{
		"user_login": {"wpadmin"},
		"wp-submit":  {"Get New Password"},
	}
	resetReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/wp-login.php?action=lostpassword", httpPort), strings.NewReader(resetForm.Encode()))
	resetReq.Host = hostWithPort
	resetReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resetResp, err := noRedirectClient.Do(resetReq)
	if err != nil {
		t.Fatalf("POST lostpassword: %v", err)
	}
	_ = resetResp.Body.Close()

	mpClient := stack.NewMailpitClient(fmt.Sprintf("http://127.0.0.1:%d", mailpitPort))
	mailFound := false
	for i := 0; i < 25; i++ {
		msgs, mErr := mpClient.ListMessages(ctx)
		if mErr == nil {
			for _, m := range msgs.Messages {
				if strings.Contains(strings.ToLower(m.Subject), "password reset") {
					mailFound = true
					break
				}
			}
		}
		if mailFound {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !mailFound {
		msgs, _ := mpClient.ListMessages(ctx)
		t.Fatalf("expected WordPress Password Reset email in Mailpit; got %+v", msgs)
	}

	// 5. Verify ADR-004 host-editability: host user can directly append a comment to PHP-created wp-config.php without sudo!
	wpConfigPath := filepath.Join(paths.SiteDir(slug), "public", "wp-config.php")
	f, err := os.OpenFile(wpConfigPath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatalf("ADR-004 host-editability failed on PHP-created wp-config.php: %v", err)
	}
	_, wErr := f.WriteString("\n// edited cleanly by host user (ADR-004 verified)\n")
	_ = f.Close()
	if wErr != nil {
		t.Fatalf("host write to wp-config.php failed: %v", wErr)
	}
}

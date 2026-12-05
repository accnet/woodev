//go:build integration

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/api"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/site"
)

func TestCLISiteWPLogsEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	tmp := t.TempDir()
	_ = os.Chmod(tmp, 0o711)
	binPath := filepath.Join(tmp, "woodev")
	wsDir := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(wsDir, 0o755)
	_ = os.Chmod(wsDir, 0o711)
	sockPath := filepath.Join(tmp, "woodev.sock")

	// Reuse cached WordPress zip if present on host.
	if st, err := os.Stat("/tmp/woodev-test-wp-latest.zip"); err == nil && st.Size() > 1000000 {
		dstDir := filepath.Join(wsDir, "cache", "wp", "latest")
		_ = os.MkdirAll(dstDir, 0o755)
		if in, err := os.Open("/tmp/woodev-test-wp-latest.zip"); err == nil {
			if out, err := os.Create(filepath.Join(dstDir, "wordpress.zip")); err == nil {
				_, _ = io.Copy(out, in)
				_ = out.Close()
			}
			_ = in.Close()
		}
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.CommandContext(ctx, "go", "build", "-o", binPath, "./cmd/woodev")
	buildCmd.Dir = repoRoot
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build woodev: %v\n%s", err, out)
	}

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-cli01-" + hex.EncodeToString(rnd[:])
	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	runCLI := func(args ...string) (string, error) {
		base := []string{
			"--workspace", wsDir,
			"--socket", sockPath,
			"--port", strconv.Itoa(panelPort),
		}
		cmd := exec.CommandContext(ctx, binPath, append(base, args...)...)
		cmd.Env = append(os.Environ(), "WOODEV_PROJECT_NAME="+project)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// 1. Initialize workspace & start full shared stack via `woodev init`.
	if out, err := runCLI(
		"init",
		"--project", project,
		"--http-port", strconv.Itoa(httpPort),
		"--https-port", strconv.Itoa(httpsPort),
		"--mailpit-port", strconv.Itoa(mailpitPort),
		"--domain-suffix", ".localhost",
		"--json",
	); err != nil {
		t.Fatalf("woodev init failed: %v\n%s", err, out)
	}

	// Capture daemon PID for cleanup + compose down cleanup.
	stOut, err := runCLI("status", "--json", "--no-autostart")
	if err != nil {
		t.Fatalf("woodev status failed: %v\n%s", err, stOut)
	}
	var st api.StatusResponse
	if err := json.Unmarshal([]byte(stOut), &st); err != nil {
		t.Fatalf("parse status json: %v\n%s", err, stOut)
	}
	t.Cleanup(func() {
		if st.PID > 0 {
			if p, err := os.FindProcess(st.PID); err == nil {
				_ = p.Signal(syscall.SIGTERM)
			}
		}
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanCancel()
		composePath := filepath.Join(wsDir, "generated", "compose", "compose.yaml")
		if _, err := os.Stat(composePath); err == nil {
			_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "compose", "-p", project, "-f", composePath, "down", "-v", "--remove-orphans")
		}
	})

	// 2. Create a WordPress website via `woodev site create`.
	createOut, err := runCLI("site", "create", "CLI Shop", "--slug", "cli-shop", "--kind", "wp", "--json")
	if err != nil {
		t.Fatalf("woodev site create failed: %v\n%s", err, createOut)
	}
	if !strings.Contains(createOut, `"slug": "cli-shop"`) {
		t.Fatalf("unexpected site create JSON:\n%s", createOut)
	}

	// 3. `woodev site list` (table + JSON) & `woodev site info cli-shop`.
	listTable, err := runCLI("site", "list")
	if err != nil {
		t.Fatalf("woodev site list failed: %v\n%s", err, listTable)
	}
	if !strings.Contains(listTable, "cli-shop") || !strings.Contains(listTable, "cli-shop.localhost") {
		t.Fatalf("unexpected site list table:\n%s", listTable)
	}
	listJSONOut, err := runCLI("site", "list", "--json")
	if err != nil {
		t.Fatalf("woodev site list --json failed: %v\n%s", err, listJSONOut)
	}
	var listed []site.Site
	if err := json.Unmarshal([]byte(listJSONOut), &listed); err != nil || len(listed) != 1 || listed[0].Slug != "cli-shop" {
		t.Fatalf("unexpected site list JSON: err=%v sites=%+v", err, listed)
	}
	infoOut, err := runCLI("site", "info", "cli-shop")
	if err != nil || !strings.Contains(infoOut, "cli-shop.localhost") {
		t.Fatalf("woodev site info failed: err=%v out=%s", err, infoOut)
	}

	// 4. `woodev wp cli-shop -- option get home` & non-root UID check!
	wpHome, err := runCLI("wp", "cli-shop", "--", "option", "get", "home")
	if err != nil {
		t.Fatalf("woodev wp option get home failed: %v\n%s", err, wpHome)
	}
	wantHome := fmt.Sprintf("http://cli-shop.localhost:%d", httpPort)
	if !strings.Contains(wpHome, wantHome) {
		t.Fatalf("wp option get home = %q, want %q", wpHome, wantHome)
	}
	wpUID, err := runCLI("wp", "cli-shop", "--", "eval", "echo posix_getuid().':'.posix_getgid();")
	if err != nil {
		t.Fatalf("woodev wp uid check failed: %v\n%s", err, wpUID)
	}
	wantUID := fmt.Sprintf("%d:%d", listed[0].UID, listed[0].UID)
	if strings.TrimSpace(wpUID) != wantUID {
		t.Fatalf("WP-CLI ran as %q, want non-root %q", strings.TrimSpace(wpUID), wantUID)
	}

	// 5. `woodev logs --list` & `woodev logs nginx --tail 20` & `woodev logs cli-shop`.
	logListOut, err := runCLI("logs", "--list")
	if err != nil || !strings.Contains(logListOut, "service:nginx") || !strings.Contains(logListOut, "site:cli-shop:php-error") {
		t.Fatalf("woodev logs --list unexpected: err=%v\n%s", err, logListOut)
	}
	if _, err := runCLI("logs", "nginx", "--tail", "10"); err != nil {
		t.Fatalf("woodev logs nginx failed: %v", err)
	}
	// Write a known line to site php-error.log and read it via `woodev logs cli-shop --json`.
	phpErrPath := filepath.Join(wsDir, "sites", "cli-shop", "logs", "php-error.log")
	if err := os.WriteFile(phpErrPath, []byte("[05-Dec-2026] PHP Warning: cli01_marker_line\n"), 0o644); err != nil {
		t.Fatalf("write php-error.log: %v", err)
	}
	siteLogOut, err := runCLI("logs", "cli-shop", "--source", "php-error", "--json")
	if err != nil || !strings.Contains(siteLogOut, "cli01_marker_line") {
		t.Fatalf("woodev logs cli-shop failed: err=%v\n%s", err, siteLogOut)
	}

	// 6. Disable -> Enable -> Delete (confirm guard + --yes).
	if out, err := runCLI("site", "disable", "cli-shop"); err != nil {
		t.Fatalf("woodev site disable failed: %v\n%s", err, out)
	}
	if out, err := runCLI("site", "enable", "cli-shop"); err != nil {
		t.Fatalf("woodev site enable failed: %v\n%s", err, out)
	}
	if _, err := runCLI("site", "delete", "cli-shop"); err == nil {
		t.Fatal("expected site delete without --yes in non-TTY mode to fail")
	}
	if out, err := runCLI("site", "delete", "cli-shop", "--yes", "--export-db"); err != nil {
		t.Fatalf("woodev site delete --yes failed: %v\n%s", err, out)
	}
	afterDel, err := runCLI("site", "list", "--json")
	if err != nil {
		t.Fatalf("woodev site list after delete: %v", err)
	}
	var afterSites []site.Site
	if err := json.Unmarshal([]byte(afterDel), &afterSites); err != nil || len(afterSites) != 0 {
		t.Fatalf("expected 0 sites after delete, got %+v (err=%v)", afterSites, err)
	}
}

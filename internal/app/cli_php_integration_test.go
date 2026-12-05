//go:build integration

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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
)

func TestCLIPHPCommandsEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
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
	project := "woodev-test-gemini-cli02-" + hex.EncodeToString(rnd[:])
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

	// 1. Init stack.
	if out, err := runCLI("init", "--project", project,
		"--http-port", strconv.Itoa(httpPort),
		"--https-port", strconv.Itoa(httpsPort),
		"--mailpit-port", strconv.Itoa(mailpitPort),
		"--domain-suffix", ".localhost", "--json",
	); err != nil {
		t.Fatalf("woodev init failed: %v\n%s", err, out)
	}

	stOut, err := runCLI("status", "--json", "--no-autostart")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, stOut)
	}
	var st api.StatusResponse
	_ = json.Unmarshal([]byte(stOut), &st)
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

	// 2. `woodev php list` & `woodev php install 8.2`
	listOut, err := runCLI("php", "list")
	if err != nil || !strings.Contains(listOut, "php-8.3") {
		t.Fatalf("woodev php list failed: %v\n%s", err, listOut)
	}
	if out, err := runCLI("php", "install", "8.2"); err != nil {
		t.Fatalf("woodev php install 8.2 failed: %v\n%s", err, out)
	}

	// 3. Create blank site, switch to 8.2 via `woodev php set`, execute non-root `woodev php <slug> -- -r ...`!
	if out, err := runCLI("site", "create", "CLI PHP", "--slug", "cli-php", "--kind", "blank"); err != nil {
		t.Fatalf("site create: %v\n%s", err, out)
	}
	if out, err := runCLI("php", "set", "cli-php", "8.2"); err != nil {
		t.Fatalf("woodev php set cli-php 8.2 failed: %v\n%s", err, out)
	}
	phpOut, err := runCLI("php", "cli-php", "--", "-r", "echo PHP_MAJOR_VERSION.'.'.PHP_MINOR_VERSION.':'.posix_getuid();")
	if err != nil {
		t.Fatalf("woodev php cli-php failed: %v\n%s", err, phpOut)
	}
	if !strings.HasPrefix(strings.TrimSpace(phpOut), "8.2:2000") {
		t.Fatalf("expected 8.2:<non-root uid>, got %q", strings.TrimSpace(phpOut))
	}

	// 4. Switch back to 8.3 and remove 8.2 cleanly!
	if out, err := runCLI("php", "set", "cli-php", "8.3"); err != nil {
		t.Fatalf("woodev php set cli-php 8.3 failed: %v\n%s", err, out)
	}
	if out, err := runCLI("php", "remove", "8.2"); err != nil {
		t.Fatalf("woodev php remove 8.2 failed: %v\n%s", err, out)
	}
}

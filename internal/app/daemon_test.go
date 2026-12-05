package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/api"
	"github.com/accnet/woodev/internal/core"
)

func TestInstanceLockRejectsSecondAcquisitionWithPID(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "state", "woodev.lock")

	l1, err := AcquireInstanceLock(lockPath)
	if err != nil {
		t.Fatalf("first AcquireInstanceLock: %v", err)
	}
	defer func() { _ = l1.Release() }()

	_, err = AcquireInstanceLock(lockPath)
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("second AcquireInstanceLock err = %v, want ErrConflict", err)
	}
	wantPID := fmt.Sprintf("PID %d", os.Getpid())
	if !strings.Contains(err.Error(), wantPID) {
		t.Errorf("conflict error %q does not include %q", err.Error(), wantPID)
	}

	if err := l1.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}

	l2, err := AcquireInstanceLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireInstanceLock after release: %v", err)
	}
	_ = l2.Release()
}

func TestDaemonAndCLIIntegration(t *testing.T) {
	tmp := t.TempDir()
	binPath := filepath.Join(tmp, "woodev")
	wsDir := filepath.Join(tmp, "ws")
	sockPath := filepath.Join(tmp, "woodev.sock")

	// Build real woodev binary from repo root
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/woodev")
	buildCmd.Dir = repoRoot
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build woodev failed: %v\n%s", err, out)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	// 1. Start daemon #1 via `woodev serve`
	serve1 := exec.Command(binPath, "serve", "--workspace", wsDir, "--socket", sockPath, "--port", strconv.Itoa(port))
	if err := serve1.Start(); err != nil {
		t.Fatalf("start serve1: %v", err)
	}
	t.Cleanup(func() {
		if serve1.Process != nil {
			_ = serve1.Process.Signal(syscall.SIGTERM)
			_, _ = serve1.Process.Wait()
		}
	})

	// Wait for socket to come up
	cli := api.NewClient(sockPath, "0.1.0-dev")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := cli.Ping(context.Background()); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Verify Unix socket has strict 0600 mode
	st, err := os.Stat(sockPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("socket perm = %o, want 0600", perm)
	}

	// 2. Start daemon #2 -> must fail with ErrConflict (exit code 4) and report serve1 PID
	serve2 := exec.Command(binPath, "serve", "--workspace", wsDir, "--socket", sockPath, "--port", strconv.Itoa(port))
	out2, err2 := serve2.CombinedOutput()
	if err2 == nil {
		t.Fatalf("expected second `woodev serve` to fail, output: %s", out2)
	}
	var exitErr *exec.ExitError
	if !errors.As(err2, &exitErr) || exitErr.ExitCode() != 4 {
		t.Fatalf("second serve exit code = %v, want 4; output: %s", err2, out2)
	}
	wantPID := fmt.Sprintf("PID %d", serve1.Process.Pid)
	if !strings.Contains(string(out2), wantPID) {
		t.Errorf("second serve output %q missing %q", string(out2), wantPID)
	}

	// 3. `woodev status --json` queries daemon over Unix socket
	statusOut, err := exec.Command(binPath, "status", "--json", "--no-autostart", "--workspace", wsDir, "--socket", sockPath, "--port", strconv.Itoa(port)).CombinedOutput()
	if err != nil {
		t.Fatalf("woodev status failed: %v\n%s", err, statusOut)
	}
	var statusResp api.StatusResponse
	if err := json.Unmarshal(statusOut, &statusResp); err != nil {
		t.Fatalf("parse status json: %v\n%s", err, statusOut)
	}
	if statusResp.PID != serve1.Process.Pid {
		t.Errorf("status PID = %d, want %d", statusResp.PID, serve1.Process.Pid)
	}

	// 4. `woodev open --no-browser` returns valid bootstrap URL that authenticates against panel HTTP
	openOut, err := exec.Command(binPath, "open", "--no-browser", "--workspace", wsDir, "--socket", sockPath, "--port", strconv.Itoa(port)).CombinedOutput()
	if err != nil {
		t.Fatalf("woodev open failed: %v\n%s", err, openOut)
	}
	bootURL := strings.TrimSpace(string(openOut))
	if !strings.HasPrefix(bootURL, fmt.Sprintf("http://127.0.0.1:%d/auth?token=", port)) {
		t.Fatalf("unexpected bootstrap URL: %q", bootURL)
	}
	noRedir := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	authResp, err := noRedir.Get(bootURL)
	if err != nil {
		t.Fatalf("GET bootstrap URL: %v", err)
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusFound {
		t.Errorf("bootstrap URL status = %d, want 302", authResp.StatusCode)
	}

	// 5. Stop daemon #1, then run `woodev status --json` -> CLI auto-starts daemon transparently!
	_ = serve1.Process.Signal(syscall.SIGTERM)
	_, _ = serve1.Process.Wait()
	serve1.Process = nil

	autoOut, err := exec.Command(binPath, "status", "--json", "--workspace", wsDir, "--socket", sockPath, "--port", strconv.Itoa(port)).CombinedOutput()
	if err != nil {
		t.Fatalf("woodev status with auto-start failed: %v\n%s", err, autoOut)
	}
	var autoStatus api.StatusResponse
	if err := json.Unmarshal(autoOut, &autoStatus); err != nil {
		t.Fatalf("parse auto-start status json: %v\n%s", err, autoOut)
	}
	if autoStatus.PID <= 0 {
		t.Fatalf("expected valid auto-started daemon PID, got %d", autoStatus.PID)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(autoStatus.PID); err == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
	})
}

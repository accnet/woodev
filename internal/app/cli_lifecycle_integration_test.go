//go:build integration

package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/accnet/woodev/internal/api"
	"github.com/accnet/woodev/internal/jobs"
)

func TestCLIInitAndStatusEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	binPath := filepath.Join(tmp, "woodev")
	wsDir := filepath.Join(tmp, "ws")
	sockPath := filepath.Join(tmp, "woodev.sock")

	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/woodev")
	buildCmd.Dir = repoRoot
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build woodev: %v\n%s", err, out)
	}

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)
	project := "woodev-test-gemini-onb05"

	// 1. Run `woodev init --no-start --json` (auto-starts daemon, runs real ONB-03 + compose config validation via /api/v1/init!)
	initOut, err := exec.Command(binPath,
		"init",
		"--workspace", wsDir,
		"--socket", sockPath,
		"--port", strconv.Itoa(panelPort),
		"--project", project,
		"--http-port", strconv.Itoa(httpPort),
		"--https-port", strconv.Itoa(httpsPort),
		"--mailpit-port", strconv.Itoa(mailpitPort),
		"--domain-suffix", ".localhost",
		"--no-start",
		"--json",
	).CombinedOutput()
	if err != nil {
		t.Fatalf("woodev init failed: %v\n%s", err, initOut)
	}
	var initJob jobs.Job
	if err := json.Unmarshal(initOut, &initJob); err != nil {
		t.Fatalf("parse init job json: %v\n%s", err, initOut)
	}
	if initJob.Status != jobs.StatusSucceeded || initJob.Type != "onboarding.init" {
		t.Fatalf("unexpected init job: %+v", initJob)
	}

	// Verify compose.yaml was generated and validated cleanly
	if _, err := os.Stat(filepath.Join(wsDir, "generated", "compose", "compose.yaml")); err != nil {
		t.Fatalf("compose.yaml missing after woodev init: %v", err)
	}

	// 2. Run `woodev status --json` -> reports initialized=true and running daemon PID
	stOut, err := exec.Command(binPath,
		"status", "--json", "--no-autostart",
		"--workspace", wsDir,
		"--socket", sockPath,
		"--port", strconv.Itoa(panelPort),
	).CombinedOutput()
	if err != nil {
		t.Fatalf("woodev status failed: %v\n%s", err, stOut)
	}
	var st api.StatusResponse
	if err := json.Unmarshal(stOut, &st); err != nil {
		t.Fatalf("parse status json: %v\n%s", err, stOut)
	}
	t.Cleanup(func() {
		if st.PID > 0 {
			if p, err := os.FindProcess(st.PID); err == nil {
				_ = p.Signal(syscall.SIGTERM)
			}
		}
	})
	if !st.Initialized {
		t.Errorf("expected Initialized=true after woodev init, got %+v", st)
	}

	// 3. Human-readable `woodev status` prints summary
	humanOut, err := exec.Command(binPath,
		"status", "--no-autostart",
		"--workspace", wsDir,
		"--socket", sockPath,
		"--port", strconv.Itoa(panelPort),
	).CombinedOutput()
	if err != nil {
		t.Fatalf("woodev status (human) failed: %v\n%s", err, humanOut)
	}
	if !strings.Contains(string(humanOut), "Initialized:   true") {
		t.Errorf("unexpected human status output:\n%s", humanOut)
	}
}

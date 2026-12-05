//go:build integration

package docker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDockerEngineAndComposeIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	client := NewClient("")
	runner := NewComposeRunner()

	if err := client.Ping(ctx); err != nil {
		t.Fatalf("Docker Ping failed: %v", err)
	}
	ver, err := client.Version(ctx)
	if err != nil || ver.Version == "" {
		t.Fatalf("Docker Version failed: ver=%+v err=%v", ver, err)
	}
	cVer, err := runner.Version(ctx)
	if err != nil || cVer == "" {
		t.Fatalf("Compose Version failed: ver=%q err=%v", cVer, err)
	}
	t.Logf("Docker=%s Compose=%s", ver.Version, cVer)

	var r [4]byte
	_, _ = rand.Read(r[:])
	project := "woodev-test-gemini-" + hex.EncodeToString(r[:])
	composePath := filepath.Join(t.TempDir(), "compose.yaml")

	// Uses nginx:1.27-alpine (already pulled in SPK-02) so test is fast & offline-safe.
	composeYAML := fmt.Sprintf(`name: %s
services:
  app:
    image: nginx:1.27-alpine
    labels:
      dev.woodev.managed: "true"
      dev.woodev.component: "test"
    command: ["sh", "-c", "echo woodev-log-marker && sleep 60"]
`, project)
	if err := os.WriteFile(composePath, []byte(composeYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = runner.Down(context.Background(), project, composePath, true)
	}()

	if err := runner.Config(ctx, project, composePath); err != nil {
		t.Fatalf("Compose Config: %v", err)
	}

	evCtx, evCancel := context.WithCancel(ctx)
	defer evCancel()
	evCh, _ := client.StreamEvents(evCtx, project)

	if err := runner.Up(ctx, project, composePath, false); err != nil {
		t.Fatalf("Compose Up: %v", err)
	}

	// Verify list returns ONLY our managed container (never saas-* or fulfillment-core-*)
	list, err := client.ListContainers(ctx, project)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1 container in %s, got %d", project, len(list))
	}
	cid := list[0].ID

	// Verify event arrived for our project
	seenEvent := false
	deadline := time.After(5 * time.Second)
	for !seenEvent {
		select {
		case ev := <-evCh:
			if ev.Project == project {
				seenEvent = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for Docker container event")
		}
	}

	// Verify exec with explicit UID:GID
	exRes, err := client.Exec(ctx, cid, ExecConfig{
		Cmd:  []string{"id", "-u"},
		User: "20001:20001",
	})
	if err != nil {
		t.Fatalf("Exec id -u: %v", err)
	}
	if strings.TrimSpace(exRes.Stdout) != "20001" || exRes.ExitCode != 0 {
		t.Fatalf("Exec got stdout=%q exit=%d, want 20001/0", exRes.Stdout, exRes.ExitCode)
	}

	// Verify logs stream captures marker
	logStream, err := client.StreamLogs(ctx, cid, LogOptions{Tail: "20"})
	if err != nil {
		t.Fatalf("StreamLogs: %v", err)
	}
	logBytes, _ := io.ReadAll(logStream)
	_ = logStream.Close()
	if !strings.Contains(string(logBytes), "woodev-log-marker") {
		t.Fatalf("StreamLogs missing marker, got %q", string(logBytes))
	}

	// Verify Compose Ps parses cleanly on Compose v5.6
	psList, err := runner.Ps(ctx, project, composePath)
	if err != nil || len(psList) != 1 || psList[0].Service != "app" {
		t.Fatalf("Compose Ps failed: list=%+v err=%v", psList, err)
	}
}

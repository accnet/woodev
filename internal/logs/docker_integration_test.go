//go:build integration

package logs_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/logs"
)

func TestDockerContainerLogFollowAndServerSideFilter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-log01-" + hex.EncodeToString(rnd[:])
	cname := project + "-worker"

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanCancel()
		_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "rm", "-f", cname)
	})

	if _, err := execx.Run(ctx, execx.Options{}, "docker",
		"run", "-d",
		"--name", cname,
		"--label", "dev.woodev.managed=true",
		"--label", "com.docker.compose.project="+project,
		"--label", "com.docker.compose.service=worker",
		"nginx:1.27-alpine",
		"sh", "-c", "echo 'INFO boot ok'; sleep 1; echo '[error] MATCH_LINE_1'; sleep 1; echo 'INFO noise'; echo '[error] MATCH_LINE_2'; sleep 30",
	); err != nil {
		t.Fatalf("start log container: %v", err)
	}

	svc := logs.NewService(core.Paths{Root: t.TempDir()}, project, dock, nil)

	sources, err := svc.ListSources(ctx, "")
	if err != nil {
		t.Fatalf("ListSources: %v", err)
	}
	foundWorker := false
	for _, src := range sources {
		if src.ID == "service:worker" {
			foundWorker = true
		}
	}
	if !foundWorker {
		t.Fatalf("expected service:worker in ListSources; got %+v", sources)
	}

	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()

	var mu sync.Mutex
	var entries []logs.LogEntry
	errCh := make(chan error, 1)
	go func() {
		errCh <- svc.Stream(streamCtx, "service:worker", logs.Filter{
			Level:  "error",
			Query:  "MATCH_LINE",
			Tail:   50,
			Follow: true,
		}, func(e logs.LogEntry) error {
			mu.Lock()
			entries = append(entries, e)
			n := len(entries)
			mu.Unlock()
			if n >= 2 {
				streamCancel()
			}
			return nil
		})
	}()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Stream error: %v", err)
		}
	case <-time.After(15 * time.Second):
		streamCancel()
		t.Fatalf("timed out waiting for 2 filtered Docker log lines")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Level != "error" || !strings.Contains(entries[0].Text, "MATCH_LINE_1") || !strings.Contains(entries[1].Text, "MATCH_LINE_2") {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

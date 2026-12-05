package logs

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
)

func TestResolveSourceSecurityAndLevelFilter(t *testing.T) {
	ws := t.TempDir()
	svc := NewService(core.Paths{Root: ws}, "test", nil, nil)

	for _, evil := range []string{
		"site:../etc:nginx-error",
		"site:shop:../../passwd",
		"service:nginx;rm -rf /",
		"file:/etc/passwd",
		"",
	} {
		if _, err := svc.ResolveSource(context.Background(), evil); err == nil {
			t.Errorf("ResolveSource(%q) should fail", evil)
		}
	}

	src, err := svc.ResolveSource(context.Background(), "site:my-shop:wp-debug")
	if err != nil || !strings.HasSuffix(src.Path, filepath.Join("sites", "my-shop", "logs", "debug.log")) {
		t.Fatalf("ResolveSource valid = %+v err=%v", src, err)
	}

	if DetectLevel("PHP Fatal error: Uncaught Error: Call to undefined function") != "error" {
		t.Errorf("expected PHP Fatal error -> error")
	}
	if DetectLevel("2026/12/05 [warn] 12#12: upstream slow") != "warn" {
		t.Errorf("expected nginx [warn] -> warn")
	}
	if DetectLevel("127.0.0.1 - GET / HTTP/1.1 200") != "info" {
		t.Errorf("expected access log -> info")
	}

	f := Filter{Level: "warn", Query: "timeout"}.Normalized()
	if Matches(LogEntry{Level: "info", Text: "timeout ok"}, f) {
		t.Errorf("info line should not match warn filter")
	}
	if !Matches(LogEntry{Level: "error", Text: "Upstream TIMEOUT reached"}, f) {
		t.Errorf("error line matching query should pass warn filter")
	}
}

func TestTailFileHandlesRotationAndTruncation(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "debug.log")
	if err := os.WriteFile(logPath, []byte("line-1\nline-2\nline-3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var got []string
	done := make(chan error, 1)
	go func() {
		done <- TailFile(ctx, logPath, 2, true, 500, func(line string) error {
			mu.Lock()
			got = append(got, line)
			mu.Unlock()
			return nil
		})
	}()

	waitFor := func(target string) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			for _, l := range got {
				if l == target {
					mu.Unlock()
					return
				}
			}
			mu.Unlock()
			time.Sleep(40 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("timed out waiting for %q; got=%v", target, got)
	}

	// 1. Initial tail=2 should emit line-2 & line-3 (skipping line-1)
	waitFor("line-3")

	// 2. Append live line
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("live-append\n")
	_ = f.Close()
	waitFor("live-append")

	// 3. Log rotation: rename old file and create brand-new inode at logPath!
	if err := os.Rename(logPath, logPath+".1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte("after-rotate-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor("after-rotate-1")

	// 4. In-place truncation (copytruncate): shrink file to 0 then write shorter content!
	if err := os.Truncate(logPath, 0); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := os.WriteFile(logPath, []byte("trunc-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor("trunc-1")

	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("TailFile exited with unexpected err: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, l := range got {
		if l == "line-1" {
			t.Fatalf("tail=2 should not have included line-1; got=%v", got)
		}
	}
}

func TestDownloadSiteFileLog(t *testing.T) {
	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	logDir := filepath.Join(paths.SiteDir("demo-site"), "logs")
	_ = os.MkdirAll(logDir, 0o750)
	_ = os.WriteFile(filepath.Join(logDir, "php-error.log"), []byte("PHP Warning: test\n"), 0o644)

	svc := NewService(paths, "test", nil, nil)
	var buf bytes.Buffer
	name, err := svc.Download(context.Background(), "site:demo-site:php-error", &buf)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if name != "site-demo-site-php-error.log" || buf.String() != "PHP Warning: test\n" {
		t.Fatalf("Download got name=%q body=%q", name, buf.String())
	}
}

//go:build integration

package terminal_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/terminal"
	"github.com/accnet/woodev/internal/web"
)

func TestTerminalWebSocketAuthOriginPTYResizeAndZeroLeakRealContainer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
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
	_ = os.Chmod(ws, 0o711)
	paths := core.Paths{Root: ws}
	if _, err := site.PrepareSiteDir(ctx, paths, "term-shop", 20001); err != nil {
		t.Fatalf("PrepareSiteDir: %v", err)
	}

	usersDir := filepath.Join(ws, "users")
	_ = os.MkdirAll(usersDir, 0o755)
	_ = os.WriteFile(filepath.Join(usersDir, "users"), []byte("site_term_shop:20001\n"), 0o644)

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-term01-" + hex.EncodeToString(rnd[:])
	cname := project + "-php"

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanCancel()
		_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "rm", "-f", cname)
	})

	if _, err := execx.Run(ctx, execx.Options{}, "docker",
		"run", "-d",
		"--name", cname,
		"--label", "dev.woodev.managed=true",
		"--label", "com.docker.compose.project="+project,
		"--label", "com.docker.compose.service=php-8.3",
		"-v", paths.SitesDir()+":/srv/sites:rw",
		"-v", usersDir+":/etc/woodev-users:ro",
		art.ImageTag,
		"sleep", "120",
	); err != nil {
		t.Fatalf("start php container: %v", err)
	}
	// Wait briefly for entrypoint user sync.
	time.Sleep(500 * time.Millisecond)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	termSvc := terminal.NewService(project, dock, func(_ context.Context, slug string) (*site.Site, error) {
		if slug != "term-shop" {
			return nil, core.NotFoundError("not found", "", nil)
		}
		return &site.Site{
			Slug:      "term-shop",
			RuntimeID: "php-8.3",
			UID:       20001,
			Lifecycle: site.LifecycleReady,
		}, nil
	}, nil)

	srv := web.NewServer(port, "term01-tok", nil)
	srv.Terminal = termSvc

	srvCtx, srvCancel := context.WithCancel(ctx)
	defer srvCancel()
	go func() { _ = srv.ListenAndServe(srvCtx) }()
	time.Sleep(150 * time.Millisecond)

	wsURL := fmt.Sprintf("ws://127.0.0.1:%d/terminal/site/term-shop", port)
	goodOrigin := fmt.Sprintf("http://127.0.0.1:%d", port)

	// 1. Unauthenticated WS dial MUST fail with 401!
	_, respNoAuth, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {goodOrigin}},
	})
	if err == nil || respNoAuth == nil || respNoAuth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without session cookie; err=%v resp=%v", err, respNoAuth)
	}

	// Authenticate via /auth to get valid signed woodev_session cookie.
	noRedir := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	authResp, err := noRedir.Get(fmt.Sprintf("http://127.0.0.1:%d/auth?token=term01-tok", port))
	if err != nil {
		t.Fatal(err)
	}
	_ = authResp.Body.Close()
	var cookieHeader []string
	for _, c := range authResp.Cookies() {
		cookieHeader = append(cookieHeader, c.Name+"="+c.Value)
	}
	cookieStr := strings.Join(cookieHeader, "; ")

	// 2. Cross-origin WS dial with valid cookie MUST fail with 403!
	_, respBadOrig, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Origin": {"http://evil.example"},
			"Cookie": {cookieStr},
		},
	})
	if err == nil || respBadOrig == nil || respBadOrig.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin WS; err=%v resp=%v", err, respBadOrig)
	}

	// 3. Authenticated WS with valid localhost Origin -> test id, pwd, resize, and clean teardown!
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Origin": {goodOrigin},
			"Cookie": {cookieStr},
		},
	})
	if err != nil {
		t.Fatalf("authenticated WS dial: %v", err)
	}

	outCh := make(chan string, 64)
	go func() {
		for {
			_, data, rErr := conn.Read(ctx)
			if rErr != nil {
				return
			}
			outCh <- string(data)
		}
	}()

	var transcript strings.Builder
	waitContains := func(needle string) {
		t.Helper()
		deadline := time.After(6 * time.Second)
		for {
			if strings.Contains(transcript.String(), needle) {
				return
			}
			select {
			case chunk := <-outCh:
				transcript.WriteString(chunk)
			case <-deadline:
				t.Fatalf("timed out waiting for %q in terminal output:\n%s", needle, transcript.String())
			}
		}
	}

	// Verify non-root UID & GID (SPK-09 critical security check!)
	if err := conn.Write(ctx, websocket.MessageText, []byte("id\n")); err != nil {
		t.Fatal(err)
	}
	waitContains("uid=20001")
	waitContains("gid=20001")
	if strings.Contains(transcript.String(), "gid=0(root)") {
		t.Fatalf("SECURITY VIOLATION: terminal session has gid=0(root):\n%s", transcript.String())
	}

	// Verify WorkingDir
	if err := conn.Write(ctx, websocket.MessageText, []byte("pwd\n")); err != nil {
		t.Fatal(err)
	}
	waitContains("/srv/sites/term-shop/public")

	// Verify TTY Resize via JSON control frame
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":120,"rows":40}`)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := conn.Write(ctx, websocket.MessageText, []byte("stty size\n")); err != nil {
		t.Fatal(err)
	}
	waitContains("40 120")

	// Close WebSocket and verify ZERO leaked bash processes inside container!
	_ = conn.Close(websocket.StatusNormalClosure, "done")
	time.Sleep(500 * time.Millisecond)

	psRes, err := dock.Exec(ctx, cname, docker.ExecConfig{
		User: "0:0",
		Cmd:  []string{"ps", "-eo", "comm"},
	})
	if err != nil {
		t.Fatal(err)
	}
	leakedBash := 0
	for _, line := range strings.Split(psRes.Stdout, "\n") {
		if strings.TrimSpace(line) == "bash" {
			leakedBash++
		}
	}
	if leakedBash != 0 {
		t.Fatalf("expected 0 leaked bash processes after WS close, got %d:\n%s", leakedBash, psRes.Stdout)
	}
}

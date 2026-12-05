//go:build integration

package stack_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/stack"
)

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestMailpitReceivesPHPMailFromManagedRuntime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	eng := docker.NewClient("")
	if err := eng.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	art, _, err := runtime.EnsureImage(ctx, eng, "8.3", nil)
	if err != nil {
		t.Fatalf("EnsureImage php-8.3: %v", err)
	}

	ws := t.TempDir()
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	suffix := hex.EncodeToString(rnd[:])
	project := "woodev-test-gemini-mail-" + suffix
	netName := project + "_net"
	mailpitName := project + "-mailpit"
	phpName := project + "-php"
	mailpitPort := freeTCPPort(t)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanCancel()
		_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "rm", "-f", phpName, mailpitName)
		_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "network", "rm", netName)
	})

	if _, err := execx.Run(ctx, execx.Options{}, "docker",
		"network", "create", "--label", "dev.woodev.managed=true", "--label", "com.docker.compose.project="+project, netName,
	); err != nil {
		t.Fatalf("network create: %v", err)
	}

	if _, err := execx.Run(ctx, execx.Options{}, "docker",
		"run", "-d",
		"--name", mailpitName,
		"--network", netName,
		"--network-alias", "mailpit",
		"--label", "dev.woodev.managed=true",
		"--label", "com.docker.compose.project="+project,
		"-p", fmt.Sprintf("127.0.0.1:%d:8025", mailpitPort),
		"axllent/mailpit:latest",
	); err != nil {
		t.Fatalf("start mailpit: %v", err)
	}

	// Prepare users file so woodev-entrypoint.sh creates site_shop (UID 20001).
	usersDir := filepath.Join(ws, "users")
	if err := os.MkdirAll(usersDir, 0o755); err != nil {
		t.Fatalf("mkdir usersDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(usersDir, "users"), []byte("site_shop:20001\n"), 0o644); err != nil {
		t.Fatalf("write users file: %v", err)
	}

	if _, err := execx.Run(ctx, execx.Options{}, "docker",
		"run", "-d",
		"--name", phpName,
		"--network", netName,
		"--label", "dev.woodev.managed=true",
		"--label", "com.docker.compose.project="+project,
		"-v", usersDir+":/etc/woodev-users:ro",
		art.ImageTag,
		"sleep", "120",
	); err != nil {
		t.Fatalf("start php container: %v", err)
	}

	// Wait for Mailpit HTTP API readiness.
	mpClient := stack.NewMailpitClient(fmt.Sprintf("http://127.0.0.1:%d", mailpitPort))
	ready := false
	for i := 0; i < 30; i++ {
		if _, err := mpClient.ListMessages(ctx); err == nil {
			ready = true
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("mailpit API did not become ready on port %d", mailpitPort)
	}

	// Send a simulated WordPress password reset email from non-root site UID 20001:20001.
	phpScript := `$ok = mail("admin@shop.localhost", "[Shop] Password Reset", "Someone requested a password reset for your account.", "From: wordpress@shop.localhost\r\n"); if (!$ok) { fwrite(STDERR, "mail() returned false\n"); exit(1); }`
	res, err := eng.Exec(ctx, phpName, docker.ExecConfig{
		User: "20001:20001",
		Cmd:  []string{"php", "-r", phpScript},
	})
	if err != nil {
		t.Fatalf("docker exec php mail(): %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("php mail() failed (exit=%d): stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}

	// Verify email arrived in Mailpit inbox.
	var found bool
	for i := 0; i < 20; i++ {
		msgs, err := mpClient.ListMessages(ctx)
		if err == nil && len(msgs.Messages) > 0 {
			for _, m := range msgs.Messages {
				if m.Subject == "[Shop] Password Reset" && len(m.To) > 0 && strings.EqualFold(m.To[0].Address, "admin@shop.localhost") {
					found = true
					break
				}
			}
		}
		if found {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !found {
		msgs, _ := mpClient.ListMessages(ctx)
		t.Fatalf("expected password reset email in Mailpit; got %+v", msgs)
	}
}

//go:build integration

package dns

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

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
)

func randHex3() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return p
}

func TestContainerCurlLoopbackLocalhostAndTestDomains(t *testing.T) {
	ctx := context.Background()
	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}
	comp := docker.NewComposeRunner()

	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	project := "woodev-test-gemini-dns01-" + randHex3()
	httpPort := freePort(t)

	_ = os.MkdirAll(paths.ComposeDir(), 0o750)
	_ = os.MkdirAll(paths.NginxDir(), 0o755)
	_ = os.WriteFile(filepath.Join(paths.NginxDir(), "sites.conf"), []byte(fmt.Sprintf(`
server {
    listen %d;
    listen [::]:%d;
    server_name shop.localhost;
    location / { return 200 "LOCALHOST-OK"; }
}
server {
    listen %d;
    listen [::]:%d;
    server_name blog.test;
    location / { return 200 "TEST-OK"; }
}
`, httpPort, httpPort, httpPort, httpPort)), 0o644)

	composeYAML := fmt.Sprintf(`name: %q
services:
  nginx:
    image: "nginx:1.27-alpine"
    labels:
      dev.woodev.managed: "true"
      dev.woodev.project: %q
      dev.woodev.service: "nginx"
    ports:
      - "127.0.0.1:%d:%d"
    volumes:
      - "%s:/etc/nginx/conf.d:ro"
    networks:
      woodev_net:
        aliases:
          - "nginx"
  php:
    image: "php:8.3-fpm"
    command: ["php-fpm", "-F"]
    labels:
      dev.woodev.managed: "true"
      dev.woodev.project: %q
      dev.woodev.service: "php"
    networks:
      - woodev_net
networks:
  woodev_net:
    driver: bridge
    labels:
      dev.woodev.managed: "true"
      dev.woodev.project: %q
`, project, project, httpPort, httpPort, paths.NginxDir(), project, project)
	_ = os.WriteFile(paths.ComposeFile(), []byte(composeYAML), 0o640)
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = comp.Down(cleanCtx, project, paths.ComposeFile(), true)
	})

	if err := comp.Up(ctx, project, paths.ComposeFile(), false); err != nil {
		t.Fatalf("compose up: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	mgr := NewManager(project, dock)
	if err := mgr.SyncNginxAliases(ctx, []string{"shop.localhost", "blog.test"}); err != nil {
		t.Fatalf("SyncNginxAliases: %v", err)
	}

	// Locate PHP container and test BOTH .test direct DNS AND .localhost via CURLOPT_CONNECT_TO -> nginx!
	list, err := dock.ListContainers(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	var phpID string
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == "php" {
			phpID = c.ID
		}
	}
	if phpID == "" {
		t.Fatal("php container not found")
	}

	// 1. Direct PHP cURL to blog.test:<httpPort> (uses Docker network alias on woodev_net)
	resTest, err := dock.Exec(ctx, phpID, docker.ExecConfig{
		User: "33:33",
		Cmd: []string{
			"php", "-r",
			fmt.Sprintf(`$ch = curl_init("http://blog.test:%d/"); curl_setopt($ch, CURLOPT_RETURNTRANSFER, true); echo curl_exec($ch);`, httpPort),
		},
	})
	if err != nil || strings.TrimSpace(resTest.Stdout) != "TEST-OK" {
		t.Fatalf("PHP cURL to blog.test failed: res=%+v err=%v", resTest, err)
	}

	// 2. PHP cURL to shop.localhost:<httpPort> using exact CURLOPT_CONNECT_TO logic from woodev-loopback.php
	resLocal, err := dock.Exec(ctx, phpID, docker.ExecConfig{
		User: "33:33",
		Cmd: []string{
			"php", "-r",
			fmt.Sprintf(`$ch = curl_init("http://shop.localhost:%d/"); curl_setopt($ch, CURLOPT_RETURNTRANSFER, true); curl_setopt($ch, CURLOPT_CONNECT_TO, ["shop.localhost:%d:nginx:%d"]); echo curl_exec($ch);`, httpPort, httpPort, httpPort),
		},
	})
	if err != nil || strings.TrimSpace(resLocal.Stdout) != "LOCALHOST-OK" {
		t.Fatalf("PHP cURL to shop.localhost via CURLOPT_CONNECT_TO failed: res=%+v err=%v", resLocal, err)
	}
}

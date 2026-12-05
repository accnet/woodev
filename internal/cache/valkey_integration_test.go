//go:build integration

package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
)

func TestValkeyPerSiteACLIsolationAndLiveACLLoad(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)
	paths := core.Paths{Root: ws}
	mgr := NewManager(paths, "", dock)

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-rds01-" + hex.EncodeToString(rnd[:])
	mgr.Project = project
	cname := project + "-redis"

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanCancel()
		_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "rm", "-f", cname)
	})

	// Seed valkey.conf and initial users.acl with site-a.
	_ = os.MkdirAll(paths.ValkeyDir(), 0o755)
	_ = os.WriteFile(filepath.Join(paths.ValkeyDir(), "valkey.conf"), []byte("databases 256\naclfile /etc/valkey/users.acl\nappendonly no\nsave \"\"\n"), 0o644)
	passA := "SiteAlphaRedisPass12345678"
	passB := "SiteBetaRedisPass123456789"
	if err := mgr.SyncACLs(ctx, []SiteACLEntry{{Slug: "site-a", RedisDB: 1, Password: passA}}); err != nil {
		t.Fatalf("initial SyncACLs: %v", err)
	}

	// Start Valkey 8 container.
	if _, err := execx.Run(ctx, execx.Options{}, "docker", "run", "-d",
		"--name", cname,
		"--label", "dev.woodev.managed=true",
		"--label", "com.docker.compose.project="+project,
		"--label", "com.docker.compose.service=redis",
		"-v", paths.ValkeyDir()+":/etc/valkey:ro",
		"valkey/valkey:8-alpine",
		"valkey-server", "/etc/valkey/valkey.conf",
	); err != nil {
		t.Fatalf("start valkey: %v", err)
	}
	time.Sleep(800 * time.Millisecond)

	runAs := func(user, pass string, cmds ...string) string {
		var sb strings.Builder
		if user != "" {
			fmt.Fprintf(&sb, "AUTH %s %s\n", user, pass)
		}
		for _, c := range cmds {
			sb.WriteString(c + "\n")
		}
		res, err := dock.Exec(ctx, cname, docker.ExecConfig{
			Cmd:   []string{"valkey-cli", "--no-raw"},
			Stdin: strings.NewReader(sb.String()),
		})
		if err != nil {
			t.Fatalf("valkey-cli exec: %v", err)
		}
		return res.Stdout
	}

	// 1. Anonymous user can PING (for healthcheck) but is denied GET/SET/FLUSHALL!
	anonOut := runAs("", "", "PING", "GET site-a:foo", "FLUSHALL")
	if !strings.Contains(anonOut, "PONG") || !strings.Contains(anonOut, "NOPERM") {
		t.Fatalf("unexpected anonymous ACL response:\n%s", anonOut)
	}

	// 2. Dynamically add site-b via SyncACLs -> live ACL LOAD without restarting container!
	beforeInfo, err := dock.InspectContainer(ctx, cname)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SyncACLs(ctx, []SiteACLEntry{
		{Slug: "site-a", RedisDB: 1, Password: passA},
		{Slug: "site-b", RedisDB: 2, Password: passB},
	}); err != nil {
		t.Fatalf("live SyncACLs with site-b: %v", err)
	}
	afterInfo, err := dock.InspectContainer(ctx, cname)
	if err != nil || beforeInfo.ID != afterInfo.ID {
		t.Fatalf("container should NOT have restarted during ACL LOAD")
	}

	// 3. site-a and site-b read/write their own prefixed keys in DB 1 & DB 2.
	outA := runAs("site_site_a", passA, "SELECT 1", "SET site-a:home http://site-a.localhost", "GET site-a:home")
	if !strings.Contains(outA, "http://site-a.localhost") {
		t.Fatalf("site-a read/write failed:\n%s", outA)
	}
	outB := runAs("site_site_b", passB, "SELECT 2", "SET site-b:home http://site-b.localhost", "GET site-b:home")
	if !strings.Contains(outB, "http://site-b.localhost") {
		t.Fatalf("site-b read/write failed:\n%s", outB)
	}

	// 4. Cross-site access & dangerous commands MUST be blocked with NOPERM!
	crossOut := runAs("site_site_a", passA, "SELECT 2", "GET site-b:home", "FLUSHALL", "CONFIG GET dir")
	if strings.Contains(crossOut, "http://site-b.localhost") || strings.Count(crossOut, "NOPERM") < 3 {
		t.Fatalf("expected NOPERM on cross-site read, FLUSHALL, and CONFIG GET:\n%s", crossOut)
	}

	// 5. FlushSiteDB(1) clears ONLY DB 1 while DB 2 retains site-b's key!
	if err := mgr.FlushSiteDB(ctx, 1); err != nil {
		t.Fatalf("FlushSiteDB(1): %v", err)
	}
	st1, err := mgr.SiteDBStats(ctx, 1)
	if err != nil || !st1.Connected || st1.KeyCount != 0 {
		t.Fatalf("expected DB 1 empty after FlushSiteDB(1), got %+v err=%v", st1, err)
	}
	st2, err := mgr.SiteDBStats(ctx, 2)
	if err != nil || st2.KeyCount != 1 {
		t.Fatalf("expected DB 2 untouched (1 key) after FlushSiteDB(1), got %+v err=%v", st2, err)
	}
}

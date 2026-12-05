package terminal

import (
	"errors"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/site"
)

func TestBuildSiteExecConfigEnforcesNonRootUIDAndSiteIsolation(t *testing.T) {
	// Root and non-site UIDs MUST be rejected strictly (TERM-01 security AC).
	for _, badUID := range []int{0, 1, 33, 1000, 20000, 60000, -1} {
		_, err := BuildSiteExecConfig(site.Site{Slug: "my-shop", UID: badUID})
		if !errors.Is(err, core.ErrValidation) {
			t.Errorf("BuildSiteExecConfig(uid=%d) err = %v, want ErrValidation", badUID, err)
		}
	}

	cfg, err := BuildSiteExecConfig(site.Site{Slug: "my-shop", UID: 20005})
	if err != nil {
		t.Fatalf("BuildSiteExecConfig valid: %v", err)
	}
	if cfg.User != "20005:20005" {
		t.Errorf("User = %q, want 20005:20005 (explicit UID:GID required per SPK-09)", cfg.User)
	}
	if cfg.WorkingDir != "/srv/sites/my-shop/public" {
		t.Errorf("WorkingDir = %q", cfg.WorkingDir)
	}
	if !cfg.TTY {
		t.Errorf("expected TTY=true")
	}
	joinedEnv := strings.Join(cfg.Env, "\n")
	if !strings.Contains(joinedEnv, "HOME=/srv/sites/my-shop/tmp") || !strings.Contains(joinedEnv, "PS1=woodev@my-shop:") {
		t.Errorf("unexpected Env: %v", cfg.Env)
	}
}

func TestParseControlFrameAndOriginAllowlist(t *testing.T) {
	msg, ok := ParseControlFrame([]byte(`{"type":"resize","cols":120,"rows":40}`))
	if !ok || msg.Type != "resize" || msg.Cols != 120 || msg.Rows != 40 {
		t.Fatalf("ParseControlFrame valid resize = %+v ok=%v", msg, ok)
	}
	if _, ok := ParseControlFrame([]byte(`{"type":"resize","cols":9999,"rows":40}`)); ok {
		t.Errorf("oversized resize should be rejected")
	}
	if _, ok := ParseControlFrame([]byte("ls -la\n")); ok {
		t.Errorf("plain command should not be parsed as control frame")
	}

	allowed := []string{"http://127.0.0.1:7070", "http://localhost:7070"}
	if !isAllowedOrigin("http://127.0.0.1:7070", allowed) {
		t.Errorf("valid loopback origin should be allowed")
	}
	for _, bad := range []string{"", "http://evil.example", "http://127.0.0.1:9999", "https://127.0.0.1:7070"} {
		if isAllowedOrigin(bad, allowed) {
			t.Errorf("origin %q must be rejected", bad)
		}
	}
}

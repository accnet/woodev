package mounts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateHostPathSecurityRules(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "WooDev")
	repoA := filepath.Join(base, "repos", "plugin-a")
	repoSub := filepath.Join(repoA, "sub")
	filePath := filepath.Join(base, "not-a-dir.txt")
	_ = os.MkdirAll(filepath.Join(ws, "sites", "shop"), 0o755)
	_ = os.MkdirAll(repoSub, 0o755)
	_ = os.WriteFile(filePath, []byte("hi"), 0o644)

	// Valid external directory passes.
	got, err := ValidateHostPath(repoA, ws, nil)
	if err != nil {
		t.Fatalf("expected valid repoA, got err: %v", err)
	}
	if got == "" {
		t.Fatal("expected resolved path")
	}

	// Reject forbidden roots, files, workspace overlap, and nested mounts.
	bad := []string{
		"",
		"relative/path",
		"/",
		"/etc",
		"/tmp",
		filePath,
		ws,
		filepath.Join(ws, "sites", "shop"),
		base, // parent of workspace!
	}
	for _, p := range bad {
		if _, err := ValidateHostPath(p, ws, nil); err == nil {
			t.Errorf("expected ValidateHostPath(%q) to fail", p)
		}
	}

	// Reject nested overlap with existing mount, but ALLOW exact same path (1 repo mounted in 2 sites!).
	existing := []Mount{{ID: "mnt_1", HostPath: got}}
	if _, err := ValidateHostPath(repoSub, ws, existing); err == nil {
		t.Fatal("expected nested child mount to be rejected")
	}
	if _, err := ValidateHostPath(repoA, ws, existing); err != nil {
		t.Fatalf("expected exact same repo path allowed for multi-site sharing, got: %v", err)
	}
}

func TestResolveTargetRel(t *testing.T) {
	rel, err := ResolveTargetRel(KindPlugin, "/home/dev/src/woo-stripe", "")
	if err != nil || rel != "wp-content/plugins/woo-stripe" {
		t.Fatalf("plugin target: rel=%q err=%v", rel, err)
	}
	rel2, err := ResolveTargetRel(KindTheme, "/home/dev/src/storefront-child", "my-theme")
	if err != nil || rel2 != "wp-content/themes/my-theme" {
		t.Fatalf("theme target: rel=%q err=%v", rel2, err)
	}
	if _, err := ResolveTargetRel(KindCustom, "/home/dev/src/x", "../escape"); err == nil {
		t.Fatal("expected traversal custom target rejected")
	}
	if _, err := ResolveTargetRel(KindCustom, "/home/dev/src/x", "wp-config.php"); err == nil {
		t.Fatal("expected wp-config.php custom target rejected")
	}
}

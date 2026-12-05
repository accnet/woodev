package fsutil

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/core"
)

func TestSafeJoinTable(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	if err := os.MkdirAll(filepath.Join(root, "sites", "shop"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "sites", "shop"), filepath.Join(root, "internal-link")); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		rel     string
		wantErr bool
	}{
		{"normal nested", "sites/shop/public/index.php", false},
		{"current dir", ".", false},
		{"internal symlink", "internal-link/wp-config.php", false},
		{"dotdot escape", "../outside.txt", true},
		{"nested dotdot escape", "sites/../../etc/passwd", true},
		{"absolute path", "/etc/passwd", true},
		{"null byte", "sites/\x00bad", true},
		{"symlink escaping root", "escape-link", true},
		{"nonexistent child under escaping symlink", "escape-link/new-file.txt", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SafeJoin(root, tc.rel)
			if tc.wantErr {
				if err == nil {
					t.Errorf("SafeJoin(%q) = %q, want error", tc.rel, got)
				}
				return
			}
			if err != nil {
				t.Errorf("SafeJoin(%q) unexpected error: %v", tc.rel, err)
			}
		})
	}
}

func TestSafeRemoveAllSymlinkAndMountBoundary(t *testing.T) {
	root := t.TempDir()
	extRepo := t.TempDir()
	extFile := filepath.Join(extRepo, "important.php")
	if err := os.WriteFile(extFile, []byte("precious code"), 0o600); err != nil {
		t.Fatal(err)
	}

	siteDir := filepath.Join(root, "site-a")
	if err := os.MkdirAll(filepath.Join(siteDir, "public", "wp-content", "plugins"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(extRepo, filepath.Join(siteDir, "public", "wp-content", "plugins", "ext-plugin")); err != nil {
		t.Fatal(err)
	}

	// 1. Refuse deleting root itself.
	if err := SafeRemoveAll(root, root); err == nil {
		t.Fatal("expected SafeRemoveAll(root, root) to fail")
	}

	// 2. Refuse deleting outside root.
	if err := SafeRemoveAll(root, extRepo); err == nil {
		t.Fatal("expected SafeRemoveAll(root, extRepo) to fail")
	}

	// 3. Simulated mount point (different st_dev) must stop removal before crossing boundary.
	mountedDir := filepath.Join(siteDir, "public", "mounted-vol")
	if err := os.MkdirAll(mountedDir, 0o750); err != nil {
		t.Fatal(err)
	}
	mountedFile := filepath.Join(mountedDir, "keep.txt")
	if err := os.WriteFile(mountedFile, []byte("mounted data"), 0o600); err != nil {
		t.Fatal(err)
	}

	origDevFn := devIDFunc
	devIDFunc = func(path string, info fs.FileInfo) (uint64, error) {
		if filepath.Clean(path) == filepath.Clean(mountedDir) {
			return 999999999, nil
		}
		return origDevFn(path, info)
	}
	err := SafeRemoveAll(root, siteDir)
	devIDFunc = origDevFn

	if err == nil || !errors.Is(err, core.ErrPrecondition) || !strings.Contains(err.Error(), "mount boundary") {
		t.Fatalf("expected mount boundary ErrPrecondition, got: %v", err)
	}
	if _, statErr := os.Stat(mountedFile); statErr != nil {
		t.Fatalf("mounted file was deleted across boundary: %v", statErr)
	}

	// 4. Now with real st_dev, SafeRemoveAll deletes siteDir and unlinks symlink WITHOUT touching extRepo!
	if err := SafeRemoveAll(root, siteDir); err != nil {
		t.Fatalf("SafeRemoveAll(siteDir): %v", err)
	}
	if _, statErr := os.Stat(siteDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("siteDir still exists after SafeRemoveAll: %v", statErr)
	}
	data, err := os.ReadFile(extFile)
	if err != nil || string(data) != "precious code" {
		t.Fatalf("external repo file was damaged: err=%v data=%q", err, string(data))
	}
}

func TestAtomicWriteCrashSafety(t *testing.T) {
	if os.Getenv("WOODEV_CRASH_HELPER") == "1" {
		target := os.Getenv("WOODEV_CRASH_TARGET")
		// Simulate crash before rename: write temp file and exit abruptly.
		dir := filepath.Dir(target)
		tmp, _ := os.CreateTemp(dir, ".woodev-atomic-*")
		_, _ = tmp.Write([]byte("partial-corrupt"))
		os.Exit(2)
	}

	dir := t.TempDir()
	target := filepath.Join(dir, "config.conf")
	if err := AtomicWrite(target, []byte("valid-v1"), 0o600); err != nil {
		t.Fatalf("AtomicWrite v1: %v", err)
	}

	// Spawn crashing subprocess simulating interrupted write before rename.
	cmd := exec.Command(os.Args[0], "-test.run=TestAtomicWriteCrashSafety")
	cmd.Env = append(os.Environ(), "WOODEV_CRASH_HELPER=1", "WOODEV_CRASH_TARGET="+target)
	_ = cmd.Run()

	// Target file must remain completely intact (never truncated/empty).
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile after crash: %v", err)
	}
	if string(got) != "valid-v1" {
		t.Errorf("target corrupted after crash: got %q, want %q", string(got), "valid-v1")
	}

	// Normal overwrite replaces atomically.
	if err := AtomicWrite(target, []byte("valid-v2"), 0o600); err != nil {
		t.Fatalf("AtomicWrite v2: %v", err)
	}
	got, _ = os.ReadFile(target)
	if string(got) != "valid-v2" {
		t.Errorf("target after v2 = %q, want valid-v2", string(got))
	}
}

func TestACLHelpersOnExt4(t *testing.T) {
	if _, err := exec.LookPath("setfacl"); err != nil {
		t.Skip("setfacl not installed")
	}
	dir := t.TempDir()
	ctx := context.Background()

	if err := TestACLSupport(ctx, dir); err != nil {
		t.Fatalf("TestACLSupport on ext4 temp dir: %v", err)
	}

	siteDir := filepath.Join(dir, "site1")
	if err := os.MkdirAll(filepath.Join(siteDir, "public"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := ApplySiteACL(ctx, siteDir, os.Getuid(), 20001, NginxAlpineUID); err != nil {
		t.Fatalf("ApplySiteACL: %v", err)
	}
	aclOut, err := GetACL(ctx, siteDir)
	if err != nil {
		t.Fatalf("GetACL: %v", err)
	}
	for _, want := range []string{"user:20001:rwx", "user:101:r-x", "default:user:20001:rwx", "default:user:101:r-x"} {
		if !strings.Contains(aclOut, want) {
			t.Errorf("ACL missing %q:\n%s", want, aclOut)
		}
	}
}

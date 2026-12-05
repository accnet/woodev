package site

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
)

func TestPrepareSiteDirRefusesUnmanagedAndPreservesCustomOverrides(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	if err := os.MkdirAll(paths.SitesDir(), 0o750); err != nil {
		t.Fatal(err)
	}

	// 1. Pre-existing unmanaged directory MUST be rejected with ErrConflict
	unmanaged := filepath.Join(paths.SitesDir(), "legacy-site")
	if err := os.MkdirAll(unmanaged, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareSiteDir(ctx, paths, "legacy-site", 20001); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("expected ErrConflict for unmanaged dir, got %v", err)
	}

	// 2. Clean site creation succeeds, sets POSIX ACLs, seeds custom override files
	siteDir, err := PrepareSiteDir(ctx, paths, "my-shop", 20001)
	if err != nil {
		t.Fatalf("PrepareSiteDir: %v", err)
	}
	for _, rel := range []string{"public", "logs", "tmp", "conf/nginx/custom.conf", "conf/php/custom.ini"} {
		if _, err := os.Stat(filepath.Join(siteDir, rel)); err != nil {
			t.Errorf("missing expected path %s: %v", rel, err)
		}
	}

	aclOut, err := fsutil.GetACL(ctx, filepath.Join(siteDir, "public"))
	if err != nil {
		t.Fatalf("GetACL: %v", err)
	}
	for _, want := range []string{"user:20001:rwx", "user:101:r-x", "other::---", "default:user:20001:rwx"} {
		if !strings.Contains(aclOut, want) {
			t.Errorf("public ACL missing %q:\n%s", want, aclOut)
		}
	}

	// 3. Edit user custom.conf and custom.ini, then re-run PrepareSiteDir & FixPermissions -> NEVER overwritten!
	customNginx := filepath.Join(siteDir, "conf", "nginx", "custom.conf")
	customPHP := filepath.Join(siteDir, "conf", "php", "custom.ini")
	_ = os.WriteFile(customNginx, []byte("# user nginx rule\n"), 0o644)
	_ = os.WriteFile(customPHP, []byte("memory_limit = 512M\n"), 0o644)

	if _, err := PrepareSiteDir(ctx, paths, "my-shop", 20001); err != nil {
		t.Fatalf("idempotent PrepareSiteDir: %v", err)
	}
	if err := FixPermissions(ctx, paths, "my-shop", 20001, nil, ""); err != nil {
		t.Fatalf("FixPermissions: %v", err)
	}

	gotN, _ := os.ReadFile(customNginx)
	gotP, _ := os.ReadFile(customPHP)
	if string(gotN) != "# user nginx rule\n" || string(gotP) != "memory_limit = 512M\n" {
		t.Fatalf("user custom files were overwritten: nginx=%q php=%q", string(gotN), string(gotP))
	}
}

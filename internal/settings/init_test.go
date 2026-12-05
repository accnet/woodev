package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/store"
)

func TestInitWorkspaceIdempotentPreservesDataAndRejectsMnt(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	paths := core.Paths{Root: ws}

	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// 1. Reject /mnt/* workspace
	if _, err := InitWorkspace(ctx, st, InitOptions{WorkspacePath: "/mnt/c/WooDev"}); !errors.Is(err, core.ErrValidation) {
		t.Fatalf("expected ErrValidation for /mnt/c/WooDev, got %v", err)
	}

	// 2. First init succeeds, creates dirs with strict perms, verifies ACL, persists settings
	cfg1, err := InitWorkspace(ctx, st, InitOptions{
		WorkspacePath: ws,
		HTTPPort:      8080,
		HTTPSPort:     8443,
		DomainSuffix:  ".localhost",
	})
	if err != nil {
		t.Fatalf("first InitWorkspace: %v", err)
	}
	if !cfg1.Initialized || cfg1.HTTPPort != 8080 || cfg1.DomainSuffix != ".localhost" {
		t.Fatalf("unexpected cfg1: %+v", cfg1)
	}

	// Verify state/ is 0700 and sites/ is 0750
	if info, err := os.Stat(paths.StateDir()); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("state dir perm = %v err=%v, want 0700", info.Mode().Perm(), err)
	}
	if info, err := os.Stat(paths.SitesDir()); err != nil || info.Mode().Perm() != 0o751 {
		t.Errorf("sites dir perm = %v err=%v, want 0751", info.Mode().Perm(), err)
	}

	// Capture generated MariaDB root password & place an existing user site file
	passPath := filepath.Join(paths.StateDir(), "secrets", "mariadb_root_password")
	pass1, err := os.ReadFile(passPath)
	if err != nil || len(pass1) < 32 {
		t.Fatalf("read mariadb_root_password: %v (%q)", err, string(pass1))
	}
	userFile := filepath.Join(paths.SitesDir(), "existing-shop", "public", "index.php")
	if err := os.MkdirAll(filepath.Dir(userFile), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userFile, []byte("<?php echo 'keep-me';"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. Second init is idempotent and NEVER overwrites password or user site files
	cfg2, err := InitWorkspace(ctx, st, InitOptions{
		WorkspacePath: ws,
		DomainSuffix:  ".test",
	})
	if err != nil {
		t.Fatalf("second InitWorkspace: %v", err)
	}
	if cfg2.DomainSuffix != ".test" {
		t.Errorf("expected updated domain_suffix .test, got %s", cfg2.DomainSuffix)
	}

	pass2, err := os.ReadFile(passPath)
	if err != nil || string(pass1) != string(pass2) {
		t.Fatalf("mariadb_root_password was overwritten on re-init!")
	}
	gotUser, err := os.ReadFile(userFile)
	if err != nil || string(gotUser) != "<?php echo 'keep-me';" {
		t.Fatalf("existing user file modified on re-init: %q (%v)", string(gotUser), err)
	}

	// 4. Reload settings from SQLite matches cfg2
	loaded, err := NewService(st).Load(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Initialized || loaded.DomainSuffix != ".test" || loaded.HTTPPort != 8080 {
		t.Errorf("loaded settings mismatch: %+v", loaded)
	}
}

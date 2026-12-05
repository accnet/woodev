package platform

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/core"
)

func TestUserSystemdUnitInstallInspectUninstall(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	// 1. Inactive systemd returns PreconditionError with fallback hint
	info, err := InstallUserSystemdUnit(ctx, dir, "/home/u/.local/bin/woodev", "/home/u/WooDev", 7070, false, false)
	if !errors.Is(err, core.ErrPrecondition) || info.FallbackHint == "" {
		t.Fatalf("expected ErrPrecondition + fallback hint, got info=%+v err=%v", info, err)
	}

	// 2. Active systemd writes valid user unit without touching /etc/systemd/system
	info, err = InstallUserSystemdUnit(ctx, dir, "/home/u/.local/bin/woodev", "/home/u/WooDev", 7070, true, false)
	if err != nil {
		t.Fatalf("InstallUserSystemdUnit: %v", err)
	}
	if !info.Installed {
		t.Fatalf("expected Installed=true")
	}
	raw, err := os.ReadFile(info.UnitPath)
	if err != nil {
		t.Fatal(err)
	}
	txt := string(raw)
	for _, want := range []string{
		`ExecStart="/home/u/.local/bin/woodev" serve --workspace "/home/u/WooDev" --port 7070`,
		`WantedBy=default.target`,
		`Restart=on-failure`,
	} {
		if !strings.Contains(txt, want) {
			t.Errorf("unit missing %q:\n%s", want, txt)
		}
	}

	// 3. Uninstall removes file cleanly (idempotent)
	if err := UninstallUserSystemdUnit(ctx, dir, true, false); err != nil {
		t.Fatalf("UninstallUserSystemdUnit: %v", err)
	}
	if InspectAutostart(dir, true).Installed {
		t.Error("expected Installed=false after uninstall")
	}
}

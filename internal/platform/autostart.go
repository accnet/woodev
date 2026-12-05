package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/fsutil"
)

const SystemdUnitName = "woodev.service"

// AutostartInfo summarizes user-level systemd autostart availability and installation state.
type AutostartInfo struct {
	SystemdActive bool   `json:"systemd_active"`
	Installed     bool   `json:"installed"`
	UnitPath      string `json:"unit_path"`
	FallbackHint  string `json:"fallback_hint,omitempty"`
}

// DefaultUserSystemdDir returns ~/.config/systemd/user (never touches /etc/systemd/system).
func DefaultUserSystemdDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", core.ExternalError("os", "cannot determine home directory", "Set HOME environment variable.", err)
	}
	return filepath.Join(home, ".config", "systemd", "user"), nil
}

// RenderUserSystemdUnit produces a clean user-level systemd unit for `woodev serve`.
func RenderUserSystemdUnit(execPath, workspace string, port int) string {
	if port <= 0 {
		port = 7070
	}
	return fmt.Sprintf(`# Managed by WooDev (ONB-06) — user-level systemd service
[Unit]
Description=WooDev Local WordPress/WooCommerce Development Panel
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=%q serve --workspace %q --port %d
Restart=on-failure
RestartSec=3
Environment=PATH=%s

[Install]
WantedBy=default.target
`, execPath, workspace, port, os.Getenv("PATH"))
}

// InspectAutostart checks whether user-level systemd autostart is available and installed.
func InspectAutostart(unitDir string, systemdActive bool) AutostartInfo {
	unitPath := filepath.Join(unitDir, SystemdUnitName)
	_, err := os.Stat(unitPath)
	info := AutostartInfo{
		SystemdActive: systemdActive,
		Installed:     err == nil,
		UnitPath:      unitPath,
	}
	if !systemdActive {
		info.FallbackHint = "systemd is not active. In WSL2, add `[boot]\\nsystemd=true` to /etc/wsl.conf and restart WSL, or start WooDev manually via `woodev serve` (CLI commands also auto-start the daemon)."
	}
	return info
}

// InstallUserSystemdUnit writes ~/.config/systemd/user/woodev.service and optionally enables it via `systemctl --user`.
func InstallUserSystemdUnit(ctx context.Context, unitDir, execPath, workspace string, port int, systemdActive, runSystemctl bool) (AutostartInfo, error) {
	if !systemdActive {
		info := InspectAutostart(unitDir, false)
		return info, core.PreconditionError(
			"systemd user session is not active on this host",
			info.FallbackHint,
			nil,
		)
	}
	if strings.TrimSpace(execPath) == "" {
		return AutostartInfo{}, core.ValidationError("exec_path", "woodev executable path is required", "", nil)
	}
	if err := os.MkdirAll(unitDir, 0o750); err != nil {
		return AutostartInfo{}, core.ExternalError("fs", "cannot create systemd user unit directory", "Check permissions on ~/.config/systemd/user.", err)
	}
	unitPath := filepath.Join(unitDir, SystemdUnitName)
	content := RenderUserSystemdUnit(execPath, workspace, port)
	if err := fsutil.AtomicWrite(unitPath, []byte(content), 0o644); err != nil {
		return AutostartInfo{}, core.ExternalError("fs", "cannot write woodev.service unit file", "Check disk space and permissions.", err)
	}

	if runSystemctl {
		if _, err := execx.Run(ctx, execx.Options{Timeout: 10 * time.Second}, "systemctl", "--user", "daemon-reload"); err != nil {
			return InspectAutostart(unitDir, true), core.ExternalError("systemd", "systemctl --user daemon-reload failed", "Ensure user systemd session DBUS_SESSION_BUS_ADDRESS is available.", err)
		}
		if _, err := execx.Run(ctx, execx.Options{Timeout: 10 * time.Second}, "systemctl", "--user", "enable", SystemdUnitName); err != nil {
			return InspectAutostart(unitDir, true), core.ExternalError("systemd", "systemctl --user enable woodev.service failed", "Run `systemctl --user status` to diagnose.", err)
		}
	}
	return InspectAutostart(unitDir, true), nil
}

// UninstallUserSystemdUnit disables and removes the user-level woodev.service unit cleanly.
func UninstallUserSystemdUnit(ctx context.Context, unitDir string, systemdActive, runSystemctl bool) error {
	unitPath := filepath.Join(unitDir, SystemdUnitName)
	if systemdActive && runSystemctl {
		_, _ = execx.Run(ctx, execx.Options{Timeout: 10 * time.Second}, "systemctl", "--user", "disable", "--now", SystemdUnitName)
	}
	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return core.ExternalError("fs", "cannot remove woodev.service unit file", "Check permissions.", err)
	}
	if systemdActive && runSystemctl {
		_, _ = execx.Run(ctx, execx.Options{Timeout: 10 * time.Second}, "systemctl", "--user", "daemon-reload")
	}
	return nil
}

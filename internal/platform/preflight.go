package platform

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/accnet/woodev/internal/docker"
)

// Severity levels for preflight checks (ONB-01).
type Severity string

const (
	SeverityOK      Severity = "ok"
	SeverityInfo    Severity = "info"
	SeverityWarn    Severity = "warn"
	SeverityBlocker Severity = "blocker"
)

const (
	minComposeMajor   = 2
	minComposeMinor   = 20
	minDiskBlockerGiB = 2
	minDiskWarnGiB    = 10
)

// Check represents a single host environment preflight check result.
type Check struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Severity Severity `json:"severity"`
	Summary  string   `json:"summary"`
	Hint     string   `json:"hint,omitempty"`
}

// PreflightReport is returned by `woodev doctor` and `GET /api/v1/doctor`.
type PreflightReport struct {
	Platform    Info    `json:"platform"`
	Checks      []Check `json:"checks"`
	HasBlockers bool    `json:"has_blockers"`
	HasWarnings bool    `json:"has_warnings"`
}

// RunPreflight detects host environment state and evaluates all ONB-01 preflight checks.
func RunPreflight(ctx context.Context, workspacePath string, eng docker.Engine, comp docker.ComposeRunner) PreflightReport {
	info := Detect(ctx, workspacePath, eng, comp, nil)
	return EvaluatePreflight(info)
}

// EvaluatePreflight deterministically evaluates preflight checks from a Platform Info snapshot.
func EvaluatePreflight(info Info) PreflightReport {
	checks := make([]Check, 0, 9)

	// 1. Docker Engine reachable & permissions
	if !info.DockerReachable {
		hint := "Install and start Docker Engine, and ensure your user belongs to the 'docker' group (sudo usermod -aG docker $USER)."
		if strings.Contains(strings.ToLower(info.DockerError), "permission") {
			hint = "Permission denied on /var/run/docker.sock. Add your user to the 'docker' group and start a new shell."
		}
		checks = append(checks, Check{
			ID:       "docker.daemon",
			Title:    "Docker Engine",
			Severity: SeverityBlocker,
			Summary:  nonEmpty(info.DockerError, "Docker Engine is not reachable"),
			Hint:     hint,
		})
	} else {
		checks = append(checks, Check{
			ID:       "docker.daemon",
			Title:    "Docker Engine",
			Severity: SeverityOK,
			Summary:  fmt.Sprintf("Docker Engine %s reachable", info.DockerVersion),
		})
	}

	// 2. Docker Compose >= v2.20
	if info.ComposeVersion == "" {
		checks = append(checks, Check{
			ID:       "compose.version",
			Title:    "Docker Compose",
			Severity: SeverityBlocker,
			Summary:  nonEmpty(info.ComposeError, "Docker Compose v2 plugin not found"),
			Hint:     "Install docker-compose-plugin (>= v2.20.0).",
		})
	} else if !composeVersionAtLeast(info.ComposeVersion, minComposeMajor, minComposeMinor) {
		checks = append(checks, Check{
			ID:       "compose.version",
			Title:    "Docker Compose",
			Severity: SeverityBlocker,
			Summary:  fmt.Sprintf("Docker Compose %s is older than minimum v%d.%d.0", info.ComposeVersion, minComposeMajor, minComposeMinor),
			Hint:     "Upgrade docker-compose-plugin to v2.20.0 or newer.",
		})
	} else {
		checks = append(checks, Check{
			ID:       "compose.version",
			Title:    "Docker Compose",
			Severity: SeverityOK,
			Summary:  fmt.Sprintf("Docker Compose %s (>= v%d.%d)", info.ComposeVersion, minComposeMajor, minComposeMinor),
		})
	}

	// 3. Workspace filesystem location (reject /mnt/* or drvfs/9p)
	wsPath := info.WorkspaceFS.Path
	if info.WorkspaceFS.IsDrvFS || strings.HasPrefix(wsPath, "/mnt/") {
		checks = append(checks, Check{
			ID:       "workspace.fs",
			Title:    "Workspace Filesystem",
			Severity: SeverityBlocker,
			Summary:  fmt.Sprintf("%s is on Windows/DrvFS (%s)", wsPath, nonEmpty(info.WorkspaceFS.FSType, "drvfs")),
			Hint:     "Move WooDev workspace to the Linux ext4 filesystem (e.g. ~/WooDev) for performance and POSIX ACL support.",
		})
	} else {
		checks = append(checks, Check{
			ID:       "workspace.fs",
			Title:    "Workspace Filesystem",
			Severity: SeverityOK,
			Summary:  fmt.Sprintf("%s on %s", nonEmpty(wsPath, "~/WooDev"), nonEmpty(info.WorkspaceFS.FSType, "ext4")),
		})
	}

	// 4. POSIX ACL support (ADR-004)
	if !info.WorkspaceFS.ACLSupport {
		checks = append(checks, Check{
			ID:       "workspace.acl",
			Title:    "POSIX ACL Support",
			Severity: SeverityBlocker,
			Summary:  nonEmpty(info.WorkspaceFS.ACLError, "Workspace filesystem does not support POSIX default ACLs"),
			Hint:     "Ensure the 'acl' package (setfacl/getfacl) is installed and workspace resides on ext4/xfs with ACL enabled.",
		})
	} else {
		checks = append(checks, Check{
			ID:       "workspace.acl",
			Title:    "POSIX ACL Support",
			Severity: SeverityOK,
			Summary:  "Default POSIX ACLs verified (ADR-004)",
		})
	}

	// 5. Disk free space
	freeGiB := float64(info.WorkspaceFS.FreeBytes) / (1024 * 1024 * 1024)
	switch {
	case info.WorkspaceFS.FreeBytes < minDiskBlockerGiB*1024*1024*1024:
		checks = append(checks, Check{
			ID:       "disk.free",
			Title:    "Disk Space",
			Severity: SeverityBlocker,
			Summary:  fmt.Sprintf("Only %.1f GiB free (minimum %d GiB required)", freeGiB, minDiskBlockerGiB),
			Hint:     "Free up disk space on the workspace partition before building PHP images and creating sites.",
		})
	case info.WorkspaceFS.FreeBytes < minDiskWarnGiB*1024*1024*1024:
		checks = append(checks, Check{
			ID:       "disk.free",
			Title:    "Disk Space",
			Severity: SeverityWarn,
			Summary:  fmt.Sprintf("%.1f GiB free (recommended >= %d GiB)", freeGiB, minDiskWarnGiB),
			Hint:     "Docker images and WordPress backups consume several GiB; consider freeing additional space.",
		})
	default:
		checks = append(checks, Check{
			ID:       "disk.free",
			Title:    "Disk Space",
			Severity: SeverityOK,
			Summary:  fmt.Sprintf("%.1f GiB available", freeGiB),
		})
	}

	// 6. Standard host ports 80 / 3306 awareness (parallel coexistence with host nginx/MariaDB)
	portMap := make(map[int]PortStatus, len(info.ListeningPorts))
	for _, ps := range info.ListeningPorts {
		portMap[ps.Port] = ps
	}
	var hostBusy []string
	for _, p := range []int{80, 3306} {
		if ps, ok := portMap[p]; ok && ps.Busy {
			label := fmt.Sprintf("%d", p)
			if ps.Process != "" {
				label += " (" + ps.Process + ")"
			}
			hostBusy = append(hostBusy, label)
		}
	}
	if len(hostBusy) > 0 {
		checks = append(checks, Check{
			ID:       "ports.host_services",
			Title:    "Host Ports (80 / 3306)",
			Severity: SeverityWarn,
			Summary:  fmt.Sprintf("Host ports already in use: %s", strings.Join(hostBusy, ", ")),
			Hint:     "WooDev defaults to 8080/8443 and keeps MariaDB internal so existing host services remain untouched.",
		})
	} else {
		checks = append(checks, Check{
			ID:       "ports.host_services",
			Title:    "Host Ports (80 / 3306)",
			Severity: SeverityOK,
			Summary:  "Host ports 80 and 3306 are free",
		})
	}

	// 7. WooDev default ports (8080, 8443, 8025, 7070)
	var woodevBusy []string
	for _, p := range []int{8080, 8443, 8025, 7070} {
		if ps, ok := portMap[p]; ok && ps.Busy {
			label := fmt.Sprintf("%d", p)
			if ps.Process != "" {
				label += " (" + ps.Process + ")"
			}
			woodevBusy = append(woodevBusy, label)
		}
	}
	if len(woodevBusy) > 0 {
		checks = append(checks, Check{
			ID:       "ports.woodev_defaults",
			Title:    "WooDev Default Ports",
			Severity: SeverityWarn,
			Summary:  fmt.Sprintf("Default ports busy: %s", strings.Join(woodevBusy, ", ")),
			Hint:     "WooDev onboarding will automatically suggest the next free ports.",
		})
	} else {
		checks = append(checks, Check{
			ID:       "ports.woodev_defaults",
			Title:    "WooDev Default Ports",
			Severity: SeverityOK,
			Summary:  "Default ports 8080 (HTTP), 8443 (HTTPS), 8025 (Mailpit), 7070 (Panel) are available",
		})
	}

	// 8. SELinux mode
	if strings.EqualFold(info.SELinuxMode, "enforcing") {
		checks = append(checks, Check{
			ID:       "selinux.mode",
			Title:    "SELinux",
			Severity: SeverityWarn,
			Summary:  "SELinux is Enforcing",
			Hint:     "Bind mounts may require SELinux relabeling or container_file_t context if permission denials occur.",
		})
	} else {
		checks = append(checks, Check{
			ID:       "selinux.mode",
			Title:    "SELinux",
			Severity: SeverityOK,
			Summary:  fmt.Sprintf("SELinux mode: %s", nonEmpty(info.SELinuxMode, "disabled")),
		})
	}

	// 9. Systemd user service availability (autostart)
	if !info.SystemdActive {
		checks = append(checks, Check{
			ID:       "systemd.autostart",
			Title:    "Systemd Autostart",
			Severity: SeverityWarn,
			Summary:  "systemd is not active (PID 1)",
			Hint:     "Enable systemd=true under [boot] in /etc/wsl.conf for automatic startup, or run `woodev serve` manually.",
		})
	} else {
		checks = append(checks, Check{
			ID:       "systemd.autostart",
			Title:    "Systemd Autostart",
			Severity: SeverityOK,
			Summary:  "systemd active — user service autostart supported",
		})
	}

	rep := PreflightReport{
		Platform: info,
		Checks:   checks,
	}
	for _, c := range checks {
		switch c.Severity {
		case SeverityBlocker:
			rep.HasBlockers = true
		case SeverityWarn:
			rep.HasWarnings = true
		}
	}
	return rep
}

func composeVersionAtLeast(raw string, minMaj, minMin int) bool {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(raw, "v"), "V"))
	// Strip suffixes like -desktop.1 or +dirty
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	if maj != minMaj {
		return maj > minMaj
	}
	return min >= minMin
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

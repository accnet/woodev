package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// XdebugInfo describes per-site Xdebug status, IDE connection parameters, and VS Code launch.json snippet (XDB-01 / ADR-011).
type XdebugInfo struct {
	Enabled              bool   `json:"enabled"`
	BaseRuntimeID        string `json:"base_runtime_id"`
	DebugRuntimeID       string `json:"debug_runtime_id"`
	ClientHost           string `json:"client_host"`
	ClientPort           int    `json:"client_port"`
	IsWSL                bool   `json:"is_wsl"`
	WSLWindowsHostHint   string `json:"wsl_windows_host_hint,omitempty"`
	ContainerPublicDir   string `json:"container_public_dir"`
	HostPublicDir        string `json:"host_public_dir"`
	VSCodeLaunchJSON     string `json:"vscode_launch_json"`
}

// BaseAndDebugRuntimeIDs returns (baseID, debugID) for any runtime ID (e.g., "php-8.3" or "php-8.3-debug").
func BaseAndDebugRuntimeIDs(runtimeID string) (string, string) {
	base := strings.TrimSuffix(strings.TrimSpace(runtimeID), "-debug")
	if base == "" {
		base = "php-8.3"
	}
	return base, base + "-debug"
}

// DetectXdebugHost detects whether WooDev runs inside WSL2 and returns the default client_host + optional Windows host IP hint.
func DetectXdebugHost() (defaultHost string, isWSL bool, wslWinIP string) {
	defaultHost = "host.docker.internal"
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		isWSL = true
	} else if b, err := os.ReadFile("/proc/version"); err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft") {
		isWSL = true
	}
	if isWSL {
		if raw, err := os.ReadFile("/etc/resolv.conf"); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				fields := strings.Fields(strings.TrimSpace(line))
				if len(fields) >= 2 && fields[0] == "nameserver" && fields[1] != "127.0.0.1" {
					wslWinIP = fields[1]
					break
				}
			}
		}
	}
	return defaultHost, isWSL, wslWinIP
}

// RenderXdebugOverrideINI generates `/etc/woodev-php/conf.d/99-woodev-xdebug-override.ini` for a `-debug` runtime profile.
func RenderXdebugOverrideINI(clientHost string, clientPort int) []byte {
	host := strings.TrimSpace(clientHost)
	if host == "" {
		host = "host.docker.internal"
	}
	if clientPort <= 0 || clientPort > 65535 {
		clientPort = 9003
	}
	content := fmt.Sprintf(
		"; Managed by WooDev (XDB-01 / ADR-011)\nxdebug.mode=debug,develop\nxdebug.start_with_request=trigger\nxdebug.client_host=%s\nxdebug.client_port=%d\nxdebug.discover_client_host=0\nxdebug.log_level=0\n",
		host, clientPort,
	)
	return []byte(content)
}

// BuildVSCodeLaunchJSON produces a copy-pasteable VS Code PHP Debug `launch.json` snippet for `slug`.
func BuildVSCodeLaunchJSON(slug string, port int) string {
	if port <= 0 {
		port = 9003
	}
	cfg := map[string]any{
		"version": "0.2.0",
		"configurations": []map[string]any{
			{
				"name":    "Listen for Xdebug (" + slug + ")",
				"type":    "php",
				"request": "launch",
				"port":    port,
				"pathMappings": map[string]string{
					"/srv/sites/" + slug + "/public": "${workspaceFolder}",
				},
			},
		},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return string(b)
}

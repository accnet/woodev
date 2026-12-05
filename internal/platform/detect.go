package platform

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/fsutil"
)

// PortStatus describes a listening TCP port on the host.
type PortStatus struct {
	Port    int    `json:"port"`
	Busy    bool   `json:"busy"`
	Address string `json:"address,omitempty"`
	Process string `json:"process,omitempty"`
}

// WorkspaceFSInfo summarizes filesystem properties for a target workspace path.
type WorkspaceFSInfo struct {
	Path        string `json:"path"`
	FSType      string `json:"fs_type"`
	FreeBytes   uint64 `json:"free_bytes"`
	IsDrvFS     bool   `json:"is_drvfs"`
	ACLSupport  bool   `json:"acl_support"`
	ACLError    string `json:"acl_error,omitempty"`
}

// Info holds complete host environment detection results.
type Info struct {
	OS              string          `json:"os"`
	Arch            string          `json:"arch"`
	Distro          string          `json:"distro"`
	DistroVersion   string          `json:"distro_version"`
	DistroPretty    string          `json:"distro_pretty"`
	IsWSL           bool            `json:"is_wsl"`
	WSLVersion      int             `json:"wsl_version"`
	WSLNetworkMode  string          `json:"wsl_network_mode,omitempty"`
	SELinuxMode     string          `json:"selinux_mode"`
	SystemdActive   bool            `json:"systemd_active"`
	DockerReachable bool            `json:"docker_reachable"`
	DockerVersion   string          `json:"docker_version,omitempty"`
	DockerError     string          `json:"docker_error,omitempty"`
	ComposeVersion  string          `json:"compose_version,omitempty"`
	ComposeError    string          `json:"compose_error,omitempty"`
	WorkspaceFS     WorkspaceFSInfo `json:"workspace_fs"`
	ListeningPorts  []PortStatus    `json:"listening_ports"`
}

// Detect inspects the host Linux/WSL2 environment without requiring sudo.
func Detect(ctx context.Context, workspacePath string, eng docker.Engine, compose docker.ComposeRunner, probePorts []int) Info {
	info := Info{
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		SELinuxMode: detectSELinux("/sys/fs/selinux/enforce"),
	}

	if raw, err := os.ReadFile("/etc/os-release"); err == nil {
		info.Distro, info.DistroVersion, info.DistroPretty = ParseOSRelease(string(raw))
	}
	if raw, err := os.ReadFile("/proc/version"); err == nil {
		info.IsWSL, info.WSLVersion = ParseWSLFromProcVersion(string(raw))
	}
	if info.IsWSL {
		info.WSLNetworkMode = detectWSLNetworkMode(ctx)
	}
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		info.SystemdActive = true
	}

	if eng != nil {
		if ver, err := eng.Version(ctx); err == nil {
			info.DockerReachable = true
			info.DockerVersion = ver.Version
		} else {
			info.DockerError = err.Error()
		}
	}
	if compose != nil {
		if ver, err := compose.Version(ctx); err == nil {
			info.ComposeVersion = ver
		} else {
			info.ComposeError = err.Error()
		}
	}

	if workspacePath != "" {
		info.WorkspaceFS = DetectWorkspaceFS(ctx, workspacePath)
	}

	listening := ReadListeningPorts(ctx)
	if len(probePorts) == 0 {
		probePorts = []int{80, 443, 3306, 6379, 7070, 8025, 8080, 8443}
	}
	for _, p := range probePorts {
		if ps, ok := listening[p]; ok {
			info.ListeningPorts = append(info.ListeningPorts, ps)
		} else {
			info.ListeningPorts = append(info.ListeningPorts, PortStatus{Port: p, Busy: false})
		}
	}
	return info
}

// ParseOSRelease extracts NAME, VERSION_ID, and PRETTY_NAME from /etc/os-release content.
func ParseOSRelease(content string) (name, version, pretty string) {
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"`)
		switch k {
		case "NAME":
			name = v
		case "VERSION_ID":
			version = v
		case "PRETTY_NAME":
			pretty = v
		}
	}
	return name, version, pretty
}

// ParseWSLFromProcVersion detects WSL1 vs WSL2 from /proc/version.
func ParseWSLFromProcVersion(content string) (bool, int) {
	low := strings.ToLower(content)
	if !strings.Contains(low, "microsoft") {
		return false, 0
	}
	if strings.Contains(low, "wsl2") || strings.Contains(low, "microsoft-standard") {
		return true, 2
	}
	return true, 1
}

func detectSELinux(enforcePath string) string {
	raw, err := os.ReadFile(enforcePath)
	if err != nil {
		return "disabled"
	}
	if strings.TrimSpace(string(raw)) == "1" {
		return "enforcing"
	}
	return "permissive"
}

func detectWSLNetworkMode(ctx context.Context) string {
	res, err := execx.Run(ctx, execx.Options{Timeout: 3 * time.Second}, "ip", "addr", "show", "eth0")
	if err == nil && strings.Contains(res.Stdout, "172.") {
		return "nat"
	}
	if res, err := execx.Run(ctx, execx.Options{Timeout: 3 * time.Second}, "ip", "addr", "show", "loopback0"); err == nil && res.ExitCode == 0 {
		return "mirrored"
	}
	return "nat"
}

// DetectWorkspaceFS inspects the filesystem backing path (falling back to deepest existing ancestor).
func DetectWorkspaceFS(ctx context.Context, targetPath string) WorkspaceFSInfo {
	abs, err := filepath.Abs(targetPath)
	if err != nil {
		abs = targetPath
	}
	existing := deepestExistingDir(abs)
	res := WorkspaceFSInfo{Path: abs}

	if raw, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		res.FSType = ParseMountFSType(string(raw), existing)
	}
	res.IsDrvFS = res.FSType == "9p" || res.FSType == "drvfs" || strings.HasPrefix(abs, "/mnt/")

	var st syscall.Statfs_t
	if err := syscall.Statfs(existing, &st); err == nil {
		res.FreeBytes = st.Bavail * uint64(st.Bsize)
	}

	if !res.IsDrvFS {
		if err := fsutil.TestACLSupport(ctx, existing); err == nil {
			res.ACLSupport = true
		} else {
			res.ACLError = err.Error()
		}
	} else {
		res.ACLError = "drvfs/9p Windows mount does not support Linux POSIX ACLs"
	}
	return res
}

func deepestExistingDir(p string) string {
	cur := filepath.Clean(p)
	for {
		if st, err := os.Stat(cur); err == nil && st.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur
		}
		cur = parent
	}
}

// ParseMountFSType finds the filesystem type for targetDir using the longest matching mountpoint in /proc/self/mountinfo.
func ParseMountFSType(mountinfo, targetDir string) string {
	cleanTarget := filepath.Clean(targetDir)
	bestLen := -1
	bestFS := ""

	sc := bufio.NewScanner(strings.NewReader(mountinfo))
	for sc.Scan() {
		line := sc.Text()
		left, right, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		lfields := strings.Fields(left)
		rfields := strings.Fields(right)
		if len(lfields) < 5 || len(rfields) < 1 {
			continue
		}
		mnt := strings.ReplaceAll(lfields[4], `\040`, " ")
		fsType := rfields[0]

		if mnt == "/" || cleanTarget == mnt || strings.HasPrefix(cleanTarget, mnt+"/") {
			if len(mnt) > bestLen {
				bestLen = len(mnt)
				bestFS = fsType
			}
		}
	}
	return bestFS
}

// ReadListeningPorts returns all currently listening TCP ports on Linux by parsing /proc/net/tcp{,6}
// and optionally enriching process names via `ss -ltnp` when permitted.
func ReadListeningPorts(ctx context.Context) map[int]PortStatus {
	out := make(map[int]PortStatus)
	for _, procFile := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		raw, err := os.ReadFile(procFile)
		if err != nil {
			continue
		}
		for _, ps := range ParseProcNetTCP(string(raw)) {
			if _, exists := out[ps.Port]; !exists {
				out[ps.Port] = ps
			}
		}
	}
	// Best-effort process enrichment via `ss -ltnp` (no sudo).
	if res, err := execx.Run(ctx, execx.Options{Timeout: 3 * time.Second}, "ss", "-ltnp"); err == nil {
		enrichProcessesFromSS(res.Stdout, out)
	}
	return out
}

// ParseProcNetTCP extracts listening TCP ports (state == 0A) from /proc/net/tcp or /proc/net/tcp6 content.
func ParseProcNetTCP(content string) []PortStatus {
	seen := make(map[int]PortStatus)
	sc := bufio.NewScanner(strings.NewReader(content))
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		if strings.ToUpper(fields[3]) != "0A" { // 0A == TCP_LISTEN
			continue
		}
		addrHex, portHex, ok := strings.Cut(fields[1], ":")
		if !ok {
			continue
		}
		port64, err := strconv.ParseInt(portHex, 16, 32)
		if err != nil || port64 <= 0 {
			continue
		}
		port := int(port64)
		if _, exists := seen[port]; !exists {
			seen[port] = PortStatus{
				Port:    port,
				Busy:    true,
				Address: decodeProcAddr(addrHex),
			}
		}
	}
	var list []PortStatus
	for _, ps := range seen {
		list = append(list, ps)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Port < list[j].Port })
	return list
}

func decodeProcAddr(h string) string {
	if len(h) == 8 {
		v, err := strconv.ParseUint(h, 16, 32)
		if err == nil {
			ip := net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
			return ip.String()
		}
	}
	if len(h) == 32 {
		if h == "00000000000000000000000000000000" {
			return "::"
		}
		if h == "00000000000000000000000001000000" {
			return "::1"
		}
	}
	return h
}

func enrichProcessesFromSS(ssOut string, ports map[int]PortStatus) {
	sc := bufio.NewScanner(strings.NewReader(ssOut))
	for sc.Scan() {
		line := sc.Text()
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] != "LISTEN" {
			continue
		}
		local := fields[3]
		idx := strings.LastIndex(local, ":")
		if idx < 0 {
			continue
		}
		p, err := strconv.Atoi(local[idx+1:])
		if err != nil {
			continue
		}
		ps, ok := ports[p]
		if !ok {
			continue
		}
		if uIdx := strings.Index(line, `users:(("`); uIdx >= 0 {
			rest := line[uIdx+len(`users:(("`):]
			if end := strings.Index(rest, `"`); end > 0 {
				ps.Process = rest[:end]
				ports[p] = ps
			}
		}
	}
}

// IsPortFree performs a live bind check on 127.0.0.1:<port>.
func IsPortFree(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

package platform

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"syscall"

	"github.com/accnet/woodev/internal/core"
)

// PortPlan holds suggested non-conflicting host ports for WooDev services (ONB-02).
type PortPlan struct {
	HTTP    int `json:"http_port"`
	HTTPS   int `json:"https_port"`
	Mailpit int `json:"mailpit_port"`
	Adminer int `json:"adminer_port"`
	Panel   int `json:"panel_port"`
}

var (
	httpPortCandidates    = []int{8080, 8081, 8082, 8088, 8000, 8880, 8888, 8090, 8091, 8092}
	httpsPortCandidates   = []int{8443, 8444, 8445, 9443, 4443, 8450, 8451, 8452}
	mailpitPortCandidates = []int{8025, 8026, 8027, 8125, 8035, 8045}
	adminerPortCandidates = []int{8081, 8083, 8084, 8089, 8095, 8096}
	panelPortCandidates   = []int{7070, 7071, 7072, 7080, 7090, 7170}
)

// PortProbeFunc tests whether a local TCP port can be bound on loopback.
type PortProbeFunc func(port int) bool

// IsPortAvailable checks if a TCP port is free to bind on 127.0.0.1 (and [::1] when IPv6 is enabled).
func IsPortAvailable(port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	ln4, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln4.Close()

	ln6, err := net.Listen("tcp6", fmt.Sprintf("[::1]:%d", port))
	if err != nil {
		// Ignore EAFNOSUPPORT / EADDRNOTAVAIL when IPv6 loopback is disabled in kernel.
		if !isIPv6Unsupported(err) {
			return false
		}
		return true
	}
	_ = ln6.Close()
	return true
}

func isIPv6Unsupported(err error) bool {
	if errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL) {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "address family not supported") || strings.Contains(s, "cannot assign requested address")
}

// SuggestPorts proposes non-conflicting ports preferring defaults (8080/8443/8025/8081/7070).
func SuggestPorts(ctx context.Context) PortPlan {
	return SuggestPortsWithProbe(ctx, IsPortAvailable)
}

// SuggestPortsWithProbe computes a conflict-free PortPlan using the given availability probe (injectable for unit tests).
func SuggestPortsWithProbe(_ context.Context, probe PortProbeFunc) PortPlan {
	if probe == nil {
		probe = IsPortAvailable
	}
	used := make(map[int]bool)
	pick := func(candidates []int, fallbackStart int) int {
		for _, p := range candidates {
			if !used[p] && probe(p) {
				used[p] = true
				return p
			}
		}
		for p := fallbackStart; p < fallbackStart+200 && p <= 65535; p++ {
			if !used[p] && probe(p) {
				used[p] = true
				return p
			}
		}
		return candidates[0]
	}

	return PortPlan{
		HTTP:    pick(httpPortCandidates, 8100),
		HTTPS:   pick(httpsPortCandidates, 8500),
		Mailpit: pick(mailpitPortCandidates, 8200),
		Adminer: pick(adminerPortCandidates, 8300),
		Panel:   pick(panelPortCandidates, 7200),
	}
}

// CheckPortsBeforeStart verifies that every required port is free immediately prior to `docker compose up` (ONB-02 race guard).
// If busy, includes the holding process name (when readable) in a ConflictError.
func CheckPortsBeforeStart(ctx context.Context, required map[string]int, probe PortProbeFunc) error {
	if probe == nil {
		probe = IsPortAvailable
	}
	names := make([]string, 0, len(required))
	for k := range required {
		names = append(names, k)
	}
	sort.Strings(names)

	var listening map[int]PortStatus
	var conflicts []string
	for _, svc := range names {
		p := required[svc]
		if p <= 0 {
			continue
		}
		if probe(p) {
			continue
		}
		if listening == nil {
			listening = ReadListeningPorts(ctx)
		}
		desc := fmt.Sprintf("port %d (%s)", p, svc)
		if ps, ok := listening[p]; ok && ps.Process != "" {
			desc += fmt.Sprintf(" held by %s", ps.Process)
		}
		conflicts = append(conflicts, desc)
	}
	if len(conflicts) > 0 {
		return core.ConflictError(
			fmt.Sprintf("port conflict detected before start: %s", strings.Join(conflicts, ", ")),
			"Stop the conflicting process or choose a different port in WooDev settings.",
			nil,
		)
	}
	return nil
}

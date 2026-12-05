//go:build integration

package platform

import (
	"context"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/docker"
)

func TestDetectOnRealDevHost(t *testing.T) {
	ctx := context.Background()
	info := Detect(ctx, t.TempDir(), docker.NewClient(""), docker.NewComposeRunner(), []int{80, 3306, 8080, 8443})
	t.Logf("Detected host: %+v", info)

	if !strings.Contains(info.DistroPretty, "AlmaLinux 9.8") {
		t.Errorf("expected AlmaLinux 9.8, got %q", info.DistroPretty)
	}
	if !info.IsWSL || info.WSLVersion != 2 {
		t.Errorf("expected WSL2, got isWSL=%v ver=%d", info.IsWSL, info.WSLVersion)
	}
	if !info.DockerReachable || info.DockerVersion == "" {
		t.Errorf("expected reachable Docker, got reachable=%v ver=%q err=%q", info.DockerReachable, info.DockerVersion, info.DockerError)
	}
	if info.ComposeVersion == "" {
		t.Errorf("expected Compose version, got empty (err=%q)", info.ComposeError)
	}
	if info.WorkspaceFS.FSType != "ext4" || !info.WorkspaceFS.ACLSupport {
		t.Errorf("expected ext4 + ACL support, got %+v", info.WorkspaceFS)
	}

	busyMap := make(map[int]bool)
	for _, p := range info.ListeningPorts {
		busyMap[p.Port] = p.Busy
	}
	if !busyMap[80] || !busyMap[3306] {
		t.Errorf("expected host ports 80 and 3306 to be detected as busy, got %+v", info.ListeningPorts)
	}
}

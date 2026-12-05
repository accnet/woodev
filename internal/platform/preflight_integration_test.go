//go:build integration

package platform

import (
	"context"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/docker"
)

func TestRunPreflightRealDevMachine(t *testing.T) {
	ctx := context.Background()
	rep := RunPreflight(ctx, t.TempDir(), docker.NewClient(""), docker.NewComposeRunner())

	for _, c := range rep.Checks {
		t.Logf("[%s] %-22s %s (hint=%s)", c.Severity, c.ID, c.Summary, c.Hint)
	}

	if rep.HasBlockers {
		t.Fatalf("expected 0 blockers on dev machine, got checks=%+v", rep.Checks)
	}
	hostPorts := findCheck(t, rep, "ports.host_services")
	if hostPorts.Severity != SeverityWarn || !strings.Contains(hostPorts.Summary, "80") {
		t.Errorf("expected ports.host_services warn mentioning port 80 on this dev machine, got %+v", hostPorts)
	}
}

//go:build integration

package stack

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/accnet/woodev/internal/docker"
)

func TestRenderedComposePassesDockerComposeConfig(t *testing.T) {
	runner := docker.NewComposeRunner()
	ctx := context.Background()
	tmp := t.TempDir()

	for _, tc := range goldenCases() {
		t.Run(tc.name, func(t *testing.T) {
			spec := tc.spec
			spec.ProjectName = "woodev-test-gemini-stk01-" + tc.name
			spec.WorkspaceDir = filepath.Join(tmp, tc.name)

			raw, _, err := Render(spec)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			composePath := filepath.Join(tmp, tc.name+"-compose.yaml")
			if err := os.WriteFile(composePath, raw, 0o600); err != nil {
				t.Fatal(err)
			}

			if err := runner.Config(ctx, spec.ProjectName, composePath); err != nil {
				t.Fatalf("docker compose config failed for %s: %v\n%s", tc.name, err, string(raw))
			}
		})
	}
}

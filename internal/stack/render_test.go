package stack

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/core"
)

var updateGolden = flag.Bool("update-golden", false, "regenerate testdata golden compose files")

type goldenCase struct {
	name string
	spec Spec
}

func goldenCases() []goldenCase {
	const ws = "/home/tester/WooDev"
	return []goldenCase{
		{
			name: "default_mvp",
			spec: Spec{
				WorkspaceDir: ws,
			},
		},
		{
			name: "multi_php_debug",
			spec: Spec{
				WorkspaceDir:  ws,
				DomainAliases: []string{"shop.localhost", "blog.test", "nginx", "shop.localhost"},
				PHPRuntimes: []PHPRuntimeSpec{
					{ID: "php-8.3-debug", Version: "8.3", Image: "woodev/php-8.3-debug:local", Debug: true},
					{ID: "php-8.2", Version: "8.2", Image: "woodev/php-8.2:local"},
					{ID: "php-8.3", Version: "8.3", Image: "woodev/php-8.3:local"},
				},
			},
		},
		{
			name: "adminer_and_db_ports",
			spec: Spec{
				WorkspaceDir:       ws,
				AdminerEnabled:     true,
				AdminerPort:        8082,
				PublishMariaDBPort: 13306,
				PublishRedisPort:   16379,
				ExternalMounts: []ExternalMountSpec{
					{HostPath: "/home/tester/code/my-theme", ContainerDir: "/srv/ext/my-theme", ReadOnly: true, MountInNginx: true},
					{HostPath: "/home/tester/code/my-plugin", ContainerDir: "/srv/ext/my-plugin"},
				},
			},
		},
		{
			name: "lan_access",
			spec: Spec{
				WorkspaceDir: ws,
				HTTPPort:     8081,
				HTTPSPort:    8444,
				LANAccess:    true,
			},
		},
	}
}

func TestRenderGoldenFiles(t *testing.T) {
	for _, tc := range goldenCases() {
		t.Run(tc.name, func(t *testing.T) {
			got, hash1, err := Render(tc.spec)
			if err != nil {
				t.Fatalf("Render(%s): %v", tc.name, err)
			}
			got2, hash2, err := Render(tc.spec)
			if err != nil {
				t.Fatalf("second Render(%s): %v", tc.name, err)
			}
			if hash1 != hash2 || !bytes.Equal(got, got2) {
				t.Fatalf("non-deterministic render: %s != %s", hash1, hash2)
			}

			goldenPath := filepath.Join("testdata", tc.name+".golden.yaml")
			if *updateGolden {
				if err := os.MkdirAll(filepath.Dir(goldenPath), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(goldenPath, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}

			want, err := os.ReadFile(goldenPath)
			if err != nil {
				t.Fatalf("read golden %s: %v (run with -update-golden to create)", goldenPath, err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("golden mismatch for %s:\n--- GOT ---\n%s\n--- WANT ---\n%s", tc.name, got, want)
			}
		})
	}
}

func TestDefaultSecurityInvariants(t *testing.T) {
	raw, _, err := Render(Spec{WorkspaceDir: "/home/tester/WooDev"})
	if err != nil {
		t.Fatal(err)
	}
	yml := string(raw)

	// MariaDB, Redis, PHP-FPM must NEVER publish host ports by default (ADR-016).
	for _, forbidden := range []string{":3306", ":6379", ":9000", "adminer:"} {
		if strings.Contains(yml, forbidden) {
			t.Errorf("default compose must not contain %q", forbidden)
		}
	}
	// Dual-stack loopback publish on nginx for 8080 and 8443.
	for _, want := range []string{
		`"127.0.0.1:8080:8080"`,
		`"[::1]:8080:8080"`,
		`"127.0.0.1:8443:8443"`,
		`"[::1]:8443:8443"`,
		`dev.woodev.managed: "true"`,
		`MARIADB_ROOT_PASSWORD_FILE: "/run/woodev-secrets/mariadb_root_password"`,
		`woodev_fpm_sockets:/run/woodev-fpm`,
	} {
		if !strings.Contains(yml, want) {
			t.Errorf("default compose missing %q", want)
		}
	}
}

func TestSpecValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		spec Spec
	}{
		{"relative workspace", Spec{WorkspaceDir: "relative/path"}},
		{"same http and https", Spec{WorkspaceDir: "/tmp/ws", HTTPPort: 8080, HTTPSPort: 8080}},
		{"invalid runtime id", Spec{WorkspaceDir: "/tmp/ws", PHPRuntimes: []PHPRuntimeSpec{{ID: "bad", Image: "img"}}}},
		{"duplicate runtime id", Spec{WorkspaceDir: "/tmp/ws", PHPRuntimes: []PHPRuntimeSpec{{ID: "php-8.3", Image: "a"}, {ID: "php-8.3", Image: "b"}}}},
		{"relative external mount", Spec{WorkspaceDir: "/tmp/ws", ExternalMounts: []ExternalMountSpec{{HostPath: "rel", ContainerDir: "/srv/ext/a"}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := Render(tc.spec)
			if !errors.Is(err, core.ErrValidation) {
				t.Errorf("Render(%s) err = %v, want ErrValidation", tc.name, err)
			}
		})
	}
}

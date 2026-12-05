package webserver

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateVhostGolden = flag.Bool("update-golden", false, "regenerate nginx vhost golden files")

func TestRenderVhostGoldenFiles(t *testing.T) {
	cases := []struct {
		name string
		spec VhostSpec
	}{
		{
			name: "active_http",
			spec: VhostSpec{
				Slug:      "my-shop",
				Name:      "My Shop",
				Domain:    "my-shop.localhost",
				RuntimeID: "php-8.3",
				HTTPPort:  8080,
				Enabled:   true,
			},
		},
		{
			name: "active_https",
			spec: VhostSpec{
				Slug:         "woo-tls",
				Name:         "Woo TLS",
				Domain:       "woo-tls.test",
				RuntimeID:    "php-8.3",
				HTTPPort:     8080,
				HTTPSPort:    8443,
				HTTPSEnabled: true,
				Enabled:      true,
				MaxBodySize:  "128M",
			},
		},
		{
			name: "disabled_site",
			spec: VhostSpec{
				Slug:     "paused-blog",
				Name:     "Paused Blog",
				Domain:   "paused-blog.localhost",
				HTTPPort: 8080,
				Enabled:  false,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RenderVhost(tc.spec)
			if err != nil {
				t.Fatalf("RenderVhost(%s): %v", tc.name, err)
			}
			golden := filepath.Join("testdata", tc.name+".vhost.golden.conf")
			if *updateVhostGolden {
				_ = os.MkdirAll(filepath.Dir(golden), 0o750)
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("read golden: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("golden mismatch for %s:\n--- GOT ---\n%s\n--- WANT ---\n%s", tc.name, got, want)
			}
		})
	}
}

func TestDisabledVhostHasNoFPMReference(t *testing.T) {
	raw, err := RenderVhost(VhostSpec{Slug: "off-site", Domain: "off-site.localhost", Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "fastcgi_pass") || !strings.Contains(string(raw), "return 503") {
		t.Fatalf("disabled vhost should return 503 without fastcgi_pass:\n%s", string(raw))
	}
}

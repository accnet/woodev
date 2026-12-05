package runtime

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

var updatePoolGolden = flag.Bool("update-golden", false, "regenerate FPM pool golden files")

func TestRenderPoolGoldenFiles(t *testing.T) {
	cases := []struct {
		name string
		spec PoolSpec
	}{
		{
			name: "default_site",
			spec: PoolSpec{
				Slug:      "my-shop",
				RuntimeID: "php-8.3",
				UID:       20001,
			},
		},
		{
			name: "custom_ini_and_mounts",
			spec: PoolSpec{
				Slug:              "woo-store",
				RuntimeID:         "php-8.3",
				UID:               20002,
				MaxChildren:       12,
				MemoryLimit:       "512M",
				UploadMaxFilesize: "128M",
				PostMaxSize:       "128M",
				ExternalMountDirs: []string{"/srv/ext/my-theme", "/srv/ext/my-plugin"},
				CustomINIContent:  "; comment\nmax_input_vars = 5000\ndisplay_errors = On\n",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RenderPool(tc.spec)
			if err != nil {
				t.Fatalf("RenderPool(%s): %v", tc.name, err)
			}
			golden := filepath.Join("testdata", tc.name+".pool.golden.conf")
			if *updatePoolGolden {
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

func TestParseCustomINIValidation(t *testing.T) {
	if _, err := ParseCustomINI("broken line without equals"); !errors.Is(err, core.ErrValidation) || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("expected line 1 validation error, got %v", err)
	}
	if _, err := ParseCustomINI("memory_limit = 512M\nopen_basedir = /\n"); !errors.Is(err, core.ErrValidation) || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("expected open_basedir blocked on line 2, got %v", err)
	}
}

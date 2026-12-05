package wordpress

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/accnet/woodev/internal/core"
)

func makeTestZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestValidateWPVersionAndBuildSiteURL(t *testing.T) {
	for _, ok := range []string{"", "latest", "6.7", "6.7.1", "6.8.2"} {
		if _, err := ValidateWPVersion(ok); err != nil {
			t.Errorf("ValidateWPVersion(%q) unexpected err: %v", ok, err)
		}
	}
	for _, bad := range []string{"../etc", "6.7;rm -rf", "abc", "6.7.1.2"} {
		if _, err := ValidateWPVersion(bad); !errors.Is(err, core.ErrValidation) {
			t.Errorf("ValidateWPVersion(%q) err=%v, want ErrValidation", bad, err)
		}
	}

	if got := BuildSiteURL("shop.localhost", false, 8080, 8443); got != "http://shop.localhost:8080" {
		t.Errorf("BuildSiteURL http:8080 = %q", got)
	}
	if got := BuildSiteURL("shop.localhost", false, 80, 443); got != "http://shop.localhost" {
		t.Errorf("BuildSiteURL http:80 = %q", got)
	}
	if got := BuildSiteURL("shop.localhost", true, 8080, 8443); got != "https://shop.localhost:8443" {
		t.Errorf("BuildSiteURL https:8443 = %q", got)
	}
	if got := BuildSiteURL("shop.localhost", true, 80, 443); got != "https://shop.localhost" {
		t.Errorf("BuildSiteURL https:443 = %q", got)
	}
}

func TestEnsureCoreZipCacheAndOfflineFallback(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	paths := core.Paths{Root: ws}

	zipBytes := makeTestZip(t, map[string]string{
		"wordpress/index.php":            "<?php echo 'ok';",
		"wordpress/wp-includes/version.php": "<?php $wp_version = '6.7.1';",
	})

	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/wordpress-6.7.1.zip" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(zipBytes)
	}))

	inst := NewInstaller(paths, "test", nil, nil)
	inst.DownloadBaseURL = srv.URL

	// 1. Online download populates cache.
	gotPath, err := inst.EnsureCoreZip(ctx, "6.7.1", nil)
	if err != nil {
		t.Fatalf("EnsureCoreZip online: %v", err)
	}
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}

	// 2. Shut down server -> offline reuse MUST succeed without network!
	srv.Close()
	gotPath2, err := inst.EnsureCoreZip(ctx, "6.7.1", nil)
	if err != nil {
		t.Fatalf("EnsureCoreZip offline cached: %v", err)
	}
	if gotPath2 != gotPath || hits != 1 {
		t.Fatalf("expected cache hit; hits=%d path=%q", hits, gotPath2)
	}

	// 3. Uncached version while offline MUST return ErrExternal cleanly.
	if _, err := inst.EnsureCoreZip(ctx, "6.6.0", nil); !errors.Is(err, core.ErrExternal) {
		t.Fatalf("offline uncached err = %v, want ErrExternal", err)
	}

	// 4. ExtractCoreZip strips wordpress/ prefix cleanly.
	pubDir := filepath.Join(ws, "public")
	if err := ExtractCoreZip(gotPath, pubDir); err != nil {
		t.Fatalf("ExtractCoreZip: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pubDir, "wp-includes", "version.php")); err != nil {
		t.Fatalf("missing extracted version.php: %v", err)
	}
}

func TestExtractCoreZipBlocksZipSlip(t *testing.T) {
	ws := t.TempDir()
	badZip := filepath.Join(ws, "evil.zip")
	raw := makeTestZip(t, map[string]string{
		"wordpress/../../escape.php": "<?php evil();",
	})
	if err := os.WriteFile(badZip, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	err := ExtractCoreZip(badZip, filepath.Join(ws, "public"))
	if !errors.Is(err, core.ErrValidation) {
		t.Fatalf("expected ErrValidation blocking ZipSlip, got %v", err)
	}
	if _, stErr := os.Stat(filepath.Join(ws, "escape.php")); !errors.Is(stErr, os.ErrNotExist) {
		t.Fatalf("ZipSlip file escaped outside destDir!")
	}
}

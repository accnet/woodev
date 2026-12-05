package dns

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostsBlockEditorPreservesExternalLinesAndIsIdempotent(t *testing.T) {
	original := "127.0.0.1 localhost\n::1 localhost\n10.0.0.5 corp-internal.example\n"

	// 1. Add .test domains (ignores .localhost)
	out1 := ApplyHostsBlockToContent(original, []string{"shop.localhost", "blog.test", "alpha.test", "blog.test"})
	for _, want := range []string{
		"127.0.0.1 localhost",
		"10.0.0.5 corp-internal.example",
		"# woodev begin\n127.0.0.1 alpha.test\n127.0.0.1 blog.test\n# woodev end",
	} {
		if !strings.Contains(out1, want) {
			t.Errorf("ApplyHostsBlock missing %q:\n%s", want, out1)
		}
	}
	if strings.Contains(out1, "shop.localhost") {
		t.Errorf(".localhost domain should not be written to hosts file:\n%s", out1)
	}

	// 2. Idempotent re-apply produces byte-for-byte identical result
	out2 := ApplyHostsBlockToContent(out1, []string{"alpha.test", "blog.test"})
	if out2 != out1 {
		t.Fatalf("ApplyHostsBlock not idempotent:\n---1---\n%s\n---2---\n%s", out1, out2)
	}

	// 3. Lines AFTER block are also preserved when updating or removing block
	withTrailer := out1 + "\n192.168.1.10 nas.local\n"
	out3 := ApplyHostsBlockToContent(withTrailer, []string{"gamma.test"})
	if !strings.Contains(out3, "10.0.0.5 corp-internal.example") ||
		!strings.Contains(out3, "192.168.1.10 nas.local") ||
		!strings.Contains(out3, "127.0.0.1 gamma.test") ||
		strings.Contains(out3, "alpha.test") {
		t.Fatalf("updating block failed to preserve surrounding lines:\n%s", out3)
	}

	// 4. Empty .test list cleanly removes block while keeping all user lines intact
	out4 := ApplyHostsBlockToContent(out3, nil)
	if strings.Contains(out4, HostsBlockBegin) || !strings.Contains(out4, "192.168.1.10 nas.local") || !strings.Contains(out4, "10.0.0.5 corp-internal.example") {
		t.Fatalf("removing block damaged user lines:\n%s", out4)
	}
}

func TestLoopbackMUPluginInstallAndSafeRemove(t *testing.T) {
	pubDir := t.TempDir()

	path, err := InstallLoopbackMUPlugin(pubDir, 8080, 8443)
	if err != nil {
		t.Fatalf("InstallLoopbackMUPlugin: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "CURLOPT_CONNECT_TO") || !strings.Contains(string(raw), loopbackManagedHeader) {
		t.Fatalf("unexpected mu-plugin content:\n%s", string(raw))
	}

	// Remove deletes managed file
	if err := RemoveLoopbackMUPlugin(pubDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected managed mu-plugin removed")
	}

	// If user creates their own woodev-loopback.php without managed header, Remove MUST NOT delete it!
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte("<?php // custom user plugin\n"), 0o644)
	if err := RemoveLoopbackMUPlugin(pubDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("user-owned mu-plugin was unexpectedly deleted")
	}
}

func TestCheckResolvableLocalhost(t *testing.T) {
	st := CheckResolvable(context.Background(), "demo.localhost")
	if !st.Resolvable {
		t.Errorf("expected demo.localhost resolvable to loopback on Linux/WSL2, got %+v", st)
	}
}

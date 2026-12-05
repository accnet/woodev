package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/core"
)

func TestScrubSecretsAndDiagnosticsBundleRedaction(t *testing.T) {
	raw := "connecting with password=SuperSecret123 token=tok_abc999 Authorization: Bearer eyJhbGciOi.xyz cookie=woodev_session=deadbeef"
	scrubbed := ScrubSecrets(raw)
	for _, leaked := range []string{"SuperSecret123", "tok_abc999", "eyJhbGciOi.xyz", "deadbeef"} {
		if strings.Contains(scrubbed, leaked) {
			t.Fatalf("secret %q leaked in scrubbed text: %s", leaked, scrubbed)
		}
	}

	ws := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	d, err := StartDaemon(context.Background(), DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           port,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "diag-secret-boot-tok-999",
		Version:        "v0.1-diag",
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	defer d.Close()

	// Write a fake log line containing a secret to verify scrubbing in daemon-tail.log.
	_ = os.WriteFile(d.cfg.Paths.LogFilePath(), []byte("INFO auth token=SUPER_SECRET_LOG_TOKEN_XYZ\n"), 0o600)

	var buf bytes.Buffer
	if err := d.BuildDiagnosticsBundle(context.Background(), &buf); err != nil {
		t.Fatalf("BuildDiagnosticsBundle: %v", err)
	}

	gz, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)

	files := make(map[string]string)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		b, _ := io.ReadAll(tr)
		files[hdr.Name] = string(b)
	}
	if _, ok := files["woodev-diagnostics/diagnostics.txt"]; !ok {
		t.Fatal("missing diagnostics.txt in bundle")
	}
	if _, ok := files["woodev-diagnostics/settings-redacted.json"]; !ok {
		t.Fatal("missing settings-redacted.json in bundle")
	}
	for name, content := range files {
		for _, secret := range []string{"SUPER_SECRET_LOG_TOKEN_XYZ", "diag-secret-boot-tok-999", "EC PRIVATE KEY"} {
			if strings.Contains(content, secret) {
				t.Fatalf("secret %q leaked into diagnostics entry %s", secret, name)
			}
		}
	}
}

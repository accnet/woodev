package tls

import (
	"os"
	"strings"
	"testing"
)

func TestEnsureRootCAAndSiteCertAndTrustHelpers(t *testing.T) {
	mgr := NewManager(t.TempDir())

	ca1, err := mgr.EnsureRootCA()
	if err != nil {
		t.Fatalf("EnsureRootCA: %v", err)
	}
	if !ca1.Exists || ca1.Fingerprint == "" {
		t.Fatalf("unexpected CAInfo: %+v", ca1)
	}
	// Verify rootCA.key has strict 0600 permissions!
	kfi, err := os.Stat(mgr.RootKeyPath())
	if err != nil {
		t.Fatalf("stat rootCA.key: %v", err)
	}
	if kfi.Mode().Perm() != 0o600 {
		t.Fatalf("expected rootCA.key 0600, got %o", kfi.Mode().Perm())
	}

	// Idempotent second call returns exact same CA fingerprint.
	ca2, err := mgr.EnsureRootCA()
	if err != nil || ca2.Fingerprint != ca1.Fingerprint {
		t.Fatalf("expected idempotent Root CA, got %+v vs %+v (err=%v)", ca2, ca1, err)
	}

	// Issue per-site SAN leaf cert.
	leaf, err := mgr.EnsureSiteCert("my-shop", "my-shop.localhost")
	if err != nil {
		t.Fatalf("EnsureSiteCert: %v", err)
	}
	if !leaf.Renewed {
		t.Fatal("expected initial issuance Renewed=true")
	}
	if err := mgr.VerifySiteCert("my-shop", "my-shop.localhost"); err != nil {
		t.Fatalf("VerifySiteCert failed: %v", err)
	}
	if err := mgr.VerifySiteCert("my-shop", "other-site.localhost"); err == nil {
		t.Fatal("expected VerifySiteCert to fail for mismatched domain")
	}

	// Re-calling for same valid domain reuses existing cert (Renewed=false).
	leaf2, err := mgr.EnsureSiteCert("my-shop", "my-shop.localhost")
	if err != nil || leaf2.Renewed || leaf2.Fingerprint != leaf.Fingerprint {
		t.Fatalf("expected cert reuse, got %+v (err=%v)", leaf2, err)
	}

	// Changing domain automatically reissues cert with new SAN!
	leaf3, err := mgr.EnsureSiteCert("my-shop", "renamed-shop.localhost")
	if err != nil || !leaf3.Renewed {
		t.Fatalf("expected cert reissue on domain change, got %+v (err=%v)", leaf3, err)
	}
	if err := mgr.VerifySiteCert("my-shop", "renamed-shop.localhost"); err != nil {
		t.Fatalf("VerifySiteCert renamed domain failed: %v", err)
	}

	// Inspect trust helper commands.
	st, err := mgr.InspectTrust()
	if err != nil {
		t.Fatalf("InspectTrust: %v", err)
	}
	if len(st.Commands) < 4 || !strings.Contains(st.FirefoxGuide, "enterprise_roots") {
		t.Fatalf("unexpected trust helper output: %+v", st)
	}
}

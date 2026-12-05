package tls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
)

const (
	rootCAValidity    = 10 * 365 * 24 * time.Hour // 10 years
	siteCertValidity  = 825 * 24 * time.Hour      // <= 825 days (macOS/browser limit)
	renewBeforeExpiry = 30 * 24 * time.Hour       // auto-renew within 30 days of expiry
)

// CAInfo describes the WooDev Local Root CA persisted in state/ca/.
type CAInfo struct {
	CertPath    string `json:"cert_path"`
	KeyPath     string `json:"key_path"`
	Subject     string `json:"subject"`
	Fingerprint string `json:"fingerprint"`
	NotAfter    string `json:"not_after"`
	Exists      bool   `json:"exists"`
}

// SiteCertInfo describes an issued per-site TLS leaf certificate.
type SiteCertInfo struct {
	Slug        string   `json:"slug"`
	Domain      string   `json:"domain"`
	CertPath    string   `json:"cert_path"`
	KeyPath     string   `json:"key_path"`
	DNSNames    []string `json:"dns_names"`
	NotAfter    string   `json:"not_after"`
	Renewed     bool     `json:"renewed"`
	Fingerprint string   `json:"fingerprint"`
}

// Manager manages the local Root CA and per-site SAN certificates inside `<workspace>/state/ca` (TLS-01).
type Manager struct {
	caDir string
}

// NewManager creates a Local CA manager rooted at caDir (`<workspace>/state/ca`).
func NewManager(caDir string) *Manager {
	return &Manager{caDir: caDir}
}

func (m *Manager) RootCertPath() string { return filepath.Join(m.caDir, "rootCA.crt") }
func (m *Manager) RootKeyPath() string  { return filepath.Join(m.caDir, "rootCA.key") }
func (m *Manager) SitesDir() string     { return filepath.Join(m.caDir, "sites") }

func (m *Manager) SiteCertPath(slug string) string {
	return filepath.Join(m.SitesDir(), slug+".crt")
}

func (m *Manager) SiteKeyPath(slug string) string {
	return filepath.Join(m.SitesDir(), slug+".key")
}

// EnsureRootCA creates or loads the local ECDSA P-256 Root CA in state/ca (rootCA.key 0600, rootCA.crt 0644).
func (m *Manager) EnsureRootCA() (*CAInfo, error) {
	if err := os.MkdirAll(m.SitesDir(), 0o755); err != nil {
		return nil, core.ExternalError("tls", "failed creating state/ca directory", "", err)
	}
	if cert, _, err := m.loadRootCA(); err == nil {
		if time.Until(cert.NotAfter) > renewBeforeExpiry {
			return m.caInfoFromCert(cert), nil
		}
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "WooDev Local Development CA",
			Organization: []string{"WooDev Local Dev"},
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(rootCAValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	if err := fsutil.AtomicWrite(m.RootKeyPath(), keyPEM, 0o600); err != nil {
		return nil, err
	}
	if err := fsutil.AtomicWrite(m.RootCertPath(), certPEM, 0o644); err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return m.caInfoFromCert(cert), nil
}

// EnsureSiteCert issues or renews (if missing, mismatched domain SAN, or expiring within 30d) a leaf TLS cert for `slug` & `domain`.
func (m *Manager) EnsureSiteCert(slug, domain string) (*SiteCertInfo, error) {
	slug = strings.TrimSpace(slug)
	domain = strings.ToLower(strings.TrimSpace(domain))
	if slug == "" || domain == "" {
		return nil, core.ValidationError("tls", "site slug and domain are required for TLS certificate issuance", "", nil)
	}
	if _, err := m.EnsureRootCA(); err != nil {
		return nil, err
	}
	caCert, caKey, err := m.loadRootCA()
	if err != nil {
		return nil, err
	}

	certPath := m.SiteCertPath(slug)
	keyPath := m.SiteKeyPath(slug)

	// Reuse existing leaf certificate if still valid >30 days, signed by current CA, and matches domain SAN.
	if existing, err := loadCertPEM(certPath); err == nil {
		if _, kErr := os.Stat(keyPath); kErr == nil &&
			time.Until(existing.NotAfter) > renewBeforeExpiry &&
			containsDNSName(existing.DNSNames, domain) &&
			m.verifyLeafAgainstCA(existing, caCert, domain) == nil {
			return &SiteCertInfo{
				Slug:        slug,
				Domain:      domain,
				CertPath:    certPath,
				KeyPath:     keyPath,
				DNSNames:    existing.DNSNames,
				NotAfter:    existing.NotAfter.UTC().Format(time.RFC3339),
				Renewed:     false,
				Fingerprint: certFingerprint(existing.Raw),
			}, nil
		}
	}

	leafPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	dnsNames := []string{domain, "*." + domain}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   domain,
			Organization: []string{"WooDev Local Site"},
		},
		DNSNames:              dnsNames,
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(siteCertValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &leafPriv.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(leafPriv)
	if err != nil {
		return nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	if err := fsutil.AtomicWrite(keyPath, keyPEM, 0o600); err != nil {
		return nil, err
	}
	if err := fsutil.AtomicWrite(certPath, leafPEM, 0o644); err != nil {
		return nil, err
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &SiteCertInfo{
		Slug:        slug,
		Domain:      domain,
		CertPath:    certPath,
		KeyPath:     keyPath,
		DNSNames:    parsed.DNSNames,
		NotAfter:    parsed.NotAfter.UTC().Format(time.RFC3339),
		Renewed:     true,
		Fingerprint: certFingerprint(parsed.Raw),
	}, nil
}

// VerifySiteCert verifies that the site leaf certificate chains cleanly to the WooDev Root CA for `domain`.
func (m *Manager) VerifySiteCert(slug, domain string) error {
	caCert, _, err := m.loadRootCA()
	if err != nil {
		return err
	}
	leaf, err := loadCertPEM(m.SiteCertPath(slug))
	if err != nil {
		return err
	}
	return m.verifyLeafAgainstCA(leaf, caCert, domain)
}

func (m *Manager) verifyLeafAgainstCA(leaf, caCert *x509.Certificate, domain string) error {
	roots := x509.NewCertPool()
	roots.AddCert(caCert)
	_, err := leaf.Verify(x509.VerifyOptions{
		DNSName:     domain,
		Roots:       roots,
		CurrentTime: time.Now(),
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	return err
}

func (m *Manager) loadRootCA() (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cert, err := loadCertPEM(m.RootCertPath())
	if err != nil {
		return nil, nil, err
	}
	keyRaw, err := os.ReadFile(m.RootKeyPath())
	if err != nil {
		return nil, nil, err
	}
	blk, _ := pem.Decode(keyRaw)
	if blk == nil {
		return nil, nil, core.ValidationError("tls", "invalid PEM in rootCA.key", "", nil)
	}
	key, err := x509.ParseECPrivateKey(blk.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

func (m *Manager) caInfoFromCert(cert *x509.Certificate) *CAInfo {
	return &CAInfo{
		CertPath:    m.RootCertPath(),
		KeyPath:     m.RootKeyPath(),
		Subject:     cert.Subject.CommonName,
		Fingerprint: certFingerprint(cert.Raw),
		NotAfter:    cert.NotAfter.UTC().Format(time.RFC3339),
		Exists:      true,
	}
}

func loadCertPEM(p string) (*x509.Certificate, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(raw)
	if blk == nil {
		return nil, core.ValidationError("tls", "invalid PEM certificate "+filepath.Base(p), "", nil)
	}
	return x509.ParseCertificate(blk.Bytes)
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	return rand.Int(rand.Reader, limit)
}

func certFingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	hexStr := strings.ToUpper(hex.EncodeToString(sum[:]))
	var pairs []string
	for i := 0; i < len(hexStr); i += 2 {
		pairs = append(pairs, hexStr[i:i+2])
	}
	return strings.Join(pairs, ":")
}

func containsDNSName(names []string, target string) bool {
	for _, n := range names {
		if strings.EqualFold(n, target) {
			return true
		}
	}
	return false
}

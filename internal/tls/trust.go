package tls

import (
	"crypto/x509"
	"fmt"
	"os"
	"strings"
)

// TrustHelperCommand holds a copy-pasteable manual command for installing WooDev's Local Root CA without WooDev running sudo (TLS-03).
type TrustHelperCommand struct {
	Platform string `json:"platform"`
	Command  string `json:"command"`
	Notes    string `json:"notes,omitempty"`
}

// Status combines Root CA metadata, host trust detection, and zero-sudo trust helper commands (TLS-01/TLS-03).
type Status struct {
	CA           CAInfo               `json:"ca"`
	LinuxTrusted bool                 `json:"linux_trusted"`
	WSLDistro    string               `json:"wsl_distro,omitempty"`
	Commands     []TrustHelperCommand `json:"commands"`
	FirefoxGuide string               `json:"firefox_guide"`
}

// InspectTrust checks whether the WooDev Root CA is trusted by the host Linux system pool
// and generates non-privileged copy-pasteable install commands for Linux, Windows (WSL2), and Firefox (TLS-03).
func (m *Manager) InspectTrust() (Status, error) {
	caInfo, err := m.EnsureRootCA()
	if err != nil {
		return Status{}, err
	}
	linuxTrusted := m.isTrustedInLinuxPool()
	distro := strings.TrimSpace(os.Getenv("WSL_DISTRO_NAME"))
	certPath := caInfo.CertPath

	cmds := []TrustHelperCommand{
		{
			Platform: "AlmaLinux / RHEL / Rocky / Fedora",
			Command:  fmt.Sprintf("sudo cp %q /etc/pki/ca-trust/source/anchors/woodev-root-ca.crt && sudo update-ca-trust extract", certPath),
		},
		{
			Platform: "Ubuntu / Debian",
			Command:  fmt.Sprintf("sudo cp %q /usr/local/share/ca-certificates/woodev-root-ca.crt && sudo update-ca-certificates", certPath),
		},
		{
			Platform: "Arch Linux",
			Command:  fmt.Sprintf("sudo trust anchor --store %q", certPath),
		},
	}

	if distro != "" {
		winPath := fmt.Sprintf(`\\wsl.localhost\%s%s`, distro, strings.ReplaceAll(certPath, "/", `\`))
		cmds = append(cmds, TrustHelperCommand{
			Platform: "Windows (WSL2 — PowerShell as Administrator)",
			Command:  fmt.Sprintf(`Import-Certificate -FilePath "%s" -CertStoreLocation Cert:\LocalMachine\Root`, winPath),
			Notes:    "Required once so Chrome/Edge on Windows trust https://*.localhost sites served from WSL2.",
		})
	} else {
		cmds = append(cmds, TrustHelperCommand{
			Platform: "Windows (WSL2 — PowerShell as Administrator)",
			Command:  fmt.Sprintf(`Import-Certificate -FilePath "\\wsl.localhost\<DistroName>%s" -CertStoreLocation Cert:\LocalMachine\Root`, strings.ReplaceAll(certPath, "/", `\`)),
			Notes:    "Replace <DistroName> with your WSL distro name (from `wsl -l -q`).",
		})
	}

	return Status{
		CA:           *caInfo,
		LinuxTrusted: linuxTrusted,
		WSLDistro:    distro,
		Commands:     cmds,
		FirefoxGuide: "Firefox uses its own NSS certificate store: open about:config and set security.enterprise_roots.enabled = true (recommended), or import rootCA.crt under Settings -> Privacy & Security -> Certificates -> View Certificates -> Authorities.",
	}, nil
}

func (m *Manager) isTrustedInLinuxPool() bool {
	caCert, err := loadCertPEM(m.RootCertPath())
	if err != nil {
		return false
	}
	// Quick check: if system cert pool verifies the CA certificate directly or anchor file matches bytes.
	if pool, err := x509.SystemCertPool(); err == nil && pool != nil {
		if _, vErr := caCert.Verify(x509.VerifyOptions{Roots: pool}); vErr == nil {
			return true
		}
	}
	rootRaw, err := os.ReadFile(m.RootCertPath())
	if err != nil {
		return false
	}
	for _, p := range []string{
		"/etc/pki/ca-trust/source/anchors/woodev-root-ca.crt",
		"/usr/local/share/ca-certificates/woodev-root-ca.crt",
	} {
		if b, err := os.ReadFile(p); err == nil && string(b) == string(rootRaw) {
			return true
		}
	}
	return false
}

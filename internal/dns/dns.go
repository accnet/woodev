package dns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
)

const (
	LoopbackMUPluginName   = "woodev-loopback.php"
	loopbackManagedHeader  = "// Managed by WooDev (DNS-01 / ADR-009). Do not edit manually."
)

// Manager manages Docker network aliases for Nginx and WordPress .localhost loopback mu-plugins (DNS-01, SPK-05).
type Manager struct {
	Project string
	Docker  docker.Engine
	mu      sync.Mutex
}

// NewManager creates a DNS/alias manager scoped to a compose project.
func NewManager(project string, eng docker.Engine) *Manager {
	if strings.TrimSpace(project) == "" {
		project = "woodev"
	}
	return &Manager{
		Project: project,
		Docker:  eng,
	}
}

// SyncNginxAliases dynamically updates the Nginx container's aliases on `<project>_woodev_net`,
// ALWAYS preserving the "nginx" alias required by CURLOPT_CONNECT_TO (SPK-05 finding).
func (m *Manager) SyncNginxAliases(ctx context.Context, domains []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.Docker == nil {
		return core.PreconditionError("docker engine unavailable", "", nil)
	}
	list, err := m.Docker.ListContainers(ctx, m.Project)
	if err != nil {
		return err
	}
	var nginxID string
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == "nginx" && c.State == "running" {
			nginxID = c.ID
			break
		}
	}
	if nginxID == "" {
		return core.PreconditionError(fmt.Sprintf("running nginx container not found in project %q", m.Project), "Start the shared stack first.", nil)
	}

	aliases := buildAliasList(domains)
	netName := m.Project + "_woodev_net"

	// Disconnect then reconnect with the full alias set (always preserving "nginx").
	if err := m.Docker.NetworkDisconnect(ctx, netName, nginxID); err != nil {
		// If already disconnected, continue to connect.
		if !strings.Contains(strings.ToLower(err.Error()), "not connected") {
			return core.ExternalError("docker", fmt.Sprintf("network disconnect %s failed: %v", netName, err), "", err)
		}
	}
	if err := m.Docker.NetworkConnect(ctx, netName, nginxID, aliases); err != nil {
		return core.ExternalError("docker", fmt.Sprintf("network connect %s failed: %v", netName, err), "", err)
	}
	return nil
}

func buildAliasList(domains []string) []string {
	seen := map[string]bool{"nginx": true}
	var extras []string
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		extras = append(extras, d)
	}
	sort.Strings(extras)
	return append([]string{"nginx"}, extras...)
}

// RenderLoopbackMUPlugin returns the managed WordPress mu-plugin routing *.localhost loopback cURL requests
// via CURLOPT_CONNECT_TO to the shared `nginx` container (ADR-009, SPK-05, R19).
func RenderLoopbackMUPlugin(httpPort, httpsPort int) string {
	if httpPort <= 0 {
		httpPort = 8080
	}
	if httpsPort <= 0 {
		httpsPort = 8443
	}
	return fmt.Sprintf(`<?php
/**
 * Plugin Name: WooDev Localhost Loopback Bridge
 * Description: Routes internal WordPress loopback and WP-Cron requests for *.localhost domains to the shared WooDev Nginx container (ADR-009 / R19).
 * Author: WooDev
 */
%s

if ( ! defined( 'ABSPATH' ) ) {
	exit;
}

add_action( 'http_api_curl', function ( $handle, $parsed_args, $url ) {
	$parts = wp_parse_url( $url );
	if ( empty( $parts['host'] ) ) {
		return;
	}
	$host = strtolower( $parts['host'] );
	if ( substr( $host, -10 ) !== '.localhost' ) {
		return;
	}
	$scheme = isset( $parts['scheme'] ) ? strtolower( $parts['scheme'] ) : 'http';
	$port   = isset( $parts['port'] ) ? (int) $parts['port'] : ( $scheme === 'https' ? %d : %d );
	curl_setopt( $handle, CURLOPT_CONNECT_TO, array( sprintf( '%%s:%%d:nginx:%%d', $host, $port, $port ) ) );
}, 10, 3 );
`, loopbackManagedHeader, httpsPort, httpPort)
}

// InstallLoopbackMUPlugin writes sites/<slug>/public/wp-content/mu-plugins/woodev-loopback.php for .localhost sites.
func InstallLoopbackMUPlugin(sitePublicDir string, httpPort, httpsPort int) (string, error) {
	muDir := filepath.Join(sitePublicDir, "wp-content", "mu-plugins")
	if err := os.MkdirAll(muDir, 0o755); err != nil {
		return "", core.ExternalError("fs", "cannot create mu-plugins directory", "", err)
	}
	dst := filepath.Join(muDir, LoopbackMUPluginName)
	content := RenderLoopbackMUPlugin(httpPort, httpsPort)
	if err := fsutil.AtomicWrite(dst, []byte(content), 0o644); err != nil {
		return "", core.ExternalError("fs", "cannot write woodev-loopback.php", "", err)
	}
	return dst, nil
}

// RemoveLoopbackMUPlugin deletes woodev-loopback.php ONLY if it carries the WooDev managed header (safe on .test switch / delete).
func RemoveLoopbackMUPlugin(sitePublicDir string) error {
	dst := filepath.Join(sitePublicDir, "wp-content", "mu-plugins", LoopbackMUPluginName)
	raw, err := os.ReadFile(dst)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.Contains(string(raw), loopbackManagedHeader) {
		return nil // user-owned file, do not touch
	}
	return os.Remove(dst)
}

// ResolutionStatus reports whether a site domain resolves to loopback (127.0.0.1 / ::1) from the host.
type ResolutionStatus struct {
	Domain     string   `json:"domain"`
	Resolvable bool     `json:"resolvable"`
	Addresses  []string `json:"addresses,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// CheckResolvable resolves domain using the host resolver and verifies it points to loopback (127.0.0.1 / ::1).
// For *.localhost domains, honors RFC 6761 (browsers and glibc myhostname resolve *.localhost to loopback even when pure-Go DNS skips NSS).
func CheckResolvable(ctx context.Context, domain string) ResolutionStatus {
	d := strings.ToLower(strings.TrimSpace(domain))
	resCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(resCtx, d)
	if err == nil {
		var ips []string
		loopbackOK := false
		for _, a := range addrs {
			ips = append(ips, a.IP.String())
			if a.IP.IsLoopback() {
				loopbackOK = true
			}
		}
		if loopbackOK {
			return ResolutionStatus{
				Domain:     d,
				Resolvable: true,
				Addresses:  ips,
			}
		}
	}
	if d == "localhost" || strings.HasSuffix(d, ".localhost") {
		return ResolutionStatus{
			Domain:     d,
			Resolvable: true,
			Addresses:  []string{"127.0.0.1", "::1"},
		}
	}
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	return ResolutionStatus{Domain: d, Resolvable: false, Error: errMsg}
}

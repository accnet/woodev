package webserver

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/runtime"
)

var vhostSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)

// VhostSpec models a per-site Nginx virtual host configuration (WEB-01).
type VhostSpec struct {
	Slug         string
	Name         string
	Domain       string
	RuntimeID    string
	HTTPPort      int
	HTTPSPort     int
	HTTPSEnabled  bool
	HTTPSRedirect bool   // TLS-02: optional 301 HTTP -> HTTPS redirect
	Enabled       bool
	GenericPHP   bool   // SITE-22: blank PHP vhost without WordPress-specific rewrites
	MaxBodySize  string // default "64M"
	ReadTimeout  int    // seconds, default 120
}

// RenderVhost deterministically generates `<slug>.conf` for Nginx (enabled WP/Woo site or disabled 503 page).
func RenderVhost(spec VhostSpec) ([]byte, error) {
	if !vhostSlugRe.MatchString(spec.Slug) || strings.HasSuffix(spec.Slug, "-") {
		return nil, core.ValidationError("slug", fmt.Sprintf("invalid vhost slug %q", spec.Slug), "", nil)
	}
	if strings.TrimSpace(spec.Domain) == "" || strings.ContainsAny(spec.Domain, " \t\r\n;\"'") {
		return nil, core.ValidationError("domain", fmt.Sprintf("invalid vhost domain %q", spec.Domain), "", nil)
	}
	if spec.HTTPPort <= 0 {
		spec.HTTPPort = 8080
	}
	if spec.HTTPSPort <= 0 {
		spec.HTTPSPort = 8443
	}
	if strings.TrimSpace(spec.MaxBodySize) == "" {
		spec.MaxBodySize = "64M"
	}
	if spec.ReadTimeout <= 0 {
		spec.ReadTimeout = 120
	}
	if strings.TrimSpace(spec.Name) == "" {
		spec.Name = spec.Slug
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Managed by WooDev (WEB-01). Vhost for %s (%s).\n", spec.Slug, spec.Domain)

	if !spec.Enabled {
		writeDisabledServer(&b, spec, false)
		if spec.HTTPSEnabled {
			b.WriteString("\n")
			writeDisabledServer(&b, spec, true)
		}
		return []byte(b.String()), nil
	}

	if strings.TrimSpace(spec.RuntimeID) == "" || !strings.HasPrefix(spec.RuntimeID, "php-") {
		return nil, core.ValidationError("runtime_id", fmt.Sprintf("invalid runtime ID %q", spec.RuntimeID), "", nil)
	}

	if spec.HTTPSEnabled && spec.HTTPSRedirect {
		writeHTTPSRedirectServer(&b, spec)
		b.WriteString("\n")
		writeActiveServer(&b, spec, true)
		return []byte(b.String()), nil
	}
	writeActiveServer(&b, spec, false)
	if spec.HTTPSEnabled {
		b.WriteString("\n")
		writeActiveServer(&b, spec, true)
	}
	return []byte(b.String()), nil
}

func writeHTTPSRedirectServer(b *strings.Builder, spec VhostSpec) {
	b.WriteString("server {\n")
	fmt.Fprintf(b, "    listen %d;\n", spec.HTTPPort)
	fmt.Fprintf(b, "    listen [::]:%d;\n", spec.HTTPPort)
	fmt.Fprintf(b, "    server_name %s;\n", spec.Domain)
	if spec.HTTPSPort == 443 {
		fmt.Fprintf(b, "    return 301 https://%s$request_uri;\n", spec.Domain)
	} else {
		fmt.Fprintf(b, "    return 301 https://%s:%d$request_uri;\n", spec.Domain, spec.HTTPSPort)
	}
	b.WriteString("}\n")
}

func writeActiveServer(b *strings.Builder, spec VhostSpec, tls bool) {
	siteRoot := "/srv/sites/" + spec.Slug
	sock := runtime.SocketPath(spec.RuntimeID, spec.Slug)

	b.WriteString("server {\n")
	if tls {
		fmt.Fprintf(b, "    listen %d ssl;\n", spec.HTTPSPort)
		fmt.Fprintf(b, "    listen [::]:%d ssl;\n", spec.HTTPSPort)
		b.WriteString("    http2 on;\n")
		fmt.Fprintf(b, "    ssl_certificate /etc/woodev-ca/sites/%s.crt;\n", spec.Slug)
		fmt.Fprintf(b, "    ssl_certificate_key /etc/woodev-ca/sites/%s.key;\n", spec.Slug)
		b.WriteString("    ssl_protocols TLSv1.2 TLSv1.3;\n")
	} else {
		fmt.Fprintf(b, "    listen %d;\n", spec.HTTPPort)
		fmt.Fprintf(b, "    listen [::]:%d;\n", spec.HTTPPort)
	}
	fmt.Fprintf(b, "    server_name %s;\n", spec.Domain)
	fmt.Fprintf(b, "    root %s/public;\n", siteRoot)
	b.WriteString("    index index.php index.html index.htm;\n\n")

	fmt.Fprintf(b, "    client_max_body_size %s;\n", spec.MaxBodySize)
	fmt.Fprintf(b, "    access_log %s/logs/nginx-access.log;\n", siteRoot)
	fmt.Fprintf(b, "    error_log %s/logs/nginx-error.log warn;\n\n", siteRoot)

	if !spec.GenericPHP {
		b.WriteString("    # Block hidden files (.git, .env, .htaccess) and wp-config.php\n")
		b.WriteString("    location ~* /\\. {\n")
		b.WriteString("        deny all;\n")
		b.WriteString("        access_log off;\n")
		b.WriteString("        log_not_found off;\n")
		b.WriteString("    }\n")
		b.WriteString("    location = /wp-config.php {\n")
		b.WriteString("        deny all;\n")
		b.WriteString("    }\n\n")
		b.WriteString("    # WordPress permalinks & WooCommerce REST routes\n")
		b.WriteString("    location / {\n")
		b.WriteString("        try_files $uri $uri/ /index.php?$args;\n")
		b.WriteString("    }\n\n")
	} else {
		b.WriteString("    # Block hidden files (.git, .env, .htaccess)\n")
		b.WriteString("    location ~* /\\. {\n")
		b.WriteString("        deny all;\n")
		b.WriteString("        access_log off;\n")
		b.WriteString("        log_not_found off;\n")
		b.WriteString("    }\n\n")
		b.WriteString("    # Generic PHP document root (no WordPress rewrite)\n")
		b.WriteString("    location / {\n")
		b.WriteString("        try_files $uri $uri/ =404;\n")
		b.WriteString("    }\n\n")
	}

	b.WriteString("    # Internal PHP-FPM ping probe\n")
	b.WriteString("    location = /__woodev_ping {\n")
	b.WriteString("        allow 127.0.0.1;\n")
	b.WriteString("        allow ::1;\n")
	b.WriteString("        deny all;\n")
	b.WriteString("        include fastcgi_params;\n")
	b.WriteString("        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;\n")
	fmt.Fprintf(b, "        fastcgi_pass unix:%s;\n", sock)
	b.WriteString("    }\n\n")

	b.WriteString("    location ~ \\.php$ {\n")
	b.WriteString("        try_files $uri =404;\n")
	b.WriteString("        include fastcgi_params;\n")
	b.WriteString("        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;\n")
	b.WriteString("        fastcgi_param HTTP_HOST $http_host;\n")
	if tls {
		b.WriteString("        fastcgi_param HTTPS on;\n")
	}
	fmt.Fprintf(b, "        fastcgi_read_timeout %ds;\n", spec.ReadTimeout)
	fmt.Fprintf(b, "        fastcgi_pass unix:%s;\n", sock)
	b.WriteString("    }\n\n")

	fmt.Fprintf(b, "    # User custom Nginx rules (never overwritten by WooDev)\n")
	fmt.Fprintf(b, "    include %s/conf/nginx/custom.conf;\n", siteRoot)
	b.WriteString("}\n")
}

func writeDisabledServer(b *strings.Builder, spec VhostSpec, tls bool) {
	b.WriteString("server {\n")
	if tls {
		fmt.Fprintf(b, "    listen %d ssl;\n", spec.HTTPSPort)
		fmt.Fprintf(b, "    listen [::]:%d ssl;\n", spec.HTTPSPort)
		fmt.Fprintf(b, "    ssl_certificate /etc/woodev-ca/sites/%s.crt;\n", spec.Slug)
		fmt.Fprintf(b, "    ssl_certificate_key /etc/woodev-ca/sites/%s.key;\n", spec.Slug)
	} else {
		fmt.Fprintf(b, "    listen %d;\n", spec.HTTPPort)
		fmt.Fprintf(b, "    listen [::]:%d;\n", spec.HTTPPort)
	}
	fmt.Fprintf(b, "    server_name %s;\n", spec.Domain)
	b.WriteString("    default_type text/html;\n")
	b.WriteString("    location / {\n")
	safeName := strings.NewReplacer(`"`, "", `'`, "", "\n", " ", "\r", "").Replace(spec.Name)
	fmt.Fprintf(b, "        return 503 \"<!doctype html><html><head><meta charset=utf-8><title>Site Disabled</title></head><body style='font-family:system-ui;padding:40px'><h1>Site Disabled</h1><p><strong>%s</strong> (%s) is currently disabled in WooDev. Enable it from the WooDev panel to resume serving traffic.</p></body></html>\";\n", safeName, spec.Domain)
	b.WriteString("    }\n")
	b.WriteString("}\n")
}

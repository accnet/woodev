package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/settings"
	"github.com/accnet/woodev/internal/web/components"
	"github.com/accnet/woodev/internal/web/views"
)

// SettingsService is the narrow application-layer interface required by /settings routes (SET-01 / NET-01 / SET-02).
type SettingsService interface {
	LoadSettings(ctx context.Context) (settings.Config, error)
	SitesCount(ctx context.Context) int
	SaveSettings(ctx context.Context, cfg settings.Config, restartStack bool) error
	DiagnosticsText(ctx context.Context) string
}

// DiagnosticsBundleProvider is optionally implemented by SettingsService to stream a redacted `.tar.gz` diagnostics bundle (SET-02).
type DiagnosticsBundleProvider interface {
	BuildDiagnosticsBundle(ctx context.Context, dst io.Writer) error
}

func (s *Server) buildSettingsProps(ctx context.Context, cfg settings.Config) views.SettingsPageProps {
	count := 0
	diag := ""
	if s.Settings != nil {
		count = s.Settings.SitesCount(ctx)
		diag = s.Settings.DiagnosticsText(ctx)
	}
	tone, label, httpPort, activeCount := s.stackShellMeta(ctx)
	return views.SettingsPageProps{
		Shell: components.ShellProps{
			Title:           "Settings",
			ActiveNav:       "settings",
			CSRFToken:       CSRFTokenFromContext(ctx),
			Version:         s.Version,
			StackTone:       tone,
			StackLabel:      label,
			HTTPPort:        httpPort,
			ActiveJobs:      activeCount,
			DrawerActiveTab: "activity",
			EnableSSE:       true,
		},
		Config:          cfg,
		HasSites:        count > 0,
		SitesCount:      count,
		DiagnosticsText: diag,
		FieldErrors:     map[string]string{},
	}
}

func (s *Server) handleSettingsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg := settings.DefaultConfig("")
	if s.Settings != nil {
		if loaded, err := s.Settings.LoadSettings(ctx); err == nil {
			cfg = loaded
		}
	}
	props := s.buildSettingsProps(ctx, cfg)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "main-content" {
		_ = views.SettingsContent(props).Render(ctx, w)
		return
	}
	_ = views.SettingsPage(props).Render(ctx, w)
}

func (s *Server) handleSettingsSave(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Settings == nil {
		http.Error(w, "settings service unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}

	cur, err := s.Settings.LoadSettings(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	hasSites := s.Settings.SitesCount(ctx) > 0

	next := cur
	fieldErrs := map[string]string{}

	if v := strings.TrimSpace(r.FormValue("http_port")); v != "" {
		if n, pErr := strconv.Atoi(v); pErr != nil || n < 1 || n > 65535 {
			fieldErrs["http_port"] = "Enter a valid TCP port (1..65535)."
		} else {
			next.HTTPPort = n
		}
	}
	if v := strings.TrimSpace(r.FormValue("https_port")); v != "" {
		if n, pErr := strconv.Atoi(v); pErr != nil || n < 1 || n > 65535 {
			fieldErrs["https_port"] = "Enter a valid TCP port (1..65535)."
		} else {
			next.HTTPSPort = n
		}
	}
	if v := strings.TrimSpace(r.FormValue("mailpit_port")); v != "" {
		if n, pErr := strconv.Atoi(v); pErr != nil || n < 1 || n > 65535 {
			fieldErrs["mailpit_port"] = "Enter a valid TCP port (1..65535)."
		} else {
			next.MailpitPort = n
		}
	}
	if next.HTTPPort == next.HTTPSPort {
		fieldErrs["https_port"] = "HTTPS port must differ from HTTP port."
	}

	if v := strings.TrimSpace(r.FormValue("domain_suffix")); v != "" {
		next.DomainSuffix = v
	}
	if v := strings.TrimSpace(r.FormValue("default_runtime_id")); v != "" {
		next.DefaultRuntimeID = v
	}
	if v := strings.TrimSpace(r.FormValue("appearance")); v != "" {
		next.Appearance = v
	}
	if v := strings.TrimSpace(r.FormValue("default_ide")); v != "" {
		next.DefaultIDE = v
	}
	if v := strings.TrimSpace(r.FormValue("default_site_kind")); v == "wp" || v == "woo" || v == "blank" {
		next.DefaultSiteKind = v
	}
	if v := strings.TrimSpace(r.FormValue("retention_count")); v != "" {
		if n, rErr := strconv.Atoi(v); rErr != nil || n < 1 || n > 50 {
			fieldErrs["retention_count"] = "Enter a retention count between 1 and 50."
		} else {
			next.RetentionCount = n
		}
	}
	next.DefaultWPDebug = r.FormValue("default_wp_debug") == "on" || r.FormValue("default_wp_debug") == "true" || r.FormValue("default_wp_debug") == "1"
	next.LANAccess = r.FormValue("lan_access") == "on" || r.FormValue("lan_access") == "true" || r.FormValue("lan_access") == "1"
	next.AutoStart = r.FormValue("auto_start") == "on" || r.FormValue("auto_start") == "true" || r.FormValue("auto_start") == "1"

	if err := next.Validate(); err != nil && len(fieldErrs) == 0 {
		fieldErrs["domain_suffix"] = err.Error()
	}

	if len(fieldErrs) > 0 {
		props := s.buildSettingsProps(ctx, next)
		props.FieldErrors = fieldErrs
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = views.SettingsContent(props).Render(ctx, w)
		return
	}

	portsChanged := next.HTTPPort != cur.HTTPPort || next.HTTPSPort != cur.HTTPSPort || next.MailpitPort != cur.MailpitPort
	lanChanged := next.LANAccess != cur.LANAccess
	needsRestart := portsChanged || lanChanged
	confirmed := r.FormValue("confirm_restart") == "1"

	// AC: changes requiring service restart (or port migration when sites exist) must display impact confirmation before saving!
	if needsRestart && !confirmed {
		summary := fmt.Sprintf("Updating shared ports (HTTP %d→%d, HTTPS %d→%d, Mailpit %d→%d) requires re-rendering compose.yaml and restarting the shared stack.", cur.HTTPPort, next.HTTPPort, cur.HTTPSPort, next.HTTPSPort, cur.MailpitPort, next.MailpitPort)
		if portsChanged && hasSites {
			summary = fmt.Sprintf("Migrating shared ports (HTTP %d→%d, HTTPS %d→%d, Mailpit %d→%d) with existing website(s) will automatically back up all site databases, update Nginx vhosts, recreate Nginx, and run WP-CLI search-replace.", cur.HTTPPort, next.HTTPPort, cur.HTTPSPort, next.HTTPSPort, cur.MailpitPort, next.MailpitPort)
		} else if lanChanged && !portsChanged {
			if next.LANAccess {
				summary = "Enabling LAN access publishes Nginx HTTP/HTTPS on 0.0.0.0 so devices on your local network can reach your sites (WooDev panel stays 127.0.0.1-only). This restarts Nginx."
			} else {
				summary = "Disabling LAN access restricts Nginx HTTP/HTTPS strictly to 127.0.0.1. This restarts Nginx."
			}
		}
		props := s.buildSettingsProps(ctx, next)
		props.ConfirmModal = &views.SettingsRestartConfirm{
			Summary:         summary,
			HTTPPort:        next.HTTPPort,
			HTTPSPort:       next.HTTPSPort,
			MailpitPort:     next.MailpitPort,
			Suffix:          next.DomainSuffix,
			RuntimeID:       next.DefaultRuntimeID,
			AutoStart:       next.AutoStart,
			Appearance:      next.Appearance,
			LANAccess:       next.LANAccess,
			RetentionCount:  next.RetentionCount,
			DefaultIDE:      next.DefaultIDE,
			DefaultSiteKind: next.DefaultSiteKind,
			DefaultWPDebug:  next.DefaultWPDebug,
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = views.SettingsContent(props).Render(ctx, w)
		return
	}

	if portsChanged && hasSites && s.Hardening != nil {
		// Save non-port settings first, then run safe transactional port migration job (HRD-04)!
		nonPort := next
		nonPort.HTTPPort = cur.HTTPPort
		nonPort.HTTPSPort = cur.HTTPSPort
		nonPort.MailpitPort = cur.MailpitPort
		_ = s.Settings.SaveSettings(ctx, nonPort, lanChanged)
		jobID, mErr := s.Hardening.MigratePorts(ctx, next.HTTPPort, next.HTTPSPort, next.MailpitPort, "web")
		if mErr != nil {
			props := s.buildSettingsProps(ctx, next)
			props.FormError = mErr.Error()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = views.SettingsContent(props).Render(ctx, w)
			return
		}
		s.renderJobProgressFragment(w, r, jobID)
		return
	}

	if err := s.Settings.SaveSettings(ctx, next, needsRestart); err != nil {
		props := s.buildSettingsProps(ctx, next)
		props.FormError = err.Error()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = views.SettingsContent(props).Render(ctx, w)
		return
	}

	msg := "Settings saved."
	if needsRestart {
		msg = "Settings saved and shared stack restart triggered."
	}
	trig, _ := json.Marshal(map[string]any{
		"woodev:toast": map[string]string{
			"tone":    "ok",
			"title":   "Settings updated",
			"message": msg,
		},
	})
	w.Header().Set("HX-Trigger", string(trig))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	props := s.buildSettingsProps(ctx, next)
	props.SavedBanner = msg
	_ = views.SettingsContent(props).Render(ctx, w)
}

func (s *Server) handleDiagnosticsDownload(w http.ResponseWriter, r *http.Request) {
	prov, ok := s.Settings.(DiagnosticsBundleProvider)
	if !ok || prov == nil {
		http.Error(w, "diagnostics bundle unavailable", http.StatusServiceUnavailable)
		return
	}
	filename := fmt.Sprintf("woodev-diagnostics-%s.tar.gz", time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, filename))
	if err := prov.BuildDiagnosticsBundle(r.Context(), w); err != nil {
		s.logger.Warn("failed streaming diagnostics bundle", "err", err)
	}
}

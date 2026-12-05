package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/accnet/woodev/internal/settings"
	"github.com/accnet/woodev/internal/web/components"
	"github.com/accnet/woodev/internal/web/views"
)

// SettingsService is the narrow application-layer interface required by /settings routes (SET-01).
type SettingsService interface {
	LoadSettings(ctx context.Context) (settings.Config, error)
	SitesCount(ctx context.Context) int
	SaveSettings(ctx context.Context, cfg settings.Config, restartStack bool) error
	DiagnosticsText(ctx context.Context) string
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

	if !hasSites {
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
	next.AutoStart = r.FormValue("auto_start") == "on" || r.FormValue("auto_start") == "true"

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
	confirmed := r.FormValue("confirm_restart") == "1"

	// AC: changes requiring service restart must display impact confirmation before saving!
	if portsChanged && !confirmed {
		props := s.buildSettingsProps(ctx, next)
		props.ConfirmModal = &views.SettingsRestartConfirm{
			Summary:     fmt.Sprintf("Updating shared ports (HTTP %d→%d, HTTPS %d→%d, Mailpit %d→%d) requires re-rendering compose.yaml and restarting the shared stack.", cur.HTTPPort, next.HTTPPort, cur.HTTPSPort, next.HTTPSPort, cur.MailpitPort, next.MailpitPort),
			HTTPPort:    next.HTTPPort,
			HTTPSPort:   next.HTTPSPort,
			MailpitPort: next.MailpitPort,
			Suffix:      next.DomainSuffix,
			RuntimeID:   next.DefaultRuntimeID,
			AutoStart:   next.AutoStart,
			Appearance:  next.Appearance,
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = views.SettingsContent(props).Render(ctx, w)
		return
	}

	if err := s.Settings.SaveSettings(ctx, next, portsChanged); err != nil {
		props := s.buildSettingsProps(ctx, next)
		props.FormError = err.Error()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = views.SettingsContent(props).Render(ctx, w)
		return
	}

	msg := "Settings saved."
	if portsChanged {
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

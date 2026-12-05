package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/web/views"
	"github.com/accnet/woodev/internal/wordpress"
)

// WPToolsService exposes WP cache clearing and reversible recovery operations (WP-10).
type WPToolsService interface {
	GetSiteWPRecoveryStatus(ctx context.Context, slug string) (wordpress.RecoveryStatus, error)
	ClearSiteCaches(ctx context.Context, slug string) (wordpress.ClearCacheResult, error)
	DisableSitePlugins(ctx context.Context, slug string) (wordpress.RecoveryStatus, error)
	RestoreSitePlugins(ctx context.Context, slug string) (wordpress.RecoveryStatus, error)
	SwitchSiteDefaultTheme(ctx context.Context, slug string) (wordpress.RecoveryStatus, error)
	RestoreSitePreviousTheme(ctx context.Context, slug string) (wordpress.RecoveryStatus, error)
	ResetSiteWPAdminPassword(ctx context.Context, slug, customPass string) (wordpress.ResetAdminPasswordResult, error)
}

func (s *Server) renderWPToolsCard(w http.ResponseWriter, r *http.Request, slug string, st wordpress.RecoveryStatus, okMsg, errMsg, revealedPass, toastTitle, toastMsg string, statusCode int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if toastTitle != "" {
		tone := "ok"
		if errMsg != "" {
			tone = "err"
		}
		trig, _ := json.Marshal(map[string]any{
			"woodev:toast": map[string]string{
				"tone":    tone,
				"title":   toastTitle,
				"message": toastMsg,
			},
		})
		w.Header().Set("HX-Trigger", string(trig))
	}
	if statusCode > 0 {
		w.WriteHeader(statusCode)
	}
	_ = views.SiteWPToolsCard(views.WPToolsCardProps{
		Slug:            slug,
		Status:          st,
		Ready:           true,
		StatusMessage:   okMsg,
		ErrorMessage:    errMsg,
		RevealedNewPass: revealedPass,
	}).Render(r.Context(), w)
}

func (s *Server) handleSiteWPClearCache(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.PathValue("slug")
	if s.WPTools == nil {
		http.Error(w, "WP tools service unavailable", http.StatusServiceUnavailable)
		return
	}
	res, err := s.WPTools.ClearSiteCaches(ctx, slug)
	st, _ := s.WPTools.GetSiteWPRecoveryStatus(ctx, slug)
	if err != nil {
		s.renderWPToolsCard(w, r, slug, st, "", err.Error(), "", "Clear cache failed", err.Error(), core.HTTPStatus(err))
		return
	}
	s.renderWPToolsCard(w, r, slug, st, res.Summary, "", "", "Caches cleared", res.Summary, http.StatusOK)
}

func (s *Server) handleSiteWPPluginsToggle(disable bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		slug := r.PathValue("slug")
		if s.WPTools == nil {
			http.Error(w, "WP tools service unavailable", http.StatusServiceUnavailable)
			return
		}
		var (
			st  wordpress.RecoveryStatus
			err error
		)
		if disable {
			st, err = s.WPTools.DisableSitePlugins(ctx, slug)
		} else {
			st, err = s.WPTools.RestoreSitePlugins(ctx, slug)
		}
		if err != nil {
			cur, _ := s.WPTools.GetSiteWPRecoveryStatus(ctx, slug)
			s.renderWPToolsCard(w, r, slug, cur, "", err.Error(), "", "Plugin recovery failed", err.Error(), core.HTTPStatus(err))
			return
		}
		if disable {
			s.renderWPToolsCard(w, r, slug, st,
				"All plugins temporarily moved to wp-content/plugins.woodev-disabled. Click Restore Plugins anytime to undo.",
				"", "", "Plugins disabled (recovery)", "Moved wp-content/plugins aside safely.", http.StatusOK)
			return
		}
		s.renderWPToolsCard(w, r, slug, st,
			"Restored wp-content/plugins from recovery backup.",
			"", "", "Plugins restored", "Original plugins directory is back in place.", http.StatusOK)
	}
}

func (s *Server) handleSiteWPThemeRecovery(restore bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		slug := r.PathValue("slug")
		if s.WPTools == nil {
			http.Error(w, "WP tools service unavailable", http.StatusServiceUnavailable)
			return
		}
		var (
			st  wordpress.RecoveryStatus
			err error
		)
		if restore {
			st, err = s.WPTools.RestoreSitePreviousTheme(ctx, slug)
		} else {
			st, err = s.WPTools.SwitchSiteDefaultTheme(ctx, slug)
		}
		if err != nil {
			cur, _ := s.WPTools.GetSiteWPRecoveryStatus(ctx, slug)
			s.renderWPToolsCard(w, r, slug, cur, "", err.Error(), "", "Theme recovery failed", err.Error(), core.HTTPStatus(err))
			return
		}
		if restore {
			msg := fmt.Sprintf("Restored previous theme (%s).", st.ActiveTheme)
			s.renderWPToolsCard(w, r, slug, st, msg, "", "", "Theme restored", msg, http.StatusOK)
			return
		}
		msg := fmt.Sprintf("Switched active theme to default (%s). Previous theme saved for 1-click undo.", st.ActiveTheme)
		s.renderWPToolsCard(w, r, slug, st, msg, "", "", "Switched to default theme", msg, http.StatusOK)
	}
}

func (s *Server) handleSiteWPResetAdminPassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.PathValue("slug")
	if s.WPTools == nil {
		http.Error(w, "WP tools service unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	customPass := strings.TrimSpace(r.FormValue("new_password"))
	res, err := s.WPTools.ResetSiteWPAdminPassword(ctx, slug, customPass)
	st, _ := s.WPTools.GetSiteWPRecoveryStatus(ctx, slug)
	if err != nil {
		s.renderWPToolsCard(w, r, slug, st, "", err.Error(), "", "Password reset failed", err.Error(), core.HTTPStatus(err))
		return
	}
	msg := fmt.Sprintf("Reset password for WP admin user %q and synced stored secret.", res.AdminUser)
	if res.BackupFile != "" {
		msg += fmt.Sprintf(" Pre-reset DB backup saved: %s.", res.BackupFile)
	}
	s.renderWPToolsCard(w, r, slug, st, msg, "", res.NewPassword, "Admin password reset", "Updated via WP-CLI with pre-reset DB safety backup.", http.StatusOK)
}

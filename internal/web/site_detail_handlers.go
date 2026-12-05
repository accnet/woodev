package web

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/web/components"
	"github.com/accnet/woodev/internal/web/views"
)

// SiteDetailsExtras provides optional WP-CLI config, FixPermissions, and workspace path metadata for Site Details (SITE-06).
type SiteDetailsExtras interface {
	GetSiteWPConfig(ctx context.Context, slug string) (site.WPConfigState, error)
	SetSiteWPConfig(ctx context.Context, slug string, desired site.WPConfigState) (site.WPConfigState, error)
	FixSitePermissions(ctx context.Context, slug string) error
	WorkspaceRoot() string
	MailpitPort(ctx context.Context) int
}

func normalizeSiteTab(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "php", "database", "mounts", "logs", "settings":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "overview"
	}
}

func (s *Server) buildSiteDetailProps(ctx context.Context, slug, tab string) (views.SiteDetailPageProps, error) {
	if s.Sites == nil {
		return views.SiteDetailPageProps{}, core.PreconditionError("site service unavailable", "", nil)
	}
	st, err := s.Sites.Get(ctx, slug)
	if err != nil {
		return views.SiteDetailPageProps{}, err
	}

	_, _, httpPort, _, _, _ := s.siteCreateDefaults(ctx)
	tone, label, shellPort, activeCount := s.stackShellMeta(ctx)

	var sv site.StatusView
	if st.Status != nil {
		sv = *st.Status
	} else {
		sv = site.ComputeStatusView(*st, true, true, s.currentStackSnapshot(ctx))
	}

	siteURL := formatSiteURL(st.Domain, httpPort)
	mailpitPort := 8025
	wsRoot := "~/WooDev"
	var wpCfg site.WPConfigState
	wpCfgOK := false
	wpCfgErr := ""

	if s.SiteExtras != nil {
		if p := s.SiteExtras.MailpitPort(ctx); p > 0 {
			mailpitPort = p
		}
		if r := s.SiteExtras.WorkspaceRoot(); r != "" {
			wsRoot = r
		}
		if st.Kind != site.KindBlank {
			if cfg, cErr := s.SiteExtras.GetSiteWPConfig(ctx, st.Slug); cErr == nil {
				wpCfg = cfg
				wpCfgOK = true
			} else {
				wpCfg.WPEnvType = st.WPEnvType
				wpCfgErr = cErr.Error()
			}
		}
	}

	adminUser := "admin"
	if st.Kind != site.KindBlank {
		if u, uErr := s.Sites.RevealSecret(ctx, st.Slug, site.SecretWPAdminUser); uErr == nil && u != "" {
			adminUser = u
		}
	}

	siteDir := filepath.Join(wsRoot, "sites", st.Slug)
	return views.SiteDetailPageProps{
		Shell: components.ShellProps{
			Title:           st.Name,
			ActiveNav:       "websites",
			CSRFToken:       CSRFTokenFromContext(ctx),
			Version:         s.Version,
			StackTone:       tone,
			StackLabel:      label,
			HTTPPort:        shellPort,
			ActiveJobs:      activeCount,
			DrawerActiveTab: "activity",
			EnableSSE:       true,
		},
		Site:        *st,
		Status:      sv,
		ActiveTab:   normalizeSiteTab(tab),
		SiteURL:     siteURL,
		AdminURL:    siteURL + "/wp-admin/",
		MailpitURL:  stack.MailpitURL(mailpitPort),
		AdminUser:   adminUser,
		SiteDir:     siteDir,
		PublicDir:   filepath.Join(siteDir, "public"),
		LogsDir:     filepath.Join(siteDir, "logs"),
		NginxCustom: filepath.Join(siteDir, "conf", "nginx", "custom.conf"),
		PHPCustom:   filepath.Join(siteDir, "conf", "php", "custom.ini"),
		WPConfig:    wpCfg,
		WPConfigOK:  wpCfgOK,
		WPConfigErr: wpCfgErr,
		Busy:        st.Lifecycle == site.LifecycleProvisioning || st.Lifecycle == site.LifecycleDeleting,
	}, nil
}

func (s *Server) handleSiteDetailPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.PathValue("slug")
	tab := r.URL.Query().Get("tab")
	props, err := s.buildSiteDetailProps(ctx, slug, tab)
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "main-content" {
		_ = views.SiteDetailContent(props).Render(ctx, w)
		return
	}
	_ = views.SiteDetailPage(props).Render(ctx, w)
}

func (s *Server) handleSiteDetailTab(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.PathValue("slug")
	tab := r.PathValue("tab")
	props, err := s.buildSiteDetailProps(ctx, slug, tab)
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.SiteDetailTabsAndPanel(props).Render(ctx, w)
}

func (s *Server) handleSiteSecretReveal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Sites == nil {
		http.Error(w, "site service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	_ = r.ParseForm()
	kind := site.SecretKind(strings.TrimSpace(r.FormValue("kind")))
	val, err := s.Sites.RevealSecret(ctx, slug, kind)
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.SiteSecretSlot(slug, string(kind), val).Render(ctx, w)
}

func (s *Server) handleSiteWPDebugSave(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.PathValue("slug")
	if s.SiteExtras == nil {
		http.Error(w, "wp-config management unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	desired := site.WPConfigState{
		WPDebug:        r.FormValue("wp_debug") == "1" || r.FormValue("wp_debug") == "on" || r.FormValue("wp_debug") == "true",
		WPDebugLog:     r.FormValue("wp_debug_log") == "1" || r.FormValue("wp_debug_log") == "on" || r.FormValue("wp_debug_log") == "true",
		WPDebugDisplay: r.FormValue("wp_debug_display") == "1" || r.FormValue("wp_debug_display") == "on" || r.FormValue("wp_debug_display") == "true",
		WPEnvType:      strings.TrimSpace(r.FormValue("wp_env_type")),
	}
	applied, err := s.SiteExtras.SetSiteWPConfig(ctx, slug, desired)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err != nil {
		w.WriteHeader(core.HTTPStatus(err))
		_ = views.SiteWPDebugCard(slug, desired, true, err.Error(), "").Render(ctx, w)
		return
	}
	w.Header().Set("HX-Trigger", `{"woodev:toast":{"tone":"ok","title":"WP Config updated","message":"Applied via wp config set."}}`)
	_ = views.SiteWPDebugCard(slug, applied, true, "", "Updated wp-config.php via WP-CLI.").Render(ctx, w)
}

func (s *Server) handleSiteFixPermissions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.PathValue("slug")
	if s.SiteExtras == nil {
		http.Error(w, "fix-permissions unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.SiteExtras.FixSitePermissions(ctx, slug); err != nil {
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = w.Write([]byte(`<div role="alert" class="px-4 py-2 text-[12px] bg-[var(--status-err-bg)] text-[var(--status-err-fg)]">` + err.Error() + `</div>`))
		return
	}
	w.Header().Set("HX-Trigger", `{"woodev:toast":{"tone":"ok","title":"Permissions repaired","message":"ADR-004 ACLs verified for ` + slug + `."}}`)
	_, _ = w.Write([]byte(`<div role="status" class="px-4 py-2 text-[12px] bg-[var(--status-ok-bg)] text-[var(--status-ok-fg)]">Permissions verified &amp; repaired (ADR-004).</div>`))
}

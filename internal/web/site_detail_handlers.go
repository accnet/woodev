package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/accnet/woodev/internal/cache"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/database"
	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/mounts"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
	woodevtls "github.com/accnet/woodev/internal/tls"
	"github.com/accnet/woodev/internal/web/components"
	"github.com/accnet/woodev/internal/web/views"
	"github.com/accnet/woodev/internal/wordpress"
)

// SiteDetailsExtras provides optional WP-CLI config, FixPermissions, Launcher, and workspace path metadata for Site Details (SITE-06/SITE-09).
type SiteDetailsExtras interface {
	GetSiteWPConfig(ctx context.Context, slug string) (site.WPConfigState, error)
	SetSiteWPConfig(ctx context.Context, slug string, desired site.WPConfigState) (site.WPConfigState, error)
	FixSitePermissions(ctx context.Context, slug string) error
	OpenSiteFolder(ctx context.Context, slug string) (displayPath string, err error)
	OpenSiteIDE(ctx context.Context, slug string) (displayPath string, err error)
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
	httpsPort := 8443
	if s.Settings != nil {
		if cfg, err := s.Settings.LoadSettings(ctx); err == nil && cfg.HTTPSPort > 0 {
			httpsPort = cfg.HTTPSPort
		}
	}
	if st.HTTPSEnabled {
		if httpsPort == 443 {
			siteURL = "https://" + st.Domain
		} else {
			siteURL = fmt.Sprintf("https://%s:%d", st.Domain, httpsPort)
		}
	}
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

	var logSources []logs.Source
	if s.Logs != nil {
		if list, lErr := s.Logs.ListSources(ctx, st.Slug); lErr == nil {
			logSources = list
		}
	}

	var installedRuntimes []runtime.Record
	phpSettings := runtime.DefaultPoolSettings()
	if s.Runtimes != nil {
		if rts, rErr := s.Runtimes.ListRuntimes(ctx); rErr == nil {
			installedRuntimes = rts
		}
		if ps, pErr := s.Runtimes.GetSitePHPSettings(ctx, st.Slug); pErr == nil {
			phpSettings = ps
		}
	}
	var xdebugInfo runtime.XdebugInfo
	if s.Xdebug != nil && normalizeSiteTab(tab) == "php" {
		if xi, xErr := s.Xdebug.GetSiteXdebugInfo(ctx, st.Slug); xErr == nil {
			xdebugInfo = xi
		}
	}

	dbInfo := database.SiteDBInfo{
		DBName:       st.DBName,
		DBUser:       st.DBUser,
		InternalHost: "mariadb",
		InternalPort: 3306,
		Stats:        database.DBStats{DBName: st.DBName, HumanSize: "0 B"},
	}
	redisStats := cache.DBStats{RedisDB: st.RedisDB, UsedMemoryText: "0B"}
	if s.Database != nil && normalizeSiteTab(tab) == "database" {
		if info, dErr := s.Database.GetSiteDBInfo(ctx, st.Slug); dErr == nil {
			dbInfo = info
		}
		if rs, rErr := s.Database.GetSiteRedisStats(ctx, st.Slug); rErr == nil {
			redisStats = rs
		}
	}

	var wpRecovery wordpress.RecoveryStatus
	if s.WPTools != nil && st.Kind != site.KindBlank && normalizeSiteTab(tab) == "overview" {
		if rs, rErr := s.WPTools.GetSiteWPRecoveryStatus(ctx, st.Slug); rErr == nil {
			wpRecovery = rs
		}
	}

	var (
		siteMounts   []mounts.SiteAttachment
		sharedMounts []mounts.Mount
		mountImpact  mounts.Impact
	)
	if s.Mounts != nil && normalizeSiteTab(tab) == "mounts" {
		if list, mErr := s.Mounts.ListSiteMounts(ctx, st.Slug); mErr == nil {
			siteMounts = list
		}
		if all, aErr := s.Mounts.ListMounts(ctx); aErr == nil {
			sharedMounts = all
		}
		mountImpact = s.Mounts.MountImpact(ctx)
	}

	var tlsStatus woodevtls.Status
	if s.TLS != nil && normalizeSiteTab(tab) == "settings" {
		if ts, tErr := s.TLS.GetTLSStatus(ctx); tErr == nil {
			tlsStatus = ts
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
		Site:              *st,
		Status:            sv,
		ActiveTab:         normalizeSiteTab(tab),
		SiteURL:           siteURL,
		AdminURL:          siteURL + "/wp-admin/",
		MailpitURL:        stack.MailpitURL(mailpitPort),
		AdminUser:         adminUser,
		SiteDir:           siteDir,
		PublicDir:         filepath.Join(siteDir, "public"),
		LogsDir:           filepath.Join(siteDir, "logs"),
		NginxCustom:       filepath.Join(siteDir, "conf", "nginx", "custom.conf"),
		PHPCustom:         filepath.Join(siteDir, "conf", "php", "custom.ini"),
		WPConfig:          wpCfg,
		WPConfigOK:        wpCfgOK,
		WPConfigErr:       wpCfgErr,
		WPRecovery:        wpRecovery,
		InstalledRuntimes: installedRuntimes,
		PHPSettings:       phpSettings,
		XdebugInfo:        xdebugInfo,
		DBInfo:            dbInfo,
		RedisStats:        redisStats,
		SiteMounts:        siteMounts,
		SharedMounts:      sharedMounts,
		MountImpact:       mountImpact,
		TLSStatus:         tlsStatus,
		HTTPSPort:         httpsPort,
		LogSources:        logSources,
		Busy:              st.Lifecycle == site.LifecycleProvisioning || st.Lifecycle == site.LifecycleDeleting,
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
	w.Header().Set("HX-Trigger", `{"woodev:toast":{"tone":"ok","title":"Permissions repaired","message":"ADR-004 ACLs verified for `+slug+`."}}`)
	_, _ = w.Write([]byte(`<div role="status" class="px-4 py-2 text-[12px] bg-[var(--status-ok-bg)] text-[var(--status-ok-fg)]">Permissions verified &amp; repaired (ADR-004).</div>`))
}

func (s *Server) handleSiteOpenTarget(target string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		slug := r.PathValue("slug")
		if s.SiteExtras == nil {
			http.Error(w, "launcher unavailable", http.StatusServiceUnavailable)
			return
		}
		var (
			displayPath string
			err         error
			label       = "Folder"
		)
		if target == "ide" {
			label = "IDE"
			displayPath, err = s.SiteExtras.OpenSiteIDE(ctx, slug)
		} else {
			displayPath, err = s.SiteExtras.OpenSiteFolder(ctx, slug)
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err != nil {
			// Graceful fallback: display the path + Copy button when launcher binary is missing (SITE-09 AC).
			escapedPath := html.EscapeString(displayPath)
			escapedErr := html.EscapeString(err.Error())
			_, _ = fmt.Fprintf(w,
				`<div role="status" class="rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-4 py-2.5 text-[12.5px] flex flex-wrap items-center justify-between gap-2">`+
					`<div><span class="font-medium text-[var(--text-primary)]">%s launcher unavailable: </span><span class="text-[var(--text-secondary)]">%s</span> <code class="font-mono text-[12px] px-1.5 py-0.5 rounded bg-[var(--bg-subtle)]">%s</code></div>`+
					`<button type="button" data-copy-text="%s" class="px-2.5 py-1 rounded text-[12px] border border-[var(--border-default)] hover:bg-[var(--bg-subtle)]">Copy Path</button>`+
					`</div>`,
				label, escapedErr, escapedPath, escapedPath,
			)
			return
		}
		trig, _ := json.Marshal(map[string]any{
			"woodev:toast": map[string]string{
				"tone":    "ok",
				"title":   "Opened " + label,
				"message": displayPath,
			},
		})
		w.Header().Set("HX-Trigger", string(trig))
		_, _ = w.Write([]byte(""))
	}
}

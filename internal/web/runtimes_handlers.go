package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/web/components"
	"github.com/accnet/woodev/internal/web/views"
)

// RuntimesService exposes multi-PHP runtime management & site PHP tuning to web handlers (RT-13).
type RuntimesService interface {
	ListRuntimes(ctx context.Context) ([]runtime.Record, error)
	RuntimeCatalog(ctx context.Context) ([]runtime.CatalogEntry, error)
	RuntimeImpact(ctx context.Context, runtimeID, action string) (runtime.Impact, error)
	InstallRuntime(ctx context.Context, phpVersion, actor string) (jobs.JobID, error)
	RemoveRuntime(ctx context.Context, runtimeID, actor string) (jobs.JobID, error)
	SetDefaultRuntime(ctx context.Context, runtimeID string) error
	GetRuntimeSettings(ctx context.Context, runtimeID string) (runtime.RuntimeSettings, error)
	UpdateRuntimeSettings(ctx context.Context, runtimeID string, settings runtime.RuntimeSettings, actor string) (jobs.JobID, error)
	SwitchSiteRuntime(ctx context.Context, slug, runtimeID, actor string) (jobs.JobID, error)
	GetSitePHPSettings(ctx context.Context, slug string) (runtime.PoolSettings, error)
	UpdateSitePHPSettings(ctx context.Context, slug string, settings runtime.PoolSettings, actor string) (jobs.JobID, error)
}

func (s *Server) buildRuntimesPageProps(ctx context.Context, selectedID, errBanner, okBanner string) views.RuntimesPageProps {
	tone, label, shellPort, activeCount := s.stackShellMeta(ctx)
	props := views.RuntimesPageProps{
		Shell: components.ShellProps{
			Title:           "PHP Runtimes",
			ActiveNav:       "runtimes",
			CSRFToken:       CSRFTokenFromContext(ctx),
			Version:         s.Version,
			StackTone:       tone,
			StackLabel:      label,
			HTTPPort:        shellPort,
			ActiveJobs:      activeCount,
			DrawerActiveTab: "activity",
			EnableSSE:       true,
		},
		Catalog:        runtime.SupportedCatalog(),
		ToggleableExts: runtime.ToggleableExtensions,
		ErrorBanner:    errBanner,
		SuccessBanner:  okBanner,
	}
	if s.Runtimes == nil {
		return props
	}
	if list, err := s.Runtimes.ListRuntimes(ctx); err == nil {
		props.Installed = list
	}
	if cat, err := s.Runtimes.RuntimeCatalog(ctx); err == nil {
		props.Catalog = cat
	}
	if selectedID == "" && len(props.Installed) > 0 {
		selectedID = props.Installed[0].ID
		for _, r := range props.Installed {
			if r.IsDefault {
				selectedID = r.ID
				break
			}
		}
	}
	if selectedID != "" {
		props.SelectedRuntimeID = selectedID
		if cfg, err := s.Runtimes.GetRuntimeSettings(ctx, selectedID); err == nil {
			props.SelectedSettings = cfg
		}
		if imp, err := s.Runtimes.RuntimeImpact(ctx, selectedID, "update_settings"); err == nil {
			props.SelectedImpact = imp
		}
	}
	return props
}

func (s *Server) handleRuntimesPage(w http.ResponseWriter, r *http.Request) {
	selected := strings.TrimSpace(r.URL.Query().Get("runtime"))
	props := s.buildRuntimesPageProps(r.Context(), selected, "", "")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "main-content" {
		_ = views.RuntimesContent(props).Render(r.Context(), w)
		return
	}
	_ = views.RuntimesPage(props).Render(r.Context(), w)
}

func (s *Server) handleRuntimeInstall(w http.ResponseWriter, r *http.Request) {
	if s.Runtimes == nil {
		http.Error(w, "runtime service unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	phpVer := strings.TrimSpace(r.FormValue("php_version"))
	jobID, err := s.Runtimes.InstallRuntime(r.Context(), phpVer, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

func (s *Server) handleRuntimeSetDefault(w http.ResponseWriter, r *http.Request) {
	if s.Runtimes == nil {
		http.Error(w, "runtime service unavailable", http.StatusServiceUnavailable)
		return
	}
	rtID := r.PathValue("id")
	if err := s.Runtimes.SetDefaultRuntime(r.Context(), rtID); err != nil {
		props := s.buildRuntimesPageProps(r.Context(), rtID, err.Error(), "")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = views.RuntimesContent(props).Render(r.Context(), w)
		return
	}
	props := s.buildRuntimesPageProps(r.Context(), rtID, "", fmt.Sprintf("Set %s as the default PHP runtime for new websites.", rtID))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.RuntimesContent(props).Render(r.Context(), w)
}

func (s *Server) handleRuntimeRemoveDialog(w http.ResponseWriter, r *http.Request) {
	if s.Runtimes == nil {
		http.Error(w, "runtime service unavailable", http.StatusServiceUnavailable)
		return
	}
	imp, err := s.Runtimes.RuntimeImpact(r.Context(), r.PathValue("id"), "remove")
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.RuntimeRemoveDialog(imp).Render(r.Context(), w)
}

func (s *Server) handleRuntimeRemove(w http.ResponseWriter, r *http.Request) {
	if s.Runtimes == nil {
		http.Error(w, "runtime service unavailable", http.StatusServiceUnavailable)
		return
	}
	jobID, err := s.Runtimes.RemoveRuntime(r.Context(), r.PathValue("id"), "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

func (s *Server) handleRuntimeSettingsPanel(w http.ResponseWriter, r *http.Request) {
	if s.Runtimes == nil {
		http.Error(w, "runtime service unavailable", http.StatusServiceUnavailable)
		return
	}
	rtID := r.PathValue("id")
	cfg, err := s.Runtimes.GetRuntimeSettings(r.Context(), rtID)
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	imp, _ := s.Runtimes.RuntimeImpact(r.Context(), rtID, "update_settings")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.RuntimeSettingsCard(rtID, cfg, imp, runtime.ToggleableExtensions, "", "").Render(r.Context(), w)
}

func (s *Server) handleRuntimeSettingsSave(w http.ResponseWriter, r *http.Request) {
	if s.Runtimes == nil {
		http.Error(w, "runtime service unavailable", http.StatusServiceUnavailable)
		return
	}
	rtID := r.PathValue("id")
	_ = r.ParseForm()

	memMB, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("opcache_memory_mb")))
	reval, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("opcache_revalidate_freq")))
	maxCh, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("default_max_children")))
	enabledExts := r.Form["enabled_extensions"]
	var disabledExts []string
	for _, ext := range runtime.ToggleableExtensions {
		if !slices.Contains(enabledExts, ext) {
			disabledExts = append(disabledExts, ext)
		}
	}

	next := runtime.RuntimeSettings{
		OPcacheEnabled:        r.FormValue("opcache_enabled") == "1",
		OPcacheMemoryMB:       memMB,
		OPcacheRevalidateFreq: reval,
		DefaultPM:             strings.TrimSpace(r.FormValue("default_pm")),
		DefaultMaxChildren:    maxCh,
		DefaultIdleTimeout:    strings.TrimSpace(r.FormValue("default_idle_timeout")),
		DisabledExtensions:    disabledExts,
	}
	imp, _ := s.Runtimes.RuntimeImpact(r.Context(), rtID, "update_settings")
	jobID, err := s.Runtimes.UpdateRuntimeSettings(r.Context(), rtID, next, "web")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err != nil {
		w.WriteHeader(core.HTTPStatus(err))
		_ = views.RuntimeSettingsCard(rtID, next, imp, runtime.ToggleableExtensions, err.Error(), "").Render(r.Context(), w)
		return
	}
	msg := fmt.Sprintf("Queued reload job (%s) for %s.", jobID, rtID)
	_ = views.RuntimeSettingsCard(rtID, next, imp, runtime.ToggleableExtensions, "", msg).Render(r.Context(), w)
}

func (s *Server) handleSitePHPSwitch(w http.ResponseWriter, r *http.Request) {
	if s.Runtimes == nil {
		http.Error(w, "runtime service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	_ = r.ParseForm()
	targetRT := strings.TrimSpace(r.FormValue("runtime_id"))
	jobID, err := s.Runtimes.SwitchSiteRuntime(r.Context(), slug, targetRT, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

func (s *Server) handleSitePHPSettingsSave(w http.ResponseWriter, r *http.Request) {
	if s.Runtimes == nil {
		http.Error(w, "runtime service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	_ = r.ParseForm()
	maxExec, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("max_execution_time")))
	maxCh, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("max_children")))

	next := runtime.PoolSettings{
		MemoryLimit:       strings.TrimSpace(r.FormValue("memory_limit")),
		UploadMaxFilesize: strings.TrimSpace(r.FormValue("upload_max_filesize")),
		PostMaxSize:       strings.TrimSpace(r.FormValue("post_max_size")),
		MaxExecutionTime:  maxExec,
		PM:                strings.TrimSpace(r.FormValue("pm")),
		MaxChildren:       maxCh,
		IdleTimeout:       strings.TrimSpace(r.FormValue("idle_timeout")),
		SlowlogEnabled:    r.FormValue("slowlog_enabled") == "1",
		SlowlogTimeout:    strings.TrimSpace(r.FormValue("slowlog_timeout")),
	}
	jobID, err := s.Runtimes.UpdateSitePHPSettings(r.Context(), slug, next, "web")
	props, pErr := s.buildSiteDetailProps(r.Context(), slug, "php")
	if pErr != nil {
		http.Error(w, pErr.Error(), core.HTTPStatus(pErr))
		return
	}
	props.PHPSettings = next
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err != nil {
		props.PHPSettingsErr = err.Error()
		w.WriteHeader(core.HTTPStatus(err))
		_ = views.SiteDetailTabsAndPanel(props).Render(r.Context(), w)
		return
	}
	props.PHPSettingsSaved = fmt.Sprintf("Saved site-level PHP settings (job %s).", jobID)
	_ = views.SiteDetailTabsAndPanel(props).Render(r.Context(), w)
}

func (s *Server) renderJobProgressFragment(w http.ResponseWriter, r *http.Request, jobID jobs.JobID) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if s.Jobs != nil {
		if j, err := s.Jobs.Get(r.Context(), jobID); err == nil {
			_ = components.JobProgress(jobToProgressProps(j)).Render(r.Context(), w)
			return
		}
	}
	_, _ = fmt.Fprintf(w, `<div role="status" class="rounded-md border border-[var(--status-ok-fg)]/30 bg-[var(--status-ok-bg)] text-[var(--status-ok-fg)] px-4 py-2.5 text-[13px]">Job queued (%s).</div>`, jobID)
}

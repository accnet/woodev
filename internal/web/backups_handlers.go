package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web/components"
	"github.com/accnet/woodev/internal/web/views"
)

// BackupsService exposes backup/restore/verify/retention operations to the /backups UI (BKP-05).
type BackupsService interface {
	ListBackups(ctx context.Context, siteSlug string) ([]backup.Record, error)
	GetBackup(ctx context.Context, id string) (*backup.Record, error)
	BackupStorageStats(ctx context.Context) (backup.StorageStats, error)
	CreateSiteBackup(ctx context.Context, slug string, kind backup.Kind, actor string) (jobs.JobID, error)
	VerifyBackup(ctx context.Context, id string) (*backup.VerifyResult, error)
	RestoreBackup(ctx context.Context, req backup.RestoreRequest, actor string) (jobs.JobID, error)
	DeleteBackup(ctx context.Context, id string) error
}

func (s *Server) buildBackupsPageProps(ctx context.Context, filterSite string) views.BackupsPageProps {
	tone, label, shellPort, activeCount := s.stackShellMeta(ctx)
	var (
		backups []backup.Record
		stats   backup.StorageStats
		sites   []site.Site
	)
	if s.Backups != nil {
		if list, err := s.Backups.ListBackups(ctx, filterSite); err == nil {
			backups = list
		}
		if st, err := s.Backups.BackupStorageStats(ctx); err == nil {
			stats = st
		}
	}
	if s.Sites != nil {
		if list, err := s.Sites.List(ctx, site.ListFilter{}); err == nil {
			sites = list
		}
	}
	return views.BackupsPageProps{
		Shell: components.ShellProps{
			Title:           "Backups",
			ActiveNav:       "backups",
			CSRFToken:       CSRFTokenFromContext(ctx),
			Version:         s.Version,
			StackTone:       tone,
			StackLabel:      label,
			HTTPPort:        shellPort,
			ActiveJobs:      activeCount,
			DrawerActiveTab: "activity",
			EnableSSE:       true,
		},
		Backups:    backups,
		Stats:      stats,
		Sites:      sites,
		FilterSite: filterSite,
	}
}

func (s *Server) handleBackupsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	filterSite := strings.TrimSpace(r.URL.Query().Get("site"))
	props := s.buildBackupsPageProps(ctx, filterSite)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "backups-table-region" {
		_ = views.BackupsTableRegion(props.Backups, props.FilterSite).Render(ctx, w)
		return
	}
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "main-content" {
		_ = views.BackupsContent(props).Render(ctx, w)
		return
	}
	_ = views.BackupsPage(props).Render(ctx, w)
}

func (s *Server) handleBackupCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Backups == nil {
		http.Error(w, "backups service unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	slug := strings.TrimSpace(r.FormValue("slug"))
	kind := backup.Kind(strings.TrimSpace(r.FormValue("kind")))
	if kind == "" {
		kind = backup.KindFull
	}
	jobID, err := s.Backups.CreateSiteBackup(ctx, slug, kind, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/35 bg-[var(--status-err-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-err-fg)]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

func (s *Server) handleBackupVerify(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Backups == nil {
		http.Error(w, "backups service unavailable", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	vr, err := s.Backups.VerifyBackup(ctx, id)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err != nil {
		trig, _ := json.Marshal(map[string]any{
			"woodev:toast": map[string]string{
				"tone":    "err",
				"title":   "Backup verification failed",
				"message": err.Error(),
			},
		})
		w.Header().Set("HX-Trigger", string(trig))
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" data-backup-verify-result="err" class="rounded-md border border-[var(--status-err-fg)]/35 bg-[var(--status-err-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-err-fg)]">Verification failed for %s: %s</div>`, id, err.Error())
		return
	}
	trig, _ := json.Marshal(map[string]any{
		"woodev:toast": map[string]string{
			"tone":    "ok",
			"title":   "Backup verified",
			"message": fmt.Sprintf("%s checksums OK (%d files checked).", vr.Manifest.BackupID, vr.FilesChecked),
		},
	})
	w.Header().Set("HX-Trigger", string(trig))
	_, _ = fmt.Fprintf(w, `<div role="status" data-backup-verify-result="ok" class="rounded-md border border-[var(--status-ok-fg)]/30 bg-[var(--status-ok-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-ok-fg)]">Backup <code class="font-mono">%s</code> verified OK (%s, %d file entries checked).</div>`, vr.Manifest.BackupID, vr.ArchiveSHA256[:23]+"…", vr.FilesChecked)
}

func (s *Server) handleBackupRestoreDialog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Backups == nil {
		http.Error(w, "backups service unavailable", http.StatusServiceUnavailable)
		return
	}
	rec, err := s.Backups.GetBackup(ctx, r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	var sites []site.Site
	if s.Sites != nil {
		if list, err := s.Sites.List(ctx, site.ListFilter{}); err == nil {
			sites = list
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.BackupRestoreModal(*rec, sites).Render(ctx, w)
}

func (s *Server) handleBackupRestoreSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Backups == nil {
		http.Error(w, "backups service unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	id := r.PathValue("id")
	mode := strings.TrimSpace(r.FormValue("restore_mode"))
	req := backup.RestoreRequest{
		BackupID:     id,
		TargetSlug:   strings.TrimSpace(r.FormValue("target_slug")),
		ConfirmSlug:  strings.TrimSpace(r.FormValue("confirm_slug")),
		CreateNewSite: mode == "new",
		NewSiteName:  strings.TrimSpace(r.FormValue("new_site_name")),
		NewSiteSlug:  strings.TrimSpace(r.FormValue("new_site_slug")),
		DomainSuffix: strings.TrimSpace(r.FormValue("domain_suffix")),
	}
	jobID, err := s.Backups.RestoreBackup(ctx, req, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/35 bg-[var(--status-err-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-err-fg)]">%s</div>`, err.Error())
		return
	}
	w.Header().Set("HX-Retarget", "#backups-active-job")
	w.Header().Set("HX-Reswap", "innerHTML")
	s.renderJobProgressFragment(w, r, jobID)
}

func (s *Server) handleBackupDeleteDialog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Backups == nil {
		http.Error(w, "backups service unavailable", http.StatusServiceUnavailable)
		return
	}
	rec, err := s.Backups.GetBackup(ctx, r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.BackupDeleteModal(*rec).Render(ctx, w)
}

func (s *Server) handleBackupDeleteSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Backups == nil {
		http.Error(w, "backups service unavailable", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	if err := s.Backups.DeleteBackup(ctx, id); err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	trig, _ := json.Marshal(map[string]any{
		"woodev:toast": map[string]string{
			"tone":    "ok",
			"title":   "Backup deleted",
			"message": "Verified WooDev archive removed.",
		},
	})
	w.Header().Set("HX-Trigger", string(trig))
	w.Header().Set("HX-Redirect", "/backups")
	w.WriteHeader(http.StatusOK)
}

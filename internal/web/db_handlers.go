package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/database"
	"github.com/accnet/woodev/internal/jobs"
)

// DatabaseService exposes per-site MariaDB export/import/reset/info operations to web handlers (DB-10..DB-14).
type DatabaseService interface {
	ExportSiteDB(ctx context.Context, slug, actor string) (jobs.JobID, error)
	StreamSiteDBExport(ctx context.Context, slug string, dst io.Writer) (string, error)
	ListSiteDBExports(ctx context.Context, slug string) ([]database.ExportFileEntry, error)
}

// handleSiteDBExportDownload streams a live gzip SQL dump directly to the browser (DB-10).
func (s *Server) handleSiteDBExportDownload(w http.ResponseWriter, r *http.Request) {
	if s.Database == nil {
		http.Error(w, "database service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	fileName := fmt.Sprintf("%s-db-%s.sql.gz", slug, time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fileName))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := s.Database.StreamSiteDBExport(r.Context(), slug, w); err != nil {
		// Headers may already be sent once streaming begins; log cleanly if cancelled/failed mid-stream.
		s.logger.Warn("streaming DB export ended with error", "site", slug, "err", err)
	}
}

// handleSiteDBExportToBackup starts a durable `db.export` job saving `.sql.gz` into `backups/<slug>/sql/` (DB-10).
func (s *Server) handleSiteDBExportToBackup(w http.ResponseWriter, r *http.Request) {
	if s.Database == nil {
		http.Error(w, "database service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	jobID, err := s.Database.ExportSiteDB(r.Context(), slug, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

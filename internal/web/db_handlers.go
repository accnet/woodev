package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/cache"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/database"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
)

// DatabaseService exposes per-site MariaDB export/import/reset/info/Adminer operations to web handlers (DB-10..DB-14).
type DatabaseService interface {
	ExportSiteDB(ctx context.Context, slug, actor string) (jobs.JobID, error)
	StreamSiteDBExport(ctx context.Context, slug string, dst io.Writer) (string, error)
	ListSiteDBExports(ctx context.Context, slug string) ([]database.ExportFileEntry, error)
	ImportSiteDB(ctx context.Context, slug, srcPath, oldDomain string, cleanupSrc bool, actor string) (jobs.JobID, error)
	GetSiteDBInfo(ctx context.Context, slug string) (database.SiteDBInfo, error)
	ResetSiteDB(ctx context.Context, slug, confirmSlug, actor string) (jobs.JobID, error)
	SetPublishMariaDBPort(ctx context.Context, port int, actor string) (jobs.JobID, error)
	OpenAdminerForSite(ctx context.Context, slug string) (string, error)
	StopAdminer(ctx context.Context) error
	EnableSiteRedis(ctx context.Context, slug, actor string) (jobs.JobID, error)
	DisableSiteRedis(ctx context.Context, slug, actor string) (jobs.JobID, error)
	FlushSiteRedis(ctx context.Context, slug string) error
	GetSiteRedisStats(ctx context.Context, slug string) (cache.DBStats, error)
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

// handleSiteDBImport handles uploading a .sql/.sql.gz file or selecting an existing backup dump for safe import (DB-11).
func (s *Server) handleSiteDBImport(w http.ResponseWriter, r *http.Request) {
	if s.Database == nil {
		http.Error(w, "database service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	r.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		_ = r.ParseForm()
	}

	oldDomain := strings.TrimSpace(r.FormValue("old_domain"))
	existingFile := strings.TrimSpace(r.FormValue("existing_file"))

	var srcPath string
	cleanupSrc := false

	if existingFile != "" {
		if strings.ContainsAny(existingFile, `/\`) || strings.Contains(existingFile, "..") {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = fmt.Fprint(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">Invalid backup filename.</div>`)
			return
		}
		wsRoot := ""
		if s.SiteExtras != nil {
			wsRoot = s.SiteExtras.WorkspaceRoot()
		}
		joined, err := fsutil.SafeJoin(filepath.Join(wsRoot, "backups"), filepath.Join(slug, "sql", existingFile))
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
			return
		}
		srcPath = joined
	} else {
		f, hdr, err := r.FormFile("sql_file")
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = fmt.Fprint(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">Select a .sql or .sql.gz file to import.</div>`)
			return
		}
		defer func() { _ = f.Close() }()
		nameLower := strings.ToLower(hdr.Filename)
		if !strings.HasSuffix(nameLower, ".sql") && !strings.HasSuffix(nameLower, ".sql.gz") {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = fmt.Fprint(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">Only .sql and .sql.gz files are supported.</div>`)
			return
		}
		tmpFile, err := os.CreateTemp("", "woodev-sql-upload-*")
		if err != nil {
			http.Error(w, "cannot stage upload", http.StatusInternalServerError)
			return
		}
		if _, err := io.Copy(tmpFile, f); err != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpFile.Name())
			http.Error(w, "failed reading uploaded SQL file", http.StatusInternalServerError)
			return
		}
		_ = tmpFile.Close()
		srcPath = tmpFile.Name()
		cleanupSrc = true
	}

	jobID, err := s.Database.ImportSiteDB(r.Context(), slug, srcPath, oldDomain, cleanupSrc, "web")
	if err != nil {
		if cleanupSrc {
			_ = os.Remove(srcPath)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

// handleSiteDBReset resets a site's MariaDB database after verifying typed slug confirmation (DB-12).
func (s *Server) handleSiteDBReset(w http.ResponseWriter, r *http.Request) {
	if s.Database == nil {
		http.Error(w, "database service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	_ = r.ParseForm()
	confirm := strings.TrimSpace(r.FormValue("confirm_slug"))
	jobID, err := s.Database.ResetSiteDB(r.Context(), slug, confirm, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

// handleMariaDBPublishToggle enables or disables 127.0.0.1:<port> publishing on the shared MariaDB container (DB-12).
func (s *Server) handleMariaDBPublishToggle(w http.ResponseWriter, r *http.Request) {
	if s.Database == nil {
		http.Error(w, "database service unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	port := 0
	if r.FormValue("enable") == "1" {
		port, _ = strconv.Atoi(strings.TrimSpace(r.FormValue("port")))
		if port == 0 {
			port = 13306
		}
	}
	jobID, err := s.Database.SetPublishMariaDBPort(r.Context(), port, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

// handleSiteOpenAdminer starts on-demand Adminer bound to 127.0.0.1 and returns a prefilled link (no password in URL) (DB-13).
func (s *Server) handleSiteOpenAdminer(w http.ResponseWriter, r *http.Request) {
	if s.Database == nil {
		http.Error(w, "database service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	adminerURL, err := s.Database.OpenAdminerForSite(r.Context(), slug)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err != nil {
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	_, _ = fmt.Fprintf(w, `<div role="status" data-adminer-ready="true" class="rounded-md border border-[var(--status-ok-fg)]/30 bg-[var(--status-ok-bg)] text-[var(--status-ok-fg)] px-4 py-3 text-[13px] flex flex-wrap items-center justify-between gap-3">
		<div>
			<div class="font-medium">Adminer is running on localhost (auto-stops after 30m idle)</div>
			<div class="text-[12px] opacity-90">Server, username, and DB are prefilled. Reveal &amp; paste the DB password from Credentials above.</div>
		</div>
		<div class="flex items-center gap-2">
			<a href="%s" target="_blank" rel="noopener noreferrer" data-adminer-url="%s" class="h-8 px-3 inline-flex items-center rounded-md bg-[var(--accent)] text-white text-[12.5px] font-medium hover:bg-[var(--accent-hover)]">Open Adminer ↗</a>
			<button type="button" hx-post="/stack/adminer/stop" hx-target="#site-db-adminer-status" hx-swap="innerHTML" class="h-8 px-2.5 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] text-[var(--text-primary)] text-[12px] font-medium hover:bg-[var(--bg-subtle)]">Stop Adminer</button>
		</div>
	</div>`, adminerURL, adminerURL)
}

// handleStopAdminer stops the on-demand Adminer container cleanly (DB-13).
func (s *Server) handleStopAdminer(w http.ResponseWriter, r *http.Request) {
	if s.Database == nil {
		http.Error(w, "database service unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.Database.StopAdminer(r.Context()); err != nil {
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	_, _ = fmt.Fprint(w, `<div role="status" class="rounded-md border border-[var(--border-default)] bg-[var(--bg-subtle)] text-[var(--text-secondary)] px-4 py-2.5 text-[12.5px]">Adminer stopped cleanly.</div>`)
}

// handleSiteRedisToggle enables or disables per-site WordPress Redis Object Cache (RDS-02).
func (s *Server) handleSiteRedisToggle(w http.ResponseWriter, r *http.Request) {
	if s.Database == nil {
		http.Error(w, "cache service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	_ = r.ParseForm()
	enable := r.FormValue("enable") == "1"
	var (
		jobID jobs.JobID
		err   error
	)
	if enable {
		jobID, err = s.Database.EnableSiteRedis(r.Context(), slug, "web")
	} else {
		jobID, err = s.Database.DisableSiteRedis(r.Context(), slug, "web")
	}
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

// handleSiteRedisFlush executes FLUSHDB strictly on the site's isolated logical Valkey DB (RDS-02 / RDS-03).
func (s *Server) handleSiteRedisFlush(w http.ResponseWriter, r *http.Request) {
	if s.Database == nil {
		http.Error(w, "cache service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.Database.FlushSiteRedis(r.Context(), slug); err != nil {
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/30 bg-[var(--status-err-bg)] text-[var(--status-err-fg)] px-4 py-2.5 text-[13px]">%s</div>`, err.Error())
		return
	}
	_, _ = fmt.Fprintf(w, `<div role="status" class="rounded-md border border-[var(--status-ok-fg)]/30 bg-[var(--status-ok-bg)] text-[var(--status-ok-fg)] px-4 py-2.5 text-[12.5px]">Cleared Redis Object Cache for %s (isolated FLUSHDB; other sites untouched).</div>`, slug)
}

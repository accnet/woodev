package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/platform"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/site"
)

// Backend defines the application-service interface served by /api/v1 (keeps internal/api decoupled from store/docker).
type Backend interface {
	VersionInfo() VersionResponse
	Status(ctx context.Context) (StatusResponse, error)
	Doctor(ctx context.Context) platform.PreflightReport
	Services(ctx context.Context) ServicesResponse
	InitAPI(ctx context.Context, req InitRequest, actor string) (jobs.JobID, error)
	StartStack(ctx context.Context, actor string) (jobs.JobID, error)
	StopStack(ctx context.Context, actor string) (jobs.JobID, error)
	RestartStack(ctx context.Context, actor string) (jobs.JobID, error)
	StartService(ctx context.Context, service, actor string) (jobs.JobID, error)
	StopService(ctx context.Context, service, actor string) (jobs.JobID, error)
	RestartService(ctx context.Context, service, actor string) (jobs.JobID, error)
	ListJobs(ctx context.Context, limit int) ([]jobs.Job, error)
	GetJob(ctx context.Context, id jobs.JobID) (*jobs.Job, error)
	CancelJob(id jobs.JobID) error
	ListSites(ctx context.Context, filter site.ListFilter) ([]site.Site, error)
	GetSite(ctx context.Context, slug string) (*site.Site, error)
	CreateSite(ctx context.Context, req site.CreateRequest, actor string) (jobs.JobID, string, error)
	CloneSite(ctx context.Context, req site.CloneRequest, actor string) (jobs.JobID, string, error)
	EditSite(ctx context.Context, slug string, req site.EditRequest, actor string) (jobs.JobID, error)
	EnableSite(ctx context.Context, slug, actor string) (jobs.JobID, error)
	DisableSite(ctx context.Context, slug, actor string) (jobs.JobID, error)
	DeleteSite(ctx context.Context, slug string, exportDB bool, actor string) (jobs.JobID, error)
	RevealSiteSecret(ctx context.Context, slug string, kind site.SecretKind) (string, error)
	GetSiteWPConfig(ctx context.Context, slug string) (site.WPConfigState, error)
	SetSiteWPConfig(ctx context.Context, slug string, desired site.WPConfigState) (site.WPConfigState, error)
	ListLogSources(ctx context.Context, siteSlug string) ([]logs.Source, error)
	StreamLogs(ctx context.Context, sourceID string, filter logs.Filter, onEntry func(logs.LogEntry) error) error
	ListRuntimes(ctx context.Context) ([]runtime.Record, error)
	RuntimeCatalog(ctx context.Context) ([]runtime.CatalogEntry, error)
	RuntimeImpact(ctx context.Context, runtimeID, action string) (runtime.Impact, error)
	InstallRuntime(ctx context.Context, phpVersion, actor string) (jobs.JobID, error)
	RemoveRuntime(ctx context.Context, runtimeID, actor string) (jobs.JobID, error)
	SetDefaultRuntime(ctx context.Context, runtimeID string) error
	SwitchSiteRuntime(ctx context.Context, slug, runtimeID, actor string) (jobs.JobID, error)
	GetRuntimeSettings(ctx context.Context, runtimeID string) (runtime.RuntimeSettings, error)
	UpdateRuntimeSettings(ctx context.Context, runtimeID string, settings runtime.RuntimeSettings, actor string) (jobs.JobID, error)
	GetSitePHPSettings(ctx context.Context, slug string) (runtime.PoolSettings, error)
	UpdateSitePHPSettings(ctx context.Context, slug string, settings runtime.PoolSettings, actor string) (jobs.JobID, error)
	ListBackups(ctx context.Context, siteSlug string) ([]backup.Record, error)
	BackupStorageStats(ctx context.Context) (backup.StorageStats, error)
	CreateSiteBackup(ctx context.Context, slug string, kind backup.Kind, actor string) (jobs.JobID, error)
	VerifyBackup(ctx context.Context, id string) (*backup.VerifyResult, error)
	RestoreBackup(ctx context.Context, req backup.RestoreRequest, actor string) (jobs.JobID, error)
	DeleteBackup(ctx context.Context, id string) error
}

// Server serves JSON /api/v1 over a local Unix domain socket with 0600 permissions (ADR-006).
type Server struct {
	SocketPath string
	Backend    Backend
	Mux        *http.ServeMux
	HTTP       *http.Server
	logger     *slog.Logger
}

// NewServer constructs an API server bound to socketPath.
func NewServer(socketPath string, backend Backend, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	mux := http.NewServeMux()
	s := &Server{
		SocketPath: socketPath,
		Backend:    backend,
		Mux:        mux,
		logger:     logger,
	}

	mux.HandleFunc("GET /api/v1/version", s.handleVersion)
	mux.HandleFunc("GET /api/v1/status", s.handleStatus)
	mux.HandleFunc("GET /api/v1/doctor", s.handleDoctor)
	mux.HandleFunc("POST /api/v1/init", s.handleInit)
	mux.HandleFunc("GET /api/v1/services", s.handleServices)
	mux.HandleFunc("POST /api/v1/stack/{action}", s.handleStackAction)
	mux.HandleFunc("POST /api/v1/services/{name}/{action}", s.handleServiceAction)
	mux.HandleFunc("GET /api/v1/jobs", s.handleListJobs)
	mux.HandleFunc("GET /api/v1/jobs/{id}", s.handleGetJob)
	mux.HandleFunc("POST /api/v1/jobs/{id}/cancel", s.handleCancelJob)
	mux.HandleFunc("GET /api/v1/sites", s.handleListSites)
	mux.HandleFunc("POST /api/v1/sites", s.handleCreateSite)
	mux.HandleFunc("GET /api/v1/sites/{slug}", s.handleGetSite)
	mux.HandleFunc("PATCH /api/v1/sites/{slug}", s.handleEditSite)
	mux.HandleFunc("POST /api/v1/sites/{slug}/clone", s.handleCloneSite)
	mux.HandleFunc("DELETE /api/v1/sites/{slug}", s.handleDeleteSite)
	mux.HandleFunc("POST /api/v1/sites/{slug}/enable", s.handleEnableSite)
	mux.HandleFunc("POST /api/v1/sites/{slug}/disable", s.handleDisableSite)
	mux.HandleFunc("POST /api/v1/sites/{slug}/secrets/reveal", s.handleRevealSiteSecret)
	mux.HandleFunc("GET /api/v1/sites/{slug}/wp-config", s.handleGetSiteWPConfig)
	mux.HandleFunc("PATCH /api/v1/sites/{slug}/wp-config", s.handleSetSiteWPConfig)
	mux.HandleFunc("PATCH /api/v1/sites/{slug}/runtime", s.handleSwitchSiteRuntime)
	mux.HandleFunc("GET /api/v1/sites/{slug}/php-settings", s.handleGetSitePHPSettings)
	mux.HandleFunc("PATCH /api/v1/sites/{slug}/php-settings", s.handleUpdateSitePHPSettings)
	mux.HandleFunc("GET /api/v1/logs/sources", s.handleListLogSources)
	mux.HandleFunc("GET /api/v1/logs/stream", s.handleStreamLogs)
	mux.HandleFunc("GET /api/v1/runtimes", s.handleListRuntimes)
	mux.HandleFunc("POST /api/v1/runtimes", s.handleInstallRuntime)
	mux.HandleFunc("GET /api/v1/runtimes/{id}/impact", s.handleRuntimeImpact)
	mux.HandleFunc("GET /api/v1/runtimes/{id}/settings", s.handleGetRuntimeSettings)
	mux.HandleFunc("PATCH /api/v1/runtimes/{id}/settings", s.handleUpdateRuntimeSettings)
	mux.HandleFunc("DELETE /api/v1/runtimes/{id}", s.handleRemoveRuntime)
	mux.HandleFunc("POST /api/v1/runtimes/{id}/default", s.handleSetDefaultRuntime)
	mux.HandleFunc("GET /api/v1/backups", s.handleListBackups)
	mux.HandleFunc("POST /api/v1/backups", s.handleCreateBackup)
	mux.HandleFunc("POST /api/v1/backups/{id}/verify", s.handleVerifyBackup)
	mux.HandleFunc("POST /api/v1/backups/{id}/restore", s.handleRestoreBackup)
	mux.HandleFunc("DELETE /api/v1/backups/{id}", s.handleDeleteBackup)

	s.HTTP = &http.Server{
		Handler:           s.withHeaders(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return s
}

func (s *Server) withHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := s.Backend.VersionInfo()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(HeaderDaemonVer, v.Version)
		w.Header().Set(HeaderAPIVersion, APIVersion)

		if cliAPI := strings.TrimSpace(r.Header.Get(HeaderAPIVersion)); cliAPI != "" && cliAPI != APIVersion {
			WriteError(w, core.PreconditionError(
				fmt.Sprintf("incompatible CLI API version %q (daemon supports %q)", cliAPI, APIVersion),
				"Upgrade CLI or restart the WooDev daemon so both run the same version.",
				nil,
			))
			return
		}
		if cliVer := strings.TrimSpace(r.Header.Get(HeaderCLIVersion)); cliVer != "" && cliVer != v.Version {
			s.logger.Warn("CLI and daemon versions differ",
				slog.String("cli_version", cliVer),
				slog.String("daemon_version", v.Version),
			)
		}
		next.ServeHTTP(w, r)
	})
}

// ListenAndServe creates the Unix socket with mode 0600 and serves until ctx is cancelled.
// Caller must already hold the daemon flock lock before calling ListenAndServe so removing a stale socket is safe.
func (s *Server) ListenAndServe(ctx context.Context) error {
	dir := filepath.Dir(s.SocketPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return core.ExternalError("fs", fmt.Sprintf("cannot create socket directory %s", dir), "Check directory permissions.", err)
	}
	if err := os.Remove(s.SocketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return core.ExternalError("fs", fmt.Sprintf("cannot remove stale socket %s", s.SocketPath), "Ensure no other WooDev process owns the socket.", err)
	}

	ln, err := net.Listen("unix", s.SocketPath)
	if err != nil {
		return core.ExternalError("unix", fmt.Sprintf("cannot listen on %s", s.SocketPath), "Verify socket path length and permissions.", err)
	}
	if err := os.Chmod(s.SocketPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(s.SocketPath)
		return core.ExternalError("fs", "cannot set 0600 permissions on unix socket", "Check filesystem permissions.", err)
	}

	defer func() {
		_ = os.Remove(s.SocketPath)
	}()

	errCh := make(chan error, 1)
	go func() {
		if err := s.HTTP.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return s.HTTP.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Backend.VersionInfo())
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.Backend.Status(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleDoctor(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Backend.Doctor(r.Context()))
}

func (s *Server) handleInit(w http.ResponseWriter, r *http.Request) {
	var req InitRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	id, err := s.Backend.InitAPI(r.Context(), req, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleServices(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Backend.Services(r.Context()))
}

func (s *Server) handleStackAction(w http.ResponseWriter, r *http.Request) {
	var (
		id  jobs.JobID
		err error
	)
	switch r.PathValue("action") {
	case "start":
		id, err = s.Backend.StartStack(r.Context(), "cli")
	case "stop":
		id, err = s.Backend.StopStack(r.Context(), "cli")
	case "restart":
		id, err = s.Backend.RestartStack(r.Context(), "cli")
	default:
		WriteError(w, core.ValidationError("action", "unsupported stack action", "Use start, stop, or restart.", nil))
		return
	}
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleServiceAction(w http.ResponseWriter, r *http.Request) {
	svc := r.PathValue("name")
	var (
		id  jobs.JobID
		err error
	)
	switch r.PathValue("action") {
	case "start":
		id, err = s.Backend.StartService(r.Context(), svc, "cli")
	case "stop":
		id, err = s.Backend.StopService(r.Context(), svc, "cli")
	case "restart":
		id, err = s.Backend.RestartService(r.Context(), svc, "cli")
	default:
		WriteError(w, core.ValidationError("action", "unsupported service action", "Use start, stop, or restart.", nil))
		return
	}
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	list, err := s.Backend.ListJobs(r.Context(), limit)
	if err != nil {
		WriteError(w, err)
		return
	}
	if list == nil {
		list = []jobs.Job{}
	}
	writeJSON(w, http.StatusOK, JobsResponse{Jobs: list})
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	id := jobs.JobID(r.PathValue("id"))
	j, err := s.Backend.GetJob(r.Context(), id)
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	id := jobs.JobID(r.PathValue("id"))
	if err := s.Backend.CancelJob(id); err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job_id": id, "status": "cancelling"})
}

func (s *Server) handleListSites(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.Backend.ListSites(r.Context(), site.ListFilter{
		Query:     q.Get("q"),
		Status:    q.Get("status"),
		RuntimeID: q.Get("runtime_id"),
		SortBy:    q.Get("sort_by"),
		SortDir:   q.Get("sort_dir"),
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	if list == nil {
		list = []site.Site{}
	}
	writeJSON(w, http.StatusOK, SitesResponse{Sites: list})
}

func (s *Server) handleCreateSite(w http.ResponseWriter, r *http.Request) {
	var req site.CreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "Provide a valid JSON payload.", err))
		return
	}
	id, slug, err := s.Backend.CreateSite(r.Context(), req, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, CreateSiteResponse{JobID: id, Slug: slug, Status: "queued"})
}

func (s *Server) handleGetSite(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	st, err := s.Backend.GetSite(r.Context(), slug)
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleEnableSite(w http.ResponseWriter, r *http.Request) {
	id, err := s.Backend.EnableSite(r.Context(), r.PathValue("slug"), "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleDisableSite(w http.ResponseWriter, r *http.Request) {
	id, err := s.Backend.DisableSite(r.Context(), r.PathValue("slug"), "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleDeleteSite(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	exportDB := r.URL.Query().Get("export_db") == "true" || r.URL.Query().Get("export_db") == "1"
	id, err := s.Backend.DeleteSite(r.Context(), slug, exportDB, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleRevealSiteSecret(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	var req RevealSecretRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "Provide {\"kind\":\"...\"}.", err))
		return
	}
	val, err := s.Backend.RevealSiteSecret(r.Context(), slug, req.Kind)
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, RevealSecretResponse{Kind: req.Kind, Value: val})
}

func (s *Server) handleGetSiteWPConfig(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	cfg, err := s.Backend.GetSiteWPConfig(r.Context(), slug)
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleSetSiteWPConfig(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	var req site.WPConfigState
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "Provide WP config fields.", err))
		return
	}
	applied, err := s.Backend.SetSiteWPConfig(r.Context(), slug, req)
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, applied)
}

func (s *Server) handleListLogSources(w http.ResponseWriter, r *http.Request) {
	list, err := s.Backend.ListLogSources(r.Context(), strings.TrimSpace(r.URL.Query().Get("site")))
	if err != nil {
		WriteError(w, err)
		return
	}
	if list == nil {
		list = []logs.Source{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": list})
}

func (s *Server) handleStreamLogs(w http.ResponseWriter, r *http.Request) {
	sourceID := strings.TrimSpace(r.URL.Query().Get("source"))
	if sourceID == "" {
		WriteError(w, core.ValidationError("source", "source query parameter is required", "", nil))
		return
	}
	tail := 200
	if raw := r.URL.Query().Get("tail"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			tail = n
		}
	}
	follow := r.URL.Query().Get("follow") == "true" || r.URL.Query().Get("follow") == "1"
	filter := logs.Filter{
		Level:  r.URL.Query().Get("level"),
		Query:  r.URL.Query().Get("q"),
		Tail:   tail,
		Follow: follow,
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	_ = s.Backend.StreamLogs(r.Context(), sourceID, filter, func(e logs.LogEntry) error {
		if err := enc.Encode(e); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	})
}

func (s *Server) handleListRuntimes(w http.ResponseWriter, r *http.Request) {
	rts, err := s.Backend.ListRuntimes(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	cat, err := s.Backend.RuntimeCatalog(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	if rts == nil {
		rts = []runtime.Record{}
	}
	writeJSON(w, http.StatusOK, RuntimesResponse{Runtimes: rts, Catalog: cat})
}

func (s *Server) handleInstallRuntime(w http.ResponseWriter, r *http.Request) {
	var req InstallRuntimeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "", err))
		return
	}
	id, err := s.Backend.InstallRuntime(r.Context(), req.PHPVersion, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleRuntimeImpact(w http.ResponseWriter, r *http.Request) {
	action := strings.TrimSpace(r.URL.Query().Get("action"))
	if action == "" {
		action = "remove"
	}
	imp, err := s.Backend.RuntimeImpact(r.Context(), r.PathValue("id"), action)
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, imp)
}

func (s *Server) handleRemoveRuntime(w http.ResponseWriter, r *http.Request) {
	id, err := s.Backend.RemoveRuntime(r.Context(), r.PathValue("id"), "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleSetDefaultRuntime(w http.ResponseWriter, r *http.Request) {
	if err := s.Backend.SetDefaultRuntime(r.Context(), r.PathValue("id")); err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSwitchSiteRuntime(w http.ResponseWriter, r *http.Request) {
	var req SwitchSiteRuntimeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "", err))
		return
	}
	id, err := s.Backend.SwitchSiteRuntime(r.Context(), r.PathValue("slug"), req.RuntimeID, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleGetRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.Backend.GetRuntimeSettings(r.Context(), r.PathValue("id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUpdateRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	var req runtime.RuntimeSettings
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "", err))
		return
	}
	id, err := s.Backend.UpdateRuntimeSettings(r.Context(), r.PathValue("id"), req, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleGetSitePHPSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.Backend.GetSitePHPSettings(r.Context(), r.PathValue("slug"))
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUpdateSitePHPSettings(w http.ResponseWriter, r *http.Request) {
	var req runtime.PoolSettings
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "", err))
		return
	}
	id, err := s.Backend.UpdateSitePHPSettings(r.Context(), r.PathValue("slug"), req, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	siteSlug := strings.TrimSpace(r.URL.Query().Get("site"))
	list, err := s.Backend.ListBackups(r.Context(), siteSlug)
	if err != nil {
		WriteError(w, err)
		return
	}
	stats, _ := s.Backend.BackupStorageStats(r.Context())
	writeJSON(w, http.StatusOK, BackupsResponse{Backups: list, Stats: stats})
}

func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	var req CreateBackupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "", err))
		return
	}
	if req.Kind == "" {
		req.Kind = backup.KindFull
	}
	id, err := s.Backend.CreateSiteBackup(r.Context(), req.Slug, req.Kind, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleVerifyBackup(w http.ResponseWriter, r *http.Request) {
	vr, err := s.Backend.VerifyBackup(r.Context(), r.PathValue("id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, vr)
}

func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	var req backup.RestoreRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "", err))
		return
	}
	req.BackupID = r.PathValue("id")
	id, err := s.Backend.RestoreBackup(r.Context(), req, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	if err := s.Backend.DeleteBackup(r.Context(), r.PathValue("id")); err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCloneSite(w http.ResponseWriter, r *http.Request) {
	var req site.CloneRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "", err))
		return
	}
	req.SourceSlug = r.PathValue("slug")
	id, slug, err := s.Backend.CloneSite(r.Context(), req, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, CreateSiteResponse{JobID: id, Slug: slug, Status: "queued"})
}

func (s *Server) handleEditSite(w http.ResponseWriter, r *http.Request) {
	var req site.EditRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, core.ValidationError("body", "invalid JSON request body", "", err))
		return
	}
	id, err := s.Backend.EditSite(r.Context(), r.PathValue("slug"), req, "cli")
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, JobAcceptedResponse{JobID: id, Status: "queued"})
}

// WriteError writes a structured ErrorEnvelope with the HTTP status mapped from core.AppError.
func WriteError(w http.ResponseWriter, err error) {
	status := core.HTTPStatus(err)
	env := ErrorEnvelope{
		Error: APIError{
			Code:    string(core.KindInternal),
			Message: err.Error(),
		},
	}
	var ae *core.AppError
	if errors.As(err, &ae) {
		env.Error = APIError{
			Code:    string(ae.Kind),
			Message: ae.Message,
			Field:   ae.Field,
			Hint:    ae.Hint,
		}
	}
	writeJSON(w, status, env)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

package web

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/site"
	webassets "github.com/accnet/woodev/web"
)

// Server wraps the localhost-only HTTP panel server with ADR-013 middleware and graceful shutdown.
type Server struct {
	Port         int
	Security     *Security
	Mux          *http.ServeMux
	HTTP         *http.Server
	Bus          *events.Bus
	Jobs         JobService
	JobActions   JobActionService
	Stack        StackService
	Onboarding   OnboardingService
	Settings     SettingsService
	Sites        site.Service
	SiteExtras   SiteDetailsExtras
	Logs         LogService
	Terminal     TerminalService
	Runtimes     RuntimesService
	Database     DatabaseService
	WPTools      WPToolsService
	Backups      BackupsService
	SiteManage   SiteManageService
	Mounts       MountsService
	TLS          TLSService
	Xdebug       XdebugService
	Hardening    HardeningService
	Version      string
	SSEHeartbeat time.Duration

	logger  *slog.Logger
	sseDone chan struct{}
	sseOnce sync.Once
}

// NewServer constructs a panel HTTP server bound strictly to 127.0.0.1:<port>.
func NewServer(port int, bootstrapToken string, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	sec := NewSecurity(SecurityConfig{
		Port:           port,
		BootstrapToken: bootstrapToken,
		Logger:         logger,
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth", sec.HandleBootstrapAuth)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	assetsSub, _ := fs.Sub(webassets.Assets, "assets")
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(assetsSub))))

	srv := &http.Server{
		Addr:              fmt.Sprintf("127.0.0.1:%d", port),
		Handler:           sec.Wrap(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	s := &Server{
		Port:         port,
		Security:     sec,
		Mux:          mux,
		HTTP:         srv,
		Version:      "v0.1-dev",
		SSEHeartbeat: 15 * time.Second,
		logger:       logger,
		sseDone:      make(chan struct{}),
	}

	// Register core SSE & Job UI endpoints (FND-11 / LOG-03).
	mux.HandleFunc("GET /events", s.handleEvents)
	mux.HandleFunc("GET /jobs", s.handleJobsPage)
	mux.HandleFunc("GET /jobs/drawer", s.handleJobsDrawer)
	mux.HandleFunc("GET /jobs/badge", s.handleJobsBadge)
	mux.HandleFunc("GET /jobs/{id}", s.handleJobDetail)
	mux.HandleFunc("POST /jobs/{id}/cancel", s.handleJobCancel)
	mux.HandleFunc("POST /jobs/{id}/retry", s.handleJobAction("retry"))
	mux.HandleFunc("POST /jobs/{id}/resume", s.handleJobAction("resume"))
	mux.HandleFunc("POST /jobs/{id}/rollback", s.handleJobAction("rollback"))

	// Register First-Run Onboarding & Root Redirect endpoints (ONB-04).
	mux.HandleFunc("GET /{$}", s.handleRootRedirect)
	mux.HandleFunc("GET /onboarding", s.handleOnboardingPage)
	mux.HandleFunc("GET /onboarding/preflight", s.handleOnboardingPreflight)
	mux.HandleFunc("POST /onboarding/init", s.handleOnboardingInit)
	mux.HandleFunc("GET /onboarding/status-cta", s.handleOnboardingStatusCTA)
	mux.HandleFunc("GET /sites", s.handleSitesListPage)
	mux.HandleFunc("GET /sites/table", s.handleSitesTable)
	mux.HandleFunc("GET /sites/new", s.handleSiteCreatePage)
	mux.HandleFunc("POST /sites/validate", s.handleSiteValidate)
	mux.HandleFunc("GET /sites/new/job/{id}", s.handleSiteCreateJobPanel)
	mux.HandleFunc("POST /sites", s.handleSiteCreateSubmit)
	mux.HandleFunc("GET /sites/{slug}/delete-dialog", s.handleSiteDeleteDialog)
	mux.HandleFunc("GET /sites/{slug}", s.handleSiteDetailPage)
	mux.HandleFunc("GET /sites/{slug}/tab/{tab}", s.handleSiteDetailTab)
	mux.HandleFunc("POST /sites/{slug}/secrets/reveal", s.handleSiteSecretReveal)
	mux.HandleFunc("POST /sites/{slug}/wp-debug", s.handleSiteWPDebugSave)
	mux.HandleFunc("POST /sites/{slug}/fix-permissions", s.handleSiteFixPermissions)
	mux.HandleFunc("POST /sites/{slug}/open-folder", s.handleSiteOpenTarget("folder"))
	mux.HandleFunc("POST /sites/{slug}/open-ide", s.handleSiteOpenTarget("ide"))
	mux.HandleFunc("POST /sites/{slug}/php/switch", s.handleSitePHPSwitch)
	mux.HandleFunc("POST /sites/{slug}/php/settings", s.handleSitePHPSettingsSave)
	mux.HandleFunc("GET /sites/{slug}/db/export", s.handleSiteDBExportDownload)
	mux.HandleFunc("POST /sites/{slug}/db/export", s.handleSiteDBExportToBackup)
	mux.HandleFunc("POST /sites/{slug}/db/import", s.handleSiteDBImport)
	mux.HandleFunc("POST /sites/{slug}/db/reset", s.handleSiteDBReset)
	mux.HandleFunc("POST /sites/{slug}/db/adminer", s.handleSiteOpenAdminer)
	mux.HandleFunc("POST /sites/{slug}/redis/toggle", s.handleSiteRedisToggle)
	mux.HandleFunc("POST /sites/{slug}/redis/flush", s.handleSiteRedisFlush)
	mux.HandleFunc("POST /sites/{slug}/wp-tools/clear-cache", s.handleSiteWPClearCache)
	mux.HandleFunc("POST /sites/{slug}/wp-tools/plugins/disable", s.handleSiteWPPluginsToggle(true))
	mux.HandleFunc("POST /sites/{slug}/wp-tools/plugins/restore", s.handleSiteWPPluginsToggle(false))
	mux.HandleFunc("POST /sites/{slug}/wp-tools/theme/default", s.handleSiteWPThemeRecovery(false))
	mux.HandleFunc("POST /sites/{slug}/wp-tools/theme/restore", s.handleSiteWPThemeRecovery(true))
	mux.HandleFunc("POST /sites/{slug}/wp-tools/reset-admin-password", s.handleSiteWPResetAdminPassword)
	mux.HandleFunc("POST /sites/{slug}/clone", s.handleSiteCloneSubmit)
	mux.HandleFunc("POST /sites/{slug}/edit", s.handleSiteEditSubmit)
	mux.HandleFunc("POST /sites/{slug}/mounts/attach", s.handleSiteMountAttach)
	mux.HandleFunc("POST /sites/{slug}/mounts/{mountID}/detach", s.handleSiteMountDetach)
	mux.HandleFunc("POST /sites/{slug}/https/toggle", s.handleSiteHTTPSToggle)
	mux.HandleFunc("POST /sites/{slug}/xdebug/toggle", s.handleSiteXdebugToggle)
	mux.HandleFunc("GET /tls/root-ca.crt", s.handleDownloadRootCA)
	mux.HandleFunc("POST /stack/mariadb-publish", s.handleMariaDBPublishToggle)
	mux.HandleFunc("POST /stack/adminer/stop", s.handleStopAdminer)

	// Register PHP Runtimes page & settings endpoints (RT-13).
	mux.HandleFunc("GET /runtimes", s.handleRuntimesPage)
	mux.HandleFunc("POST /runtimes/install", s.handleRuntimeInstall)
	mux.HandleFunc("POST /runtimes/{id}/default", s.handleRuntimeSetDefault)
	mux.HandleFunc("GET /runtimes/{id}/remove-dialog", s.handleRuntimeRemoveDialog)
	mux.HandleFunc("POST /runtimes/{id}/remove", s.handleRuntimeRemove)
	mux.HandleFunc("GET /runtimes/{id}/settings", s.handleRuntimeSettingsPanel)
	mux.HandleFunc("POST /runtimes/{id}/settings", s.handleRuntimeSettingsSave)

	// Register Backups UI page & actions (BKP-05).
	mux.HandleFunc("GET /backups", s.handleBackupsPage)
	mux.HandleFunc("POST /backups/create", s.handleBackupCreate)
	mux.HandleFunc("POST /backups/{id}/verify", s.handleBackupVerify)
	mux.HandleFunc("GET /backups/{id}/restore-dialog", s.handleBackupRestoreDialog)
	mux.HandleFunc("POST /backups/{id}/restore", s.handleBackupRestoreSubmit)
	mux.HandleFunc("GET /backups/{id}/delete-dialog", s.handleBackupDeleteDialog)
	mux.HandleFunc("POST /backups/{id}/delete", s.handleBackupDeleteSubmit)

	// Register Log Registry, SSE Stream & Download endpoints (LOG-01 / LOG-02).
	mux.HandleFunc("GET /logs/drawer", s.handleLogsDrawer)
	mux.HandleFunc("GET /logs/sources", s.handleLogSources)
	mux.HandleFunc("GET /logs/stream", s.handleLogStream)
	mux.HandleFunc("GET /logs/download", s.handleLogDownload)

	// Register Per-Site Container PTY WebSocket & Terminal Drawer UI endpoints (TERM-01 / TERM-02).
	mux.HandleFunc("GET /terminal/drawer", s.handleTerminalDrawer)
	mux.HandleFunc("GET /terminal/site/{slug}", s.handleSiteTerminalWS)
	mux.HandleFunc("POST /sites/{slug}/enable", s.handleSiteToggle("enable"))
	mux.HandleFunc("POST /sites/{slug}/disable", s.handleSiteToggle("disable"))
	mux.HandleFunc("POST /sites/{slug}/delete", s.handleSiteDelete)
	mux.HandleFunc("DELETE /sites/{slug}", s.handleSiteDelete)
	// Register Settings endpoints (SET-01 / NET-01 / SET-02).
	mux.HandleFunc("GET /settings", s.handleSettingsPage)
	mux.HandleFunc("POST /settings", s.handleSettingsSave)
	mux.HandleFunc("GET /settings/diagnostics.tar.gz", s.handleDiagnosticsDownload)

	// Register Shared Stack Services UI endpoints (STK-04).
	mux.HandleFunc("GET /services", s.handleServicesPage)
	mux.HandleFunc("GET /services/table", s.handleServicesTable)
	mux.HandleFunc("GET /services/{name}/impact", s.handleServiceImpact)
	mux.HandleFunc("POST /services/{name}/start", s.handleServiceAction("start"))
	mux.HandleFunc("POST /services/{name}/stop", s.handleServiceAction("stop"))
	mux.HandleFunc("POST /services/{name}/restart", s.handleServiceAction("restart"))
	mux.HandleFunc("POST /stack/start", s.handleStackAction("start"))
	mux.HandleFunc("POST /stack/stop", s.handleStackAction("stop"))
	mux.HandleFunc("POST /stack/restart", s.handleStackAction("restart"))
	mux.HandleFunc("POST /stack/repair-drift", s.handleStackRepairDrift)

	return s
}

// ListenAndServe binds 127.0.0.1:<port> and serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.HTTP.Addr)
	if err != nil {
		return err
	}
	errCh := make(chan error, 1)
	go func() {
		if err := s.HTTP.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		s.closeSSE()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return s.HTTP.Shutdown(shutCtx)
	case err := <-errCh:
		s.closeSSE()
		return err
	}
}

func (s *Server) closeSSE() {
	s.sseOnce.Do(func() {
		close(s.sseDone)
	})
}

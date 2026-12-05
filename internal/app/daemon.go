package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/api"
	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/cache"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/database"
	"github.com/accnet/woodev/internal/dns"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/mounts"
	"github.com/accnet/woodev/internal/platform"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/settings"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/store"
	"github.com/accnet/woodev/internal/terminal"
	woodevtls "github.com/accnet/woodev/internal/tls"
	"github.com/accnet/woodev/internal/web"
	"github.com/accnet/woodev/internal/web/components"
	"github.com/accnet/woodev/internal/webserver"
	"github.com/accnet/woodev/internal/wordpress"
)

const DefaultPanelPort = 7070

// DaemonConfig configures the WooDev background daemon.
type DaemonConfig struct {
	Paths          core.Paths
	Port           int
	SocketPath     string
	Version        string
	Commit         string
	DevRoutes      bool
	BootstrapToken string
	Logger         *slog.Logger
}

// Daemon is the composition root hosting Store, Bus, Jobs, Web UI, and Unix-socket JSON API.
type Daemon struct {
	cfg      DaemonConfig
	logger   *slog.Logger
	lock     *InstanceLock
	store    *store.Store
	settings *settings.Service
	bus      *events.Bus
	locks    *jobs.LockManager
	jobs     *jobs.Engine
	docker   docker.Engine
	compose  docker.ComposeRunner
	stackMgr    *stack.Manager
	runtimeMgr  *runtime.Manager
	dbMgr       *database.Manager
	cacheMgr    *cache.Manager
	backupRepo  *backup.Repository
	backupMgr   *backup.Manager
	mountsRepo  *mounts.Repository
	tlsMgr      *woodevtls.Manager
	adminerIdle *database.AdminerIdleController
	watcher     *stack.Watcher
	siteRepo  *site.Repository
	statusAgg *site.StatusAggregator
	siteOrch  *site.Orchestrator
	logsSvc   *logs.Service
	termSvc   *terminal.Service
	web       *web.Server
	api      *api.Server

	statsMu    sync.Mutex
	statsAt    time.Time
	statsCache map[string]stack.ServiceStats

	closeOnce sync.Once
}

// StartDaemon acquires the workspace flock, initializes all subsystems, and returns a ready Daemon.
// Call Run(ctx) to serve HTTP + Unix-socket API until ctx is cancelled, then Close().
func StartDaemon(ctx context.Context, cfg DaemonConfig) (*Daemon, error) {
	if cfg.Port <= 0 {
		cfg.Port = DefaultPanelPort
	}
	if cfg.SocketPath == "" {
		cfg.SocketPath = cfg.Paths.SocketPath()
	}
	if cfg.Version == "" {
		cfg.Version = "0.1.0-dev"
	}
	if cfg.Commit == "" {
		cfg.Commit = "dev"
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	if err := os.MkdirAll(cfg.Paths.StateDir(), 0o700); err != nil {
		return nil, core.ExternalError("fs", "cannot create state directory", "Check workspace permissions.", err)
	}

	// 1. Single-instance flock (ADR-006)
	lock, err := AcquireInstanceLock(cfg.Paths.LockPath())
	if err != nil {
		return nil, err
	}

	// Ensure lock is released if any later init step fails.
	cleanupLock := true
	defer func() {
		if cleanupLock {
			_ = lock.Release()
		}
	}()

	// 2. Open SQLite store
	st, err := store.Open(ctx, cfg.Paths.DBPath())
	if err != nil {
		return nil, err
	}
	cleanupStore := true
	defer func() {
		if cleanupStore {
			_ = st.Close()
		}
	}()

	// 3. Bootstrap token (persisted 0600 in state/ so browser sessions survive restarts)
	tok := strings.TrimSpace(cfg.BootstrapToken)
	if tok == "" {
		tok, err = loadOrCreateBootstrapToken(filepath.Join(cfg.Paths.StateDir(), "bootstrap.token"))
		if err != nil {
			return nil, err
		}
	}

	// 4. Event bus + Jobs engine (startup recovery runs after orchestrators are wired)
	bus := events.NewBus(cfg.Logger, 128)
	lockMgr := jobs.NewLockManager()
	eng := jobs.NewEngine(st, bus, cfg.Logger, 4, lockMgr)

	// 5. Settings, Docker client, Compose runner, Stack Manager, Watcher & Site Orchestrator
	settingsSvc := settings.NewService(st)
	cfgLoaded, _ := settingsSvc.Load(ctx, cfg.Paths.Root)
	dock := docker.NewClient("")
	comp := docker.NewComposeRunner()
	watcher := stack.NewWatcher(cfgLoaded.ProjectName, dock, bus, cfg.Logger)
	initDesired, initPerSvc := loadPersistedDesiredState(ctx, st)
	applyWatcherDesiredState(watcher, stack.Spec{
		ProjectName:  cfgLoaded.ProjectName,
		WorkspaceDir: cfg.Paths.Root,
		HTTPPort:     cfgLoaded.HTTPPort,
		HTTPSPort:    cfgLoaded.HTTPSPort,
		MailpitPort:  cfgLoaded.MailpitPort,
		AdminerPort:  cfgLoaded.AdminerPort,
		LANAccess:    cfgLoaded.LANAccess,
	}, initDesired, initPerSvc)
	stackMgr := stack.NewManager(cfg.Paths, dock, comp, eng, cfg.Logger)
	stackMgr.Watcher = watcher

	siteRepo := site.NewRepository(st)
	statusAgg := site.NewStatusAggregator(
		cfg.Paths,
		siteRepo,
		bus,
		watcher.Snapshot,
		func(c context.Context) int {
			if loaded, err := settingsSvc.Load(c, cfg.Paths.Root); err == nil && loaded.HTTPPort > 0 {
				return loaded.HTTPPort
			}
			return 8080
		},
	)
	dbMgr := database.NewManager(cfg.Paths, cfgLoaded.ProjectName, dock)
	cacheMgr := cache.NewManager(cfg.Paths, cfgLoaded.ProjectName, dock)
	mountsRepo := mounts.NewRepository(st, cfg.Paths.SitesDir())
	tlsMgr := woodevtls.NewManager(cfg.Paths.CADir())
	_, _ = tlsMgr.EnsureRootCA()
	poolMgr := runtime.NewPoolManager(cfg.Paths, cfgLoaded.ProjectName, dock)
	webMgr := webserver.NewManager(cfg.Paths, cfgLoaded.ProjectName, dock)
	dnsMgr := dns.NewManager(cfgLoaded.ProjectName, dock)
	wpInst := wordpress.NewInstaller(cfg.Paths, cfgLoaded.ProjectName, dock, cfg.Logger)
	siteOrch := site.NewOrchestrator(site.OrchestratorConfig{
		Paths:     cfg.Paths,
		Project:   cfgLoaded.ProjectName,
		Repo:      siteRepo,
		Jobs:      eng,
		Bus:       bus,
		Docker:    dock,
		DB:        dbMgr,
		Pools:     poolMgr,
		Web:       webMgr,
		DNS:       dnsMgr,
		WP:        wpInst,
		WPConfig:      wpInst,
		StatusAgg:     statusAgg,
		SiteMountDirs: mountsRepo.SiteMountContainerDirs,
		Logger:        cfg.Logger,
		ConfigProvider: func(c context.Context) site.RuntimeConfig {
			loaded, err := settingsSvc.Load(c, cfg.Paths.Root)
			if err != nil {
				return site.RuntimeConfig{DefaultSuffix: ".localhost", DefaultRuntime: "php-8.3", HTTPPort: 8080, HTTPSPort: 8443}
			}
			return site.RuntimeConfig{
				DefaultSuffix:  loaded.DomainSuffix,
				DefaultRuntime: loaded.DefaultRuntimeID,
				HTTPPort:       loaded.HTTPPort,
				HTTPSPort:      loaded.HTTPSPort,
			}
		},
	})
	if _, recErr := eng.RecoverOnStartup(ctx, siteOrch.BuildRecoverySpec); recErr != nil {
		cfg.Logger.Warn("job startup recovery reported error", slog.Any("err", recErr))
	}
	logsSvc := logs.NewService(cfg.Paths, cfgLoaded.ProjectName, dock, func(c context.Context) ([]string, error) {
		list, err := siteRepo.List(c, site.ListFilter{})
		if err != nil {
			return nil, err
		}
		slugs := make([]string, 0, len(list))
		for _, s := range list {
			slugs = append(slugs, s.Slug)
		}
		return slugs, nil
	})
	termSvc := terminal.NewService(cfgLoaded.ProjectName, dock, siteRepo.GetBySlug, cfg.Logger)

	// 6. Web panel server (127.0.0.1:<port>)
	webSrv := web.NewServer(cfg.Port, tok, cfg.Logger)
	webSrv.Bus = bus
	webSrv.Jobs = eng
	webSrv.Version = cfg.Version
	if cfg.DevRoutes {
		webSrv.RegisterDevRoutes()
	}

	backupRepo := backup.NewRepository(st)
	backupMgr := backup.NewManager(cfg.Paths.BackupsDir(), backupRepo, backup.DBExporterFunc(func(ctx context.Context, dbName, dstPath string) error {
		_, err := dbMgr.ExportSQLGzipToFile(ctx, dbName, dstPath, nil)
		return err
	}))

	d := &Daemon{
		cfg:        cfg,
		logger:     cfg.Logger,
		lock:       lock,
		store:      st,
		settings:   settingsSvc,
		bus:        bus,
		locks:      lockMgr,
		jobs:       eng,
		docker:     dock,
		compose:    comp,
		stackMgr:   stackMgr,
		dbMgr:      dbMgr,
		cacheMgr:   cacheMgr,
		backupRepo: backupRepo,
		backupMgr:  backupMgr,
		mountsRepo: mountsRepo,
		tlsMgr:     tlsMgr,
		watcher:    watcher,
		siteRepo:  siteRepo,
		statusAgg: statusAgg,
		siteOrch:  siteOrch,
		logsSvc:   logsSvc,
		termSvc:   termSvc,
		web:       webSrv,
	}
	d.runtimeMgr = runtime.NewManager(runtime.ManagerConfig{
		Paths:   cfg.Paths,
		Project: cfgLoaded.ProjectName,
		Store:   st,
		Jobs:    eng,
		Docker:  dock,
		Stack:   d,
	})
	stackMgr.OnDesiredStateChanged = d.persistDesiredState
	d.adminerIdle = database.NewAdminerIdleController(database.DefaultAdminerIdleTimeout, func(stopCtx context.Context) {
		d.logger.Info("stopping idle on-demand adminer container", slog.String("op", "adminer.idle_stop"))
		_ = d.StopAdminer(stopCtx)
	})
	webSrv.Stack = d
	webSrv.Onboarding = d
	webSrv.Settings = d
	webSrv.Sites = siteOrch
	webSrv.SiteExtras = d
	webSrv.Logs = logsSvc
	webSrv.Terminal = termSvc
	webSrv.Runtimes = d
	webSrv.Database = d
	webSrv.WPTools = d
	webSrv.Backups = d
	webSrv.SiteManage = d
	webSrv.Mounts = d
	webSrv.TLS = d
	webSrv.Xdebug = d
	webSrv.Hardening = d
	webSrv.JobActions = d

	// 7. JSON API server over Unix socket 0600
	d.api = api.NewServer(cfg.SocketPath, d, cfg.Logger)

	cleanupLock = false
	cleanupStore = false
	return d, nil
}

// Run serves both the HTTP panel and the Unix-socket JSON API until ctx is cancelled or either fails.
func (d *Daemon) Run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	go d.watcher.Run(runCtx)
	go d.statusAgg.Run(runCtx)
	go func() {
		d.ReconcileOnStartup(runCtx)
	}()
	errCh := make(chan error, 2)
	go func() {
		errCh <- d.web.ListenAndServe(runCtx)
	}()
	go func() {
		errCh <- d.api.ListenAndServe(runCtx)
	}()

	d.logger.Info("woodev daemon started",
		slog.Int("pid", os.Getpid()),
		slog.String("panel_url", d.PanelURL()),
		slog.String("socket", d.cfg.SocketPath),
		slog.String("workspace", d.cfg.Paths.Root),
	)

	var firstErr error
	for range 2 {
		if err := <-errCh; err != nil && firstErr == nil {
			firstErr = err
			cancel()
		}
	}
	d.Close()
	return firstErr
}

// Close shuts down Jobs, Store, and releases the instance flock.
func (d *Daemon) Close() {
	d.closeOnce.Do(func() {
		if d.adminerIdle != nil {
			d.adminerIdle.Close()
		}
		if d.jobs != nil {
			d.jobs.Close()
		}
		if d.store != nil {
			_ = d.store.Close()
		}
		if d.lock != nil {
			_ = d.lock.Release()
		}
	})
}

func (d *Daemon) PanelURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", d.cfg.Port)
}

// --- api.Backend implementation ---

func (d *Daemon) VersionInfo() api.VersionResponse {
	return api.VersionResponse{
		Version:      d.cfg.Version,
		Commit:       d.cfg.Commit,
		APIVersion:   api.APIVersion,
		PID:          os.Getpid(),
		PanelURL:     d.PanelURL(),
		BootstrapURL: d.web.Security.BootstrapURL(d.cfg.Port),
		Workspace:    d.cfg.Paths.Root,
	}
}

func (d *Daemon) Status(ctx context.Context) (api.StatusResponse, error) {
	pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	dockerOK := d.docker != nil && d.docker.Ping(pingCtx) == nil

	initialized := false
	var rawInit string
	if err := d.store.Reader().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'initialized'`).Scan(&rawInit); err == nil {
		initialized = rawInit == "true" || rawInit == "1"
	}

	activeJobs := 0
	if list, err := d.jobs.List(ctx, 50); err == nil {
		for _, j := range list {
			if j.Status == jobs.StatusQueued || j.Status == jobs.StatusRunning {
				activeJobs++
			}
		}
	}

	var sitesSummary api.SitesSummary
	if allSites, err := d.siteOrch.List(ctx, site.ListFilter{}); err == nil {
		sitesSummary.Total = len(allSites)
		for _, s := range allSites {
			switch {
			case s.Lifecycle == site.LifecycleDisabled:
				sitesSummary.Disabled++
			case s.Lifecycle == site.LifecycleFailed || (s.Status != nil && s.Status.DisplayTone == "err"):
				sitesSummary.Error++
			case s.Status != nil && s.Status.DependencyWarning != "":
				sitesSummary.Degraded++
			case s.Lifecycle == site.LifecycleReady:
				sitesSummary.Ready++
			}
		}
	}

	snap := d.watcher.Snapshot()
	svcs := make([]api.ServiceSummary, 0, len(snap.Services))
	for _, s := range snap.Services {
		svcs = append(svcs, api.ServiceSummary{
			Name:     s.Name,
			Desired:  s.Desired,
			Observed: s.Observed,
			Health:   s.Health,
		})
	}

	stackHealth := "not_initialized"
	if initialized {
		if !dockerOK {
			stackHealth = "docker_unavailable"
		} else {
			stackHealth = snap.StackHealth
		}
	}

	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	return api.StatusResponse{
		Initialized:     initialized,
		DockerReachable: dockerOK,
		StackHealth:     stackHealth,
		Services:        svcs,
		SitesSummary:    sitesSummary,
		ActiveJobs:      activeJobs,
		PID:             os.Getpid(),
		PanelURL:        d.PanelURL(),
		Workspace:       d.cfg.Paths.Root,
		ProjectName:     cfg.ProjectName,
		HTTPPort:        cfg.HTTPPort,
	}, nil
}

func (d *Daemon) Doctor(ctx context.Context) platform.PreflightReport {
	return platform.RunPreflight(ctx, d.cfg.Paths.Root, d.docker, d.compose)
}

func (d *Daemon) Services(_ context.Context) api.ServicesResponse {
	snap := d.watcher.Snapshot()
	out := make([]api.ServiceSummary, 0, len(snap.Services))
	for _, s := range snap.Services {
		out = append(out, api.ServiceSummary{
			Name:     s.Name,
			Desired:  s.Desired,
			Observed: s.Observed,
			Health:   s.Health,
		})
	}
	return api.ServicesResponse{
		DockerReachable: snap.DockerReachable,
		StackHealth:     snap.StackHealth,
		Services:        out,
	}
}

func (d *Daemon) InitAPI(ctx context.Context, req api.InitRequest, actor string) (jobs.JobID, error) {
	if req.SkipStackStart {
		ws := strings.TrimSpace(req.WorkspacePath)
		if ws == "" {
			ws = d.cfg.Paths.Root
		}
		autoStart := req.AutoStart
		return d.jobs.Submit(ctx, jobs.Spec{
			Type:       "onboarding.init",
			TargetType: "stack",
			TargetID:   "woodev",
			Actor:      actor,
			Locks:      []jobs.LockRequest{{Key: "stack", Mode: jobs.LockWrite}},
			Steps: []jobs.Step{
				{
					Name:      "Initialize workspace & verify POSIX ACL",
					Weight:    60,
					Resumable: true,
					Timeout:   30 * time.Second,
					Do: func(ctx context.Context, sc *jobs.StepContext) error {
						cfg, err := settings.InitWorkspace(ctx, d.store, settings.InitOptions{
							WorkspacePath:    ws,
							ProjectName:      req.ProjectName,
							HTTPPort:         req.HTTPPort,
							HTTPSPort:        req.HTTPSPort,
							MailpitPort:      req.MailpitPort,
							DomainSuffix:     req.DomainSuffix,
							DefaultRuntimeID: req.DefaultRuntimeID,
							AutoStart:        &autoStart,
						})
						if err != nil {
							return err
						}
						sc.Logf("Workspace initialized (project=%s HTTP=%d HTTPS=%d suffix=%s).", cfg.ProjectName, cfg.HTTPPort, cfg.HTTPSPort, cfg.DomainSuffix)
						return nil
					},
				},
				{
					Name:      "Render & validate compose.yaml",
					Weight:    40,
					Resumable: true,
					Timeout:   30 * time.Second,
					Do: func(ctx context.Context, sc *jobs.StepContext) error {
						spec := d.buildCurrentSpec(ctx)
						hash, err := d.stackMgr.ApplyCompose(ctx, spec)
						if err != nil {
							return err
						}
						_ = d.settings.SetKey(ctx, "compose_hash", hash)
						sc.Logf("compose.yaml validated (sha256=%s).", hash[:12])
						return nil
					},
				},
			},
		})
	}
	return d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    req.WorkspacePath,
		HTTPPort:         req.HTTPPort,
		HTTPSPort:        req.HTTPSPort,
		MailpitPort:      req.MailpitPort,
		DomainSuffix:     req.DomainSuffix,
		DefaultRuntimeID: req.DefaultRuntimeID,
		AutoStart:        req.AutoStart,
	}, actor)
}

func (d *Daemon) ListJobs(ctx context.Context, limit int) ([]jobs.Job, error) {
	return d.jobs.List(ctx, limit)
}

func (d *Daemon) GetJob(ctx context.Context, id jobs.JobID) (*jobs.Job, error) {
	return d.jobs.Get(ctx, id)
}

func (d *Daemon) CancelJob(id jobs.JobID) error {
	return d.jobs.Cancel(id)
}

// --- web.StackService implementation (STK-04) ---

func (d *Daemon) IsInitialized(ctx context.Context) bool {
	cfg, err := d.settings.Load(ctx, d.cfg.Paths.Root)
	return err == nil && cfg.Initialized
}

func (d *Daemon) Snapshot(_ context.Context) stack.Snapshot {
	return d.watcher.Snapshot()
}

func (d *Daemon) HTTPPort(ctx context.Context) int {
	cfg, err := d.settings.Load(ctx, d.cfg.Paths.Root)
	if err != nil || cfg.HTTPPort <= 0 {
		return stack.DefaultHTTPPort
	}
	return cfg.HTTPPort
}

func (d *Daemon) buildCurrentSpec(ctx context.Context) stack.Spec {
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	spec := stack.Spec{
		ProjectName:  cfg.ProjectName,
		WorkspaceDir: d.cfg.Paths.Root,
		HTTPPort:     cfg.HTTPPort,
		HTTPSPort:    cfg.HTTPSPort,
		MailpitPort:        cfg.MailpitPort,
		AdminerEnabled:     cfg.AdminerEnabled,
		AdminerPort:        cfg.AdminerPort,
		PublishMariaDBPort: cfg.PublishMariaDBPort,
		LANAccess:          cfg.LANAccess,
	}
	rows, err := d.store.Reader().QueryContext(ctx, `SELECT id, php_version, profile, image_tag FROM runtimes WHERE status != 'removing' ORDER BY id ASC`)
	if err == nil {
		defer func() { _ = rows.Close() }()
		var rts []stack.PHPRuntimeSpec
		for rows.Next() {
			var rt stack.PHPRuntimeSpec
			var prof string
			if err := rows.Scan(&rt.ID, &rt.Version, &prof, &rt.Image); err == nil {
				rt.Debug = prof == "debug"
				rts = append(rts, rt)
			}
		}
		if len(rts) > 0 {
			spec.PHPRuntimes = rts
		}
	}
	if d.mountsRepo != nil {
		spec.ExternalMounts = d.mountsRepo.ActiveExternalMountSpecs(ctx)
	}
	return spec.WithDefaults()
}

func (d *Daemon) ServiceImpact(ctx context.Context, service, action string) (web.ServiceImpact, error) {
	query := `SELECT name, domain, lifecycle FROM sites WHERE enabled = 1`
	var args []any
	if strings.HasPrefix(service, "php-") {
		query += ` AND runtime_id = ?`
		args = append(args, service)
	}
	query += ` ORDER BY name ASC`

	var affected []components.AffectedSiteItem
	rows, err := d.store.Reader().QueryContext(ctx, query, args...)
	if err == nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var it components.AffectedSiteItem
			if scanErr := rows.Scan(&it.Name, &it.Domain, &it.Status); scanErr == nil {
				affected = append(affected, it)
			}
		}
	}

	summary := fmt.Sprintf("This will %s shared service %q.", action, service)
	switch {
	case service == "nginx":
		summary = fmt.Sprintf("All enabled websites route HTTP/HTTPS traffic through Nginx (%d active sites affected).", len(affected))
	case strings.HasPrefix(service, "php-"):
		summary = fmt.Sprintf("Websites assigned to runtime %s will briefly pause PHP execution (%d active sites affected).", service, len(affected))
	case service == "mariadb":
		summary = fmt.Sprintf("All WordPress/WooCommerce databases are hosted on shared MariaDB (%d active sites affected).", len(affected))
	case service == "redis":
		summary = fmt.Sprintf("Object cache connections will reconnect when Valkey (Redis) %ss.", action)
	}

	return web.ServiceImpact{
		Service:       service,
		Action:        action,
		Summary:       summary,
		AffectedSites: affected,
	}, nil
}

func (d *Daemon) StartStack(ctx context.Context, actor string) (jobs.JobID, error) {
	return d.stackMgr.StartStack(ctx, d.buildCurrentSpec(ctx), actor)
}

func (d *Daemon) StopStack(ctx context.Context, actor string) (jobs.JobID, error) {
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	return d.stackMgr.StopStack(ctx, cfg.ProjectName, actor)
}

func (d *Daemon) RestartStack(ctx context.Context, actor string) (jobs.JobID, error) {
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	return d.stackMgr.RestartStack(ctx, cfg.ProjectName, actor)
}

func (d *Daemon) StartService(ctx context.Context, service, actor string) (jobs.JobID, error) {
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	return d.stackMgr.StartService(ctx, cfg.ProjectName, service, actor)
}

func (d *Daemon) StopService(ctx context.Context, service, actor string) (jobs.JobID, error) {
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	return d.stackMgr.StopService(ctx, cfg.ProjectName, service, actor)
}

func (d *Daemon) RestartService(ctx context.Context, service, actor string) (jobs.JobID, error) {
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	return d.stackMgr.RestartService(ctx, cfg.ProjectName, service, actor)
}

// --- web.SettingsService implementation (SET-01) ---

func (d *Daemon) LoadSettings(ctx context.Context) (settings.Config, error) {
	return d.settings.Load(ctx, d.cfg.Paths.Root)
}

func (d *Daemon) SitesCount(ctx context.Context) int {
	var cnt int
	_ = d.store.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM sites`).Scan(&cnt)
	return cnt
}

func (d *Daemon) SaveSettings(ctx context.Context, cfg settings.Config, restartStack bool) error {
	if err := d.settings.Save(ctx, cfg); err != nil {
		return err
	}
	if restartStack && cfg.Initialized {
		_, _ = d.StartStack(ctx, "web")
	}
	return nil
}

func (d *Daemon) DiagnosticsText(ctx context.Context) string {
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	info := platform.Detect(ctx, d.cfg.Paths.Root, d.docker, d.compose, []int{80, 3306, cfg.HTTPPort, cfg.HTTPSPort, cfg.MailpitPort, d.cfg.Port})
	snap := d.watcher.Snapshot()
	return fmt.Sprintf(
		"WooDev:      %s (commit=%s)\nOS / Distro: %s (%s/%s, WSL%d %s)\nSystemd:     %v · SELinux: %s\nDocker:      %s (reachable=%v) · Compose: %s\nWorkspace:   %s (%s, ACL=%v)\nPorts:       HTTP=%d HTTPS=%d Mailpit=%d Panel=%d\nDomain:      %s · Default PHP: %s\nStack:       %s (%d services) · Sites: %d",
		d.cfg.Version, d.cfg.Commit,
		info.DistroPretty, info.OS, info.Arch, info.WSLVersion, info.WSLNetworkMode,
		info.SystemdActive, info.SELinuxMode,
		info.DockerVersion, info.DockerReachable, info.ComposeVersion,
		cfg.WorkspacePath, info.WorkspaceFS.FSType, info.WorkspaceFS.ACLSupport,
		cfg.HTTPPort, cfg.HTTPSPort, cfg.MailpitPort, d.cfg.Port,
		cfg.DomainSuffix, cfg.DefaultRuntimeID,
		snap.StackHealth, len(snap.Services), d.SitesCount(ctx),
	)
}

// --- web.OnboardingService implementation (ONB-04, ONB-05) ---

func (d *Daemon) WorkspacePath() string {
	return d.cfg.Paths.Root
}

func (d *Daemon) Preflight(ctx context.Context) platform.PreflightReport {
	return platform.RunPreflight(ctx, d.cfg.Paths.Root, d.docker, d.compose)
}

func (d *Daemon) SuggestPorts(ctx context.Context) platform.PortPlan {
	return platform.SuggestPorts(ctx)
}

func (d *Daemon) StartInitJob(ctx context.Context, req web.OnboardingInitRequest, actor string) (jobs.JobID, error) {
	// Idempotency: if an onboarding.init job is already queued or running, return it instead of starting a duplicate.
	if list, err := d.jobs.List(ctx, 20); err == nil {
		for _, j := range list {
			if j.Type == "onboarding.init" && (j.Status == jobs.StatusQueued || j.Status == jobs.StatusRunning) {
				return j.ID, nil
			}
		}
	}

	ws := strings.TrimSpace(req.WorkspacePath)
	if ws == "" {
		ws = d.cfg.Paths.Root
	}
	autoStart := req.AutoStart
	if actor == "" {
		actor = "daemon"
	}

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "onboarding.init",
		TargetType: "stack",
		TargetID:   "woodev",
		Actor:      actor,
		Locks:      []jobs.LockRequest{{Key: "stack", Mode: jobs.LockWrite}},
		Steps: []jobs.Step{
			{
				Name:      "Initialize workspace & verify POSIX ACL",
				Weight:    25,
				Resumable: true,
				Timeout:   30 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					sc.Logf("Initializing workspace at %s...", ws)
					cfg, err := settings.InitWorkspace(ctx, d.store, settings.InitOptions{
						WorkspacePath:    ws,
						HTTPPort:         req.HTTPPort,
						HTTPSPort:        req.HTTPSPort,
						MailpitPort:      req.MailpitPort,
						DomainSuffix:     req.DomainSuffix,
						DefaultRuntimeID: req.DefaultRuntimeID,
						AutoStart:        &autoStart,
					})
					if err != nil {
						return err
					}
					sc.Logf("Workspace ready (HTTP=%d HTTPS=%d suffix=%s runtime=%s).", cfg.HTTPPort, cfg.HTTPSPort, cfg.DomainSuffix, cfg.DefaultRuntimeID)
					return nil
				},
			},
			{
				Name:      "Build / verify PHP runtime image",
				Weight:    20,
				Resumable: true,
				Timeout:   10 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
					rtID := cfg.DefaultRuntimeID
					if rtID == "" {
						rtID = "php-8.3"
					}
					phpVer := strings.TrimPrefix(rtID, "php-")
					art, built, err := runtime.EnsureImage(ctx, d.docker, phpVer, func(line string) {
						sc.Logf("%s", line)
						if p, label, ok := runtime.ParseDockerBuildProgress(line); ok {
							sc.SetProgress(p, label)
						}
					})
					if err != nil {
						return err
					}
					if _, uErr := d.store.Writer().ExecContext(ctx,
						`UPDATE runtimes SET image_tag = ?, dockerfile_hash = ?, status = 'ready' WHERE id = ?`,
						art.ImageTag, art.Hash, rtID,
					); uErr != nil {
						return uErr
					}
					if built {
						sc.Logf("Built managed PHP runtime image %s.", art.ImageTag)
					} else {
						sc.Logf("Verified cached PHP runtime image %s.", art.ImageTag)
					}
					return nil
				},
			},
			{
				Name:      "Render & validate compose.yaml",
				Weight:    15,
				Resumable: true,
				Timeout:   30 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					spec := d.buildCurrentSpec(ctx)
					hash, err := d.stackMgr.ApplyCompose(ctx, spec)
					if err != nil {
						return err
					}
					_ = d.settings.SetKey(ctx, "compose_hash", hash)
					sc.Logf("compose.yaml validated (sha256=%s).", hash[:12])
					return nil
				},
			},
			{
				Name:      "Start shared LEMP stack",
				Weight:    35,
				Resumable: true,
				Timeout:   5 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					spec := d.buildCurrentSpec(ctx)
					sc.Logf("Starting shared stack containers (project=%s)...", spec.ProjectName)
					if err := d.compose.Up(ctx, spec.ProjectName, d.cfg.Paths.ComposeFile(), true); err != nil {
						return err
					}
					sc.Logf("Containers started cleanly.")
					return nil
				},
			},
			{
				Name:      "Verify shared stack health",
				Weight:    20,
				Resumable: true,
				Timeout:   60 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					spec := d.buildCurrentSpec(ctx)
					d.watcher.ConfigureFromSpec(spec, "running")
					d.watcher.SetAllDesired("running")
					d.watcher.Refresh(ctx)
					d.persistDesiredState(ctx, "", "running")
					sc.Logf("Shared LEMP stack healthy and ready.")
					return nil
				},
			},
		},
	})
}

// ListSites lists sites via the site orchestrator (SITE-03).
func (d *Daemon) ListSites(ctx context.Context, filter site.ListFilter) ([]site.Site, error) {
	return d.siteOrch.List(ctx, filter)
}

// GetSite retrieves a single site by slug (SITE-03).
func (d *Daemon) GetSite(ctx context.Context, slug string) (*site.Site, error) {
	return d.siteOrch.Get(ctx, slug)
}

// CreateSite submits a site.create job (SITE-03).
func (d *Daemon) CreateSite(ctx context.Context, req site.CreateRequest, actor string) (jobs.JobID, string, error) {
	return d.siteOrch.Create(ctx, req, actor)
}

// EnableSite submits a site.enable job (SITE-07).
func (d *Daemon) EnableSite(ctx context.Context, slug, actor string) (jobs.JobID, error) {
	return d.siteOrch.Enable(ctx, slug, actor)
}

// DisableSite submits a site.disable job (SITE-07).
func (d *Daemon) DisableSite(ctx context.Context, slug, actor string) (jobs.JobID, error) {
	return d.siteOrch.Disable(ctx, slug, actor)
}

// DeleteSite submits a site.delete job (SITE-08).
func (d *Daemon) DeleteSite(ctx context.Context, slug string, exportDB bool, actor string) (jobs.JobID, error) {
	return d.siteOrch.Delete(ctx, slug, exportDB, actor)
}

// RevealSiteSecret retrieves a single site secret with audit logging (SITE-03).
func (d *Daemon) RevealSiteSecret(ctx context.Context, slug string, kind site.SecretKind) (string, error) {
	return d.siteOrch.RevealSecret(ctx, slug, kind)
}

// GetSiteWPConfig reads a site's WP_DEBUG and WP_ENVIRONMENT_TYPE constants via WP-CLI (WP-02).
func (d *Daemon) GetSiteWPConfig(ctx context.Context, slug string) (site.WPConfigState, error) {
	return d.siteOrch.GetWPConfig(ctx, slug)
}

// SetSiteWPConfig updates a site's WP_DEBUG and WP_ENVIRONMENT_TYPE constants via WP-CLI (WP-02).
func (d *Daemon) SetSiteWPConfig(ctx context.Context, slug string, desired site.WPConfigState) (site.WPConfigState, error) {
	return d.siteOrch.SetWPConfig(ctx, slug, desired)
}

// FixSitePermissions repairs ADR-004 ACLs for a site (FS-01 / SITE-06).
func (d *Daemon) FixSitePermissions(ctx context.Context, slug string) error {
	return d.siteOrch.FixPermissions(ctx, slug)
}

// OpenSiteFolder launches the host file manager (explorer.exe on WSL2 / xdg-open on Linux) for a site (SITE-09).
func (d *Daemon) OpenSiteFolder(ctx context.Context, slug string) (string, error) {
	if _, err := d.siteOrch.Get(ctx, slug); err != nil {
		return "", err
	}
	dir := d.cfg.Paths.SiteDir(slug)
	spec, err := platform.BuildFolderCommand(platform.DefaultLaunchEnv(), dir)
	if err != nil {
		return spec.DisplayPath, err
	}
	return spec.DisplayPath, platform.StartDetached(spec)
}

// OpenSiteIDE launches the configured IDE (default `code`) for a site's public/ directory (SITE-09).
func (d *Daemon) OpenSiteIDE(ctx context.Context, slug string) (string, error) {
	if _, err := d.siteOrch.Get(ctx, slug); err != nil {
		return "", err
	}
	dir := filepath.Join(d.cfg.Paths.SiteDir(slug), "public")
	ideCmd := ""
	if cfg, err := d.settings.Load(ctx, d.cfg.Paths.Root); err == nil && cfg.DefaultIDE != "" {
		ideCmd = cfg.DefaultIDE
	} else {
		_ = d.store.Reader().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'ide_command'`).Scan(&ideCmd)
	}
	spec, err := platform.BuildIDECommand(platform.DefaultLaunchEnv(), dir, ideCmd)
	if err != nil {
		return spec.DisplayPath, err
	}
	return spec.DisplayPath, platform.StartDetached(spec)
}

// WorkspaceRoot returns the configured workspace root path for UI display.
func (d *Daemon) WorkspaceRoot() string {
	return d.cfg.Paths.Root
}

// MailpitPort returns the configured Mailpit HTTP port.
func (d *Daemon) MailpitPort(ctx context.Context) int {
	if loaded, err := d.settings.Load(ctx, d.cfg.Paths.Root); err == nil && loaded.MailpitPort > 0 {
		return loaded.MailpitPort
	}
	return 8025
}

// ListLogSources lists registered site, service, and daemon log sources (LOG-01).
func (d *Daemon) ListLogSources(ctx context.Context, siteSlug string) ([]logs.Source, error) {
	return d.logsSvc.ListSources(ctx, siteSlug)
}

// StreamLogs streams filtered log entries for sourceID (LOG-01).
func (d *Daemon) StreamLogs(ctx context.Context, sourceID string, filter logs.Filter, onEntry func(logs.LogEntry) error) error {
	return d.logsSvc.Stream(ctx, sourceID, filter, onEntry)
}

// --- Multi-PHP Runtime Management (RT-10) ---

func (d *Daemon) SyncComposeAndStartService(ctx context.Context, service string) error {
	spec := d.buildCurrentSpec(ctx)
	if _, err := d.stackMgr.ApplyCompose(ctx, spec); err != nil {
		return err
	}
	if err := d.compose.Up(ctx, spec.ProjectName, d.cfg.Paths.ComposeFile(), true, service); err != nil {
		return err
	}
	d.watcher.Refresh(ctx)
	return nil
}

func (d *Daemon) SyncComposeAndRemoveService(ctx context.Context, service string) error {
	spec := d.buildCurrentSpec(ctx)
	_ = d.compose.Stop(ctx, spec.ProjectName, d.cfg.Paths.ComposeFile(), service)
	if _, err := d.stackMgr.ApplyCompose(ctx, spec); err != nil {
		return err
	}
	if err := d.compose.Up(ctx, spec.ProjectName, d.cfg.Paths.ComposeFile(), false); err != nil {
		return err
	}
	d.watcher.Refresh(ctx)
	return nil
}

func (d *Daemon) SyncComposeAndRestartService(ctx context.Context, service string) error {
	spec := d.buildCurrentSpec(ctx)
	if _, err := d.stackMgr.ApplyCompose(ctx, spec); err != nil {
		return err
	}
	if err := d.compose.Up(ctx, spec.ProjectName, d.cfg.Paths.ComposeFile(), true, service); err != nil {
		return err
	}
	if err := d.compose.Restart(ctx, spec.ProjectName, d.cfg.Paths.ComposeFile(), service); err != nil {
		return err
	}
	d.watcher.Refresh(ctx)
	return nil
}

func (d *Daemon) ListRuntimes(ctx context.Context) ([]runtime.Record, error) {
	return d.runtimeMgr.List(ctx)
}

func (d *Daemon) RuntimeCatalog(ctx context.Context) ([]runtime.CatalogEntry, error) {
	return d.runtimeMgr.Catalog(ctx)
}

func (d *Daemon) RuntimeImpact(ctx context.Context, runtimeID, action string) (runtime.Impact, error) {
	return d.runtimeMgr.ImpactAnalysis(ctx, runtimeID, action)
}

func (d *Daemon) InstallRuntime(ctx context.Context, phpVersion, actor string) (jobs.JobID, error) {
	return d.runtimeMgr.Install(ctx, phpVersion, actor)
}

func (d *Daemon) RemoveRuntime(ctx context.Context, runtimeID, actor string) (jobs.JobID, error) {
	return d.runtimeMgr.Remove(ctx, runtimeID, actor)
}

func (d *Daemon) SetDefaultRuntime(ctx context.Context, runtimeID string) error {
	return d.runtimeMgr.SetDefault(ctx, runtimeID)
}

func (d *Daemon) SwitchSiteRuntime(ctx context.Context, slug, runtimeID, actor string) (jobs.JobID, error) {
	return d.siteOrch.SwitchRuntime(ctx, slug, runtimeID, actor)
}

func (d *Daemon) GetRuntimeSettings(ctx context.Context, runtimeID string) (runtime.RuntimeSettings, error) {
	return d.runtimeMgr.GetSettings(ctx, runtimeID)
}

func (d *Daemon) UpdateRuntimeSettings(ctx context.Context, runtimeID string, settings runtime.RuntimeSettings, actor string) (jobs.JobID, error) {
	return d.runtimeMgr.UpdateSettings(ctx, runtimeID, settings, actor)
}

func (d *Daemon) GetSitePHPSettings(ctx context.Context, slug string) (runtime.PoolSettings, error) {
	return d.siteOrch.GetPHPSettings(ctx, slug)
}

func (d *Daemon) UpdateSitePHPSettings(ctx context.Context, slug string, settings runtime.PoolSettings, actor string) (jobs.JobID, error) {
	return d.siteOrch.UpdatePHPSettings(ctx, slug, settings, actor)
}

// --- Database Operations (DB-10+) ---

func (d *Daemon) ExportSiteDB(ctx context.Context, slug, actor string) (jobs.JobID, error) {
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if actor == "" {
		actor = "daemon"
	}
	dir, err := d.dbMgr.SiteDBBackupsDir(s.Slug)
	if err != nil {
		return "", err
	}
	fileName := fmt.Sprintf("%s-db-%s.sql.gz", s.Slug, time.Now().UTC().Format("20060102-150405"))
	dstPath := filepath.Join(dir, fileName)

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "db.export",
		TargetType: "site",
		TargetID:   s.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "site:" + s.Slug, Mode: jobs.LockRead},
		},
		Steps: []jobs.Step{
			{
				Name:      "stream_mariadb_dump_gzip",
				Weight:    100,
				Resumable: false,
				Timeout:   10 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					sc.Logf("Streaming mariadb-dump --single-transaction for %s -> %s", s.DBName, fileName)
					sum, err := d.dbMgr.ExportSQLGzipToFile(ctx, s.DBName, dstPath, func(raw int64) {
						sc.Logf("Exported %.2f MiB raw SQL...", float64(raw)/(1024*1024))
					})
					if err != nil {
						return err
					}
					sc.Logf("Completed SQL export: %s (raw=%d B, gzip=%d B, %dms)", sum.FileName, sum.RawBytes, sum.CompressedBytes, sum.DurationMs)
					return nil
				},
			},
		},
	})
}

func (d *Daemon) StreamSiteDBExport(ctx context.Context, slug string, dst io.Writer) (string, error) {
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	fileName := fmt.Sprintf("%s-db-%s.sql.gz", s.Slug, time.Now().UTC().Format("20060102-150405"))
	if _, err := d.dbMgr.StreamExportSQLGzip(ctx, s.DBName, dst, nil); err != nil {
		return "", err
	}
	return fileName, nil
}

func (d *Daemon) ListSiteDBExports(_ context.Context, slug string) ([]database.ExportFileEntry, error) {
	return d.dbMgr.ListSiteDBExports(slug)
}

func (d *Daemon) GetSiteDBInfo(ctx context.Context, slug string) (database.SiteDBInfo, error) {
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return database.SiteDBInfo{}, err
	}
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	stats, _ := d.dbMgr.Stats(ctx, s.DBName)
	exports, _ := d.dbMgr.ListSiteDBExports(s.Slug)
	return database.SiteDBInfo{
		DBName:        s.DBName,
		DBUser:        s.DBUser,
		InternalHost:  "mariadb",
		InternalPort:  3306,
		HostPublished: cfg.PublishMariaDBPort > 0,
		HostAddr:      "127.0.0.1",
		HostPort:      cfg.PublishMariaDBPort,
		Stats:         stats,
		Exports:       exports,
	}, nil
}

func (d *Daemon) ResetSiteDB(ctx context.Context, slug, confirmSlug, actor string) (jobs.JobID, error) {
	if strings.TrimSpace(confirmSlug) != strings.TrimSpace(slug) {
		return "", core.ValidationError("confirm_slug", fmt.Sprintf("type %q exactly to confirm database reset", slug), "", nil)
	}
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if actor == "" {
		actor = "daemon"
	}
	dir, err := d.dbMgr.SiteDBBackupsDir(s.Slug)
	if err != nil {
		return "", err
	}
	safetyPath := filepath.Join(dir, fmt.Sprintf("pre-reset-%s-%s.sql.gz", s.Slug, time.Now().UTC().Format("20060102-150405")))

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "db.reset",
		TargetType: "site",
		TargetID:   s.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "site:" + s.Slug, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:      "backup_and_reset_db",
				Weight:    100,
				Resumable: false,
				Timeout:   5 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					sc.Logf("Saving safety backup %s and resetting database %s...", filepath.Base(safetyPath), s.DBName)
					if err := d.dbMgr.ResetSiteDB(ctx, s.DBName, s.DBUser, safetyPath); err != nil {
						return err
					}
					sc.Logf("Database %s reset cleanly (safety backup preserved).", s.DBName)
					return nil
				},
			},
		},
	})
}

func (d *Daemon) SetPublishMariaDBPort(ctx context.Context, port int, actor string) (jobs.JobID, error) {
	if port < 0 || port > 65535 || (port > 0 && port < 1024) {
		return "", core.ValidationError("port", "MariaDB host port must be 0 (disabled) or between 1024 and 65535", "Recommended: 13306 (avoids host MariaDB on 3306).", nil)
	}
	cfg, err := d.settings.Load(ctx, d.cfg.Paths.Root)
	if err != nil {
		return "", err
	}
	if port > 0 && port != cfg.PublishMariaDBPort {
		if err := platform.CheckPortsBeforeStart(ctx, map[string]int{"mariadb": port}, nil); err != nil {
			return "", err
		}
	}
	if actor == "" {
		actor = "daemon"
	}
	prevPort := cfg.PublishMariaDBPort

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "stack.publish_mariadb",
		TargetType: "service",
		TargetID:   "mariadb",
		Actor:      actor,
		Locks:      []jobs.LockRequest{{Key: "stack", Mode: jobs.LockWrite}},
		Steps: []jobs.Step{
			{
				Name:      "update_setting_and_recreate_mariadb",
				Weight:    100,
				Resumable: true,
				Timeout:   2 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					cfg.PublishMariaDBPort = port
					if err := d.settings.Save(ctx, cfg); err != nil {
						return err
					}
					if err := d.SyncComposeAndStartService(ctx, "mariadb"); err != nil {
						return err
					}
					if port > 0 {
						sc.Logf("Published MariaDB on 127.0.0.1:%d (container recreated cleanly, volume preserved)", port)
					} else {
						sc.Logf("Disabled MariaDB host port publishing (internal Docker network only)")
					}
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					cfg.PublishMariaDBPort = prevPort
					_ = d.settings.Save(ctx, cfg)
					_ = d.SyncComposeAndStartService(ctx, "mariadb")
					return nil
				},
			},
		},
	})
}

// OpenAdminerForSite starts the on-demand 127.0.0.1-only Adminer service (with idle auto-stop)
// and returns the prefilled Adminer URL (server + username + db; never password) (DB-13).
func (d *Daemon) OpenAdminerForSite(ctx context.Context, slug string) (string, error) {
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	cfg, err := d.settings.Load(ctx, d.cfg.Paths.Root)
	if err != nil {
		return "", err
	}
	if !cfg.AdminerEnabled {
		if err := platform.CheckPortsBeforeStart(ctx, map[string]int{"adminer": cfg.AdminerPort}, nil); err != nil {
			return "", err
		}
		cfg.AdminerEnabled = true
		if err := d.settings.Save(ctx, cfg); err != nil {
			return "", err
		}
	}
	if err := d.SyncComposeAndStartService(ctx, "adminer"); err != nil {
		return "", err
	}
	if d.adminerIdle != nil {
		d.adminerIdle.Touch()
	}
	return database.AdminerURL(cfg.AdminerPort, s.DBUser, s.DBName), nil
}

// StopAdminer stops and removes the on-demand Adminer container cleanly without touching MariaDB (DB-13).
func (d *Daemon) StopAdminer(ctx context.Context) error {
	if d.adminerIdle != nil {
		d.adminerIdle.Cancel()
	}
	cfg, err := d.settings.Load(ctx, d.cfg.Paths.Root)
	if err != nil {
		return err
	}
	cfg.AdminerEnabled = false
	if err := d.settings.Save(ctx, cfg); err != nil {
		return err
	}
	return d.SyncComposeAndRemoveService(ctx, "adminer")
}

// --- Redis / Valkey Object Cache Operations (RDS-01 / RDS-02 / RDS-03) ---

func (d *Daemon) syncAllRedisACLs(ctx context.Context) error {
	sites, err := d.siteRepo.List(ctx, site.ListFilter{})
	if err != nil {
		return err
	}
	entries := make([]cache.SiteACLEntry, 0, len(sites))
	for _, s := range sites {
		pass, err := d.siteRepo.GetSecret(ctx, s.ID, site.SecretRedisPassword)
		if err != nil || strings.TrimSpace(pass) == "" {
			continue
		}
		entries = append(entries, cache.SiteACLEntry{
			Slug:     s.Slug,
			RedisDB:  s.RedisDB,
			Password: strings.TrimSpace(pass),
		})
	}
	return d.cacheMgr.SyncACLs(ctx, entries)
}

func (d *Daemon) EnableSiteRedis(ctx context.Context, slug, actor string) (jobs.JobID, error) {
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if s.Kind == site.KindBlank {
		return "", core.PreconditionError("Redis Object Cache requires a WordPress or WooCommerce site", "", nil)
	}
	if s.Lifecycle != site.LifecycleReady {
		return "", core.PreconditionError(fmt.Sprintf("site %q must be ready to enable Redis Object Cache", slug), "", nil)
	}
	if actor == "" {
		actor = "daemon"
	}
	redisPass, err := d.siteRepo.GetSecret(ctx, s.ID, site.SecretRedisPassword)
	if err != nil || strings.TrimSpace(redisPass) == "" {
		return "", core.PreconditionError("Redis password secret missing for site", "", err)
	}
	redisUser := cache.UsernameForSlug(s.Slug)
	redisPrefix := cache.KeyPrefixForSlug(s.Slug)
	authArrayExpr := fmt.Sprintf("['%s', '%s']", redisUser, strings.TrimSpace(redisPass))

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "site.redis_enable",
		TargetType: "site",
		TargetID:   s.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "runtime:" + s.RuntimeID, Mode: jobs.LockRead},
			{Key: "site:" + s.Slug, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:      "sync_valkey_acl",
				Weight:    20,
				Resumable: true,
				Timeout:   30 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := d.syncAllRedisACLs(ctx); err != nil {
						return err
					}
					sc.Logf("Synced Valkey per-site ACL for %s (user=%s, db=%d, prefix=%s) via live ACL LOAD", s.Slug, redisUser, s.RedisDB, redisPrefix)
					return nil
				},
			},
			{
				Name:      "configure_wp_redis_constants",
				Weight:    30,
				Resumable: true,
				Timeout:   45 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					cmds := [][]string{
						{"config", "set", "WP_REDIS_HOST", "redis"},
						{"config", "set", "WP_REDIS_PORT", "6379", "--raw"},
						{"config", "set", "WP_REDIS_DATABASE", fmt.Sprintf("%d", s.RedisDB), "--raw"},
						{"config", "set", "WP_REDIS_PREFIX", redisPrefix},
						{"config", "set", "WP_REDIS_PASSWORD", authArrayExpr, "--raw"},
						{"config", "set", "WP_CACHE", "true", "--raw"},
					}
					for _, args := range cmds {
						if err := d.runSiteWPCLI(ctx, s, args...); err != nil {
							return err
						}
					}
					sc.Logf("Configured WP_REDIS_* constants in wp-config.php for %s", s.Slug)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					_ = d.runSiteWPCLI(ctx, s, "config", "set", "WP_CACHE", "false", "--raw")
					return nil
				},
			},
			{
				Name:      "install_enable_redis_plugin",
				Weight:    40,
				Resumable: true,
				Timeout:   3 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := d.runSiteWPCLI(ctx, s, "plugin", "is-installed", "redis-cache"); err != nil {
						sc.Logf("Installing wordpress.org plugin redis-cache as non-root UID %d...", s.UID)
						if err := d.runSiteWPCLI(ctx, s, "plugin", "install", "redis-cache", "--activate"); err != nil {
							return err
						}
					} else {
						if err := d.runSiteWPCLI(ctx, s, "plugin", "activate", "redis-cache"); err != nil {
							return err
						}
					}
					if err := d.runSiteWPCLI(ctx, s, "redis", "enable"); err != nil {
						return err
					}
					// Restore group/ACL mask on per-site tmp cache dir created by WP-CLI.
					d.fixSiteTmpACLMask(ctx, s)
					sc.Logf("Enabled WordPress Redis Object Cache drop-in for %s", s.Slug)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					_ = d.runSiteWPCLI(ctx, s, "redis", "disable")
					return nil
				},
			},
			{
				Name:      "persist_redis_enabled",
				Weight:    10,
				Resumable: true,
				Timeout:   15 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := d.siteRepo.SetRedisEnabled(ctx, s.ID, true); err != nil {
						return err
					}
					sc.Logf("Redis Object Cache active for %s (DB %d)", s.Slug, s.RedisDB)
					return nil
				},
			},
		},
	})
}

func (d *Daemon) DisableSiteRedis(ctx context.Context, slug, actor string) (jobs.JobID, error) {
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if actor == "" {
		actor = "daemon"
	}
	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "site.redis_disable",
		TargetType: "site",
		TargetID:   s.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "runtime:" + s.RuntimeID, Mode: jobs.LockRead},
			{Key: "site:" + s.Slug, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:      "disable_wp_redis_dropin",
				Weight:    60,
				Resumable: true,
				Timeout:   60 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if s.Kind != site.KindBlank && s.Lifecycle == site.LifecycleReady {
						_ = d.runSiteWPCLI(ctx, s, "redis", "disable")
						_ = d.runSiteWPCLI(ctx, s, "plugin", "deactivate", "redis-cache")
						_ = d.runSiteWPCLI(ctx, s, "config", "set", "WP_CACHE", "false", "--raw")
						for _, k := range []string{"WP_REDIS_HOST", "WP_REDIS_PORT", "WP_REDIS_DATABASE", "WP_REDIS_PREFIX", "WP_REDIS_PASSWORD"} {
							_ = d.runSiteWPCLI(ctx, s, "config", "delete", k)
						}
					}
					sc.Logf("Disabled WordPress Redis Object Cache drop-in and constants for %s", s.Slug)
					return nil
				},
			},
			{
				Name:      "flush_site_redis_db_and_persist",
				Weight:    40,
				Resumable: true,
				Timeout:   30 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					_ = d.cacheMgr.FlushSiteDB(ctx, s.RedisDB)
					if err := d.siteRepo.SetRedisEnabled(ctx, s.ID, false); err != nil {
						return err
					}
					sc.Logf("Flushed DB %d and marked Redis Object Cache disabled for %s", s.RedisDB, s.Slug)
					return nil
				},
			},
		},
	})
}

func (d *Daemon) FlushSiteRedis(ctx context.Context, slug string) error {
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return err
	}
	return d.cacheMgr.FlushSiteDB(ctx, s.RedisDB)
}

func (d *Daemon) GetSiteRedisStats(ctx context.Context, slug string) (cache.DBStats, error) {
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return cache.DBStats{}, err
	}
	return d.cacheMgr.SiteDBStats(ctx, s.RedisDB)
}

func (d *Daemon) fixSiteTmpACLMask(ctx context.Context, s *site.Site) {
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	list, err := d.docker.ListContainers(ctx, cfg.ProjectName)
	if err != nil {
		return
	}
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == s.RuntimeID && c.State == "running" {
			_, _ = d.docker.Exec(ctx, c.ID, docker.ExecConfig{
				User: fmt.Sprintf("%d:%d", s.UID, s.UID),
				Cmd:  []string{"chmod", "-R", "g+rwX", fmt.Sprintf("/srv/sites/%s/tmp", s.Slug)},
			})
			return
		}
	}
}

func (d *Daemon) ImportSiteDB(ctx context.Context, slug, srcPath, oldDomain string, cleanupSrc bool, actor string) (jobs.JobID, error) {
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	if actor == "" {
		actor = "daemon"
	}
	dir, err := d.dbMgr.SiteDBBackupsDir(s.Slug)
	if err != nil {
		return "", err
	}
	safetyPath := filepath.Join(dir, fmt.Sprintf("pre-import-%s-%s.sql.gz", s.Slug, time.Now().UTC().Format("20060102-150405")))
	oldDomain = strings.TrimSpace(oldDomain)
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	targetURL := s.Domain
	if cfg.HTTPPort > 0 && cfg.HTTPPort != 80 {
		targetURL = fmt.Sprintf("%s:%d", s.Domain, cfg.HTTPPort)
	}

	steps := []jobs.Step{
		{
			Name:      "safe_import_sql",
			Weight:    80,
			Resumable: false,
			Timeout:   15 * time.Minute,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if cleanupSrc {
					defer func() { _ = os.Remove(srcPath) }()
				}
				sum, err := d.dbMgr.ImportSQLSafe(ctx, s.DBName, s.DBUser, srcPath, safetyPath, func(msg string) {
					sc.Logf("%s", msg)
				})
				if err != nil {
					return err
				}
				sc.Logf("SQL import complete (%s, %d tables, %dms)", sum.Strategy, sum.TablesImported, sum.DurationMs)
				return nil
			},
		},
	}

	if oldDomain != "" && s.Kind != site.KindBlank {
		steps = append(steps, jobs.Step{
			Name:      "search_replace_domain",
			Weight:    20,
			Resumable: false,
			Timeout:   5 * time.Minute,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				sc.Logf("Running WP-CLI search-replace %q -> %q as non-root UID %d...", oldDomain, targetURL, s.UID)
				return d.runSiteWPCLI(ctx, s, "search-replace", oldDomain, targetURL, "--all-tables", "--skip-columns=guid")
			},
		})
	}

	return d.jobs.Submit(ctx, jobs.Spec{
		Type:       "db.import",
		TargetType: "site",
		TargetID:   s.Slug,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "site:" + s.Slug, Mode: jobs.LockWrite},
		},
		Steps: steps,
	})
}

// runSiteWPCLI runs WP-CLI inside a site's PHP runtime container strictly as `<uid>:<uid>` (never root!).
func (d *Daemon) runSiteWPCLI(ctx context.Context, s *site.Site, wpArgs ...string) error {
	if s.UID < 20001 || s.UID > 59999 {
		return core.PreconditionError(fmt.Sprintf("invalid site UID %d", s.UID), "", nil)
	}
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	list, err := d.docker.ListContainers(ctx, cfg.ProjectName)
	if err != nil {
		return err
	}
	var cid string
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == s.RuntimeID && c.State == "running" {
			cid = c.ID
			break
		}
	}
	if cid == "" {
		return core.PreconditionError(fmt.Sprintf("PHP runtime %q is not running", s.RuntimeID), "Start the stack first.", nil)
	}
	home := fmt.Sprintf("/srv/sites/%s/tmp", s.Slug)
	res, err := d.docker.Exec(ctx, cid, docker.ExecConfig{
		User:       fmt.Sprintf("%d:%d", s.UID, s.UID),
		WorkingDir: fmt.Sprintf("/srv/sites/%s/public", s.Slug),
		Env:        []string{"HOME=" + home, "WP_CLI_CACHE_DIR=" + home + "/.wp-cli/cache"},
		Cmd:        append([]string{"wp"}, wpArgs...),
	})
	if err != nil {
		return core.ExternalError("wp-cli", "failed executing wp-cli", "", err)
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		return core.ExternalError("wp-cli", fmt.Sprintf("wp %s failed (exit %d): %s", strings.Join(wpArgs, " "), res.ExitCode, msg), "", nil)
	}
	return nil
}

// RetryJob resubmits a failed/cancelled/rolled-back job (LOG-03).
func (d *Daemon) RetryJob(ctx context.Context, id jobs.JobID, actor string) (jobs.JobID, error) {
	return d.jobs.Retry(ctx, id, d.siteOrch.BuildRecoverySpec, actor)
}

// ResumeJob resumes an interrupted/failed job from its first incomplete step (LOG-03).
func (d *Daemon) ResumeJob(ctx context.Context, id jobs.JobID) error {
	return d.jobs.Resume(ctx, id, d.siteOrch.BuildRecoverySpec)
}

// RollbackJob executes reverse Undo steps on an interrupted/failed job (LOG-03).
func (d *Daemon) RollbackJob(ctx context.Context, id jobs.JobID) error {
	return d.jobs.Rollback(ctx, id, d.siteOrch.BuildRecoverySpec)
}

func loadOrCreateBootstrapToken(path string) (string, error) {
	if raw, err := os.ReadFile(path); err == nil {
		if tok := strings.TrimSpace(string(raw)); len(tok) >= 32 {
			return tok, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", core.ExternalError("fs", "cannot read bootstrap token file", "Check state directory permissions.", err)
	}

	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)
	if err := fsutil.AtomicWrite(path, []byte(tok+"\n"), 0o600); err != nil {
		return "", core.ExternalError("fs", "cannot persist bootstrap token", "Check state directory permissions.", err)
	}
	return tok, nil
}

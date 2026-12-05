package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/api"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/platform"
	"github.com/accnet/woodev/internal/store"
	"github.com/accnet/woodev/internal/web"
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
	cfg    DaemonConfig
	logger *slog.Logger
	lock   *InstanceLock
	store  *store.Store
	bus    *events.Bus
	locks  *jobs.LockManager
	jobs   *jobs.Engine
	docker *docker.Client
	web    *web.Server
	api    *api.Server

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

	// 4. Event bus + Jobs engine + startup recovery
	bus := events.NewBus(cfg.Logger, 128)
	lockMgr := jobs.NewLockManager()
	eng := jobs.NewEngine(st, bus, cfg.Logger, 4, lockMgr)
	if _, recErr := eng.RecoverOnStartup(ctx, nil); recErr != nil {
		cfg.Logger.Warn("job startup recovery reported error", slog.Any("err", recErr))
	}

	// 5. Docker client (best-effort; daemon can still serve onboarding/doctor when Docker is down)
	dock := docker.NewClient("")

	// 6. Web panel server (127.0.0.1:<port>)
	webSrv := web.NewServer(cfg.Port, tok, cfg.Logger)
	webSrv.Bus = bus
	webSrv.Jobs = eng
	webSrv.Version = cfg.Version
	if cfg.DevRoutes {
		webSrv.RegisterDevRoutes()
	}

	d := &Daemon{
		cfg:    cfg,
		logger: cfg.Logger,
		lock:   lock,
		store:  st,
		bus:    bus,
		locks:  lockMgr,
		jobs:   eng,
		docker: dock,
		web:    webSrv,
	}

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
	rows, err := d.store.Reader().QueryContext(ctx, `SELECT lifecycle, COUNT(*) FROM sites GROUP BY lifecycle`)
	if err == nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var lc string
			var cnt int
			if scanErr := rows.Scan(&lc, &cnt); scanErr == nil {
				sitesSummary.Total += cnt
				switch lc {
				case "ready":
					sitesSummary.Ready += cnt
				case "disabled":
					sitesSummary.Disabled += cnt
				case "failed":
					sitesSummary.Error += cnt
				}
			}
		}
	}

	stackHealth := "not_initialized"
	if initialized {
		if dockerOK {
			stackHealth = "unknown"
		} else {
			stackHealth = "docker_unavailable"
		}
	}

	return api.StatusResponse{
		Initialized:     initialized,
		DockerReachable: dockerOK,
		StackHealth:     stackHealth,
		Services:        []api.ServiceSummary{},
		SitesSummary:    sitesSummary,
		ActiveJobs:      activeJobs,
		PID:             os.Getpid(),
		PanelURL:        d.PanelURL(),
		Workspace:       d.cfg.Paths.Root,
	}, nil
}

func (d *Daemon) Doctor(ctx context.Context) platform.PreflightReport {
	return platform.RunPreflight(ctx, d.cfg.Paths.Root, d.docker, docker.NewComposeRunner())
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

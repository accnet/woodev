package site

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/webserver"
)

// DBProvisioner provisions, exports, and drops per-site MariaDB databases (DB-01).
type DBProvisioner interface {
	ProvisionSiteDB(ctx context.Context, dbName, dbUser, dbPassword string) error
	DropSiteDB(ctx context.Context, dbName, dbUser string) error
	ExportSQLGzip(ctx context.Context, dbName, destPath string) error
}

// PoolApplier applies and removes PHP-FPM site pools (RT-03).
type PoolApplier interface {
	ApplyPool(ctx context.Context, spec runtime.PoolSpec) error
	RemovePool(ctx context.Context, runtimeID, slug string) error
}

// VhostApplier applies and removes Nginx site vhosts (WEB-02).
type VhostApplier interface {
	ApplyVhost(ctx context.Context, spec webserver.VhostSpec) error
	RemoveVhost(ctx context.Context, slug string) error
}

// AliasSyncer keeps Nginx's Docker network aliases synchronized with active site domains (DNS-01).
type AliasSyncer interface {
	SyncNginxAliases(ctx context.Context, domains []string) error
}

// WPInstallOptions supplies normalized WordPress/WooCommerce installation parameters to WP-01/WP-02.
type WPInstallOptions struct {
	AdminUser  string
	AdminPass  string
	AdminEmail string
	DBPassword string
	HTTPPort   int
	HTTPSPort  int
	WPDebug    bool
}

// WordPressInstaller installs WordPress (and optional WooCommerce) into a provisioned site (WP-01/WP-02).
type WordPressInstaller interface {
	Install(ctx context.Context, s Site, opts WPInstallOptions, sc *jobs.StepContext) error
}

// WPConfigManager reads and updates wp-config.php constants via WP-CLI `wp config set` (WP-02).
type WPConfigManager interface {
	GetWPConfig(ctx context.Context, s Site) (WPConfigState, error)
	SetWPConfig(ctx context.Context, s Site, desired WPConfigState) (WPConfigState, error)
}

// RuntimeConfig holds live workspace settings read at job submission time.
type RuntimeConfig struct {
	DefaultSuffix  string
	DefaultRuntime string
	HTTPPort       int
	HTTPSPort      int
}

// ConfigProvider reads current runtime settings for site orchestration.
type ConfigProvider func(ctx context.Context) RuntimeConfig

// CreateJobParams is persisted in jobs.params_json so interrupted site.create jobs can resume or roll back across restarts.
type CreateJobParams struct {
	Request   CreateRequest `json:"request"`
	Domain    string        `json:"domain"`
	HTTPPort  int           `json:"http_port"`
	HTTPSPort int           `json:"https_port"`
	Suffix    string        `json:"suffix"`
	Runtime   string        `json:"runtime"`
}

// OrchestratorConfig wires all subsystems required by site lifecycle jobs (SITE-03).
type OrchestratorConfig struct {
	Paths          core.Paths
	Project        string
	Repo           *Repository
	Jobs           *jobs.Engine
	Bus            *events.Bus
	Docker         docker.Engine
	DB             DBProvisioner
	Pools          PoolApplier
	Web            VhostApplier
	DNS            AliasSyncer
	WP             WordPressInstaller
	WPConfig       WPConfigManager
	StatusAgg      *StatusAggregator
	ConfigProvider ConfigProvider
	SiteMountDirs  func(ctx context.Context, siteID string) []string
	Logger         *slog.Logger

	// SkipHealthProbe disables the HTTP loopback probe in unit tests without live Nginx.
	SkipHealthProbe bool
	// FaultHook, if non-nil (tests only), is invoked before executing each step and can return an injected error.
	FaultHook func(stepName string) error
	// NonResumableSteps, if true (tests only), marks steps non-resumable so RecoverOnStartup exercises rollback.
	NonResumableSteps bool
}

// Orchestrator implements site.Service using the persistent step-based Job Engine (SITE-03).
type Orchestrator struct {
	cfg OrchestratorConfig
}

// NewOrchestrator constructs a site lifecycle orchestrator.
func NewOrchestrator(cfg OrchestratorConfig) *Orchestrator {
	if strings.TrimSpace(cfg.Project) == "" {
		cfg.Project = "woodev"
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.ConfigProvider == nil {
		cfg.ConfigProvider = func(context.Context) RuntimeConfig {
			return RuntimeConfig{
				DefaultSuffix:  ".localhost",
				DefaultRuntime: "php-8.3",
				HTTPPort:       8080,
				HTTPSPort:      8443,
			}
		}
	}
	return &Orchestrator{cfg: cfg}
}

// SetWordPressInstaller attaches the WordPress/WooCommerce installer (WP-01/WP-02).
func (o *Orchestrator) SetWordPressInstaller(wp WordPressInstaller) {
	o.cfg.WP = wp
}

// Create validates input synchronously and submits a resumable, reversible `site.create` job.
func (o *Orchestrator) Create(ctx context.Context, raw CreateRequest, actor string) (jobs.JobID, string, error) {
	rcfg := o.cfg.ConfigProvider(ctx)
	req, domain, err := NormalizeCreateRequest(raw, rcfg.DefaultSuffix, rcfg.DefaultRuntime)
	if err != nil {
		return "", "", err
	}

	// Fast-path conflict check before submitting job (SQLite tx still guarantees atomic uniqueness under races).
	if _, err := o.cfg.Repo.GetBySlug(ctx, req.Slug); err == nil {
		return "", "", core.ConflictError(
			fmt.Sprintf("a site with slug %q already exists", req.Slug),
			"Choose a different site name or slug.",
			nil,
		)
	}
	if existing, err := o.cfg.Repo.List(ctx, ListFilter{}); err == nil {
		for _, s := range existing {
			if strings.EqualFold(s.Domain, domain) {
				return "", "", core.ConflictError(
					fmt.Sprintf("domain %q is already assigned to site %q", domain, s.Slug),
					"Choose a different site name or domain suffix.",
					nil,
				)
			}
		}
	}

	if actor == "" {
		actor = "daemon"
	}
	params := CreateJobParams{
		Request:   req,
		Domain:    domain,
		HTTPPort:  rcfg.HTTPPort,
		HTTPSPort: rcfg.HTTPSPort,
		Suffix:    rcfg.DefaultSuffix,
		Runtime:   req.RuntimeID,
	}
	spec, err := o.buildCreateSpec(params, actor)
	if err != nil {
		return "", "", err
	}
	id, err := o.cfg.Jobs.Submit(ctx, spec)
	if err != nil {
		return "", "", err
	}
	return id, req.Slug, nil
}

// BuildRecoverySpec reconstructs executable step handlers for interrupted site jobs on daemon startup.
func (o *Orchestrator) BuildRecoverySpec(j jobs.Job) (jobs.Spec, bool) {
	switch j.Type {
	case "site.create":
		var params CreateJobParams
		if err := json.Unmarshal([]byte(j.ParamsJSON), &params); err != nil {
			return jobs.Spec{}, false
		}
		spec, err := o.buildCreateSpec(params, "daemon")
		if err != nil {
			return jobs.Spec{}, false
		}
		return spec, true
	case "site.disable":
		var params toggleJobParams
		if err := json.Unmarshal([]byte(j.ParamsJSON), &params); err != nil {
			return jobs.Spec{}, false
		}
		spec, err := o.buildDisableSpec(params, "daemon")
		if err != nil {
			return jobs.Spec{}, false
		}
		return spec, true
	case "site.enable":
		var params toggleJobParams
		if err := json.Unmarshal([]byte(j.ParamsJSON), &params); err != nil {
			return jobs.Spec{}, false
		}
		spec, err := o.buildEnableSpec(params, "daemon")
		if err != nil {
			return jobs.Spec{}, false
		}
		return spec, true
	case "site.delete":
		var params deleteJobParams
		if err := json.Unmarshal([]byte(j.ParamsJSON), &params); err != nil {
			return jobs.Spec{}, false
		}
		spec, err := o.buildDeleteSpec(params, "daemon")
		if err != nil {
			return jobs.Spec{}, false
		}
		return spec, true
	default:
		return jobs.Spec{}, false
	}
}

func (o *Orchestrator) buildCreateSpec(params CreateJobParams, actor string) (jobs.Spec, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return jobs.Spec{}, err
	}
	slug := params.Request.Slug
	resumable := !o.cfg.NonResumableSteps

	checkFault := func(step string) error {
		if o.cfg.FaultHook != nil {
			return o.cfg.FaultHook(step)
		}
		return nil
	}

	steps := []jobs.Step{
		{
			Name:      StepValidateAndAllocate,
			Weight:    10,
			Resumable: resumable,
			Timeout:   30 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepValidateAndAllocate); err != nil {
					return err
				}
				// Idempotent on resume: reuse existing provisioning record if already allocated before a crash.
				if existing, err := o.cfg.Repo.GetBySlug(ctx, slug); err == nil && existing.Lifecycle == LifecycleProvisioning {
					sc.Logf("Reusing existing provisioning allocation for %s (uid=%d, db=%s)", slug, existing.UID, existing.DBName)
					return nil
				}
				s, _, err := o.cfg.Repo.AllocateAndInsert(ctx, params.Request, params.Suffix, params.Runtime)
				if err != nil {
					return err
				}
				sc.Logf("Allocated site %s (id=%s, uid=%d, db=%s, redis_db=%d)", s.Slug, s.ID, s.UID, s.DBName, s.RedisDB)
				o.publishSiteEvent(s.Slug, string(LifecycleProvisioning))
				return nil
			},
			Undo: func(ctx context.Context, sc *jobs.StepContext) error {
				s, err := o.cfg.Repo.GetBySlug(ctx, slug)
				if err != nil {
					return nil // already cleaned or never allocated
				}
				sc.Logf("Releasing site registry record and allocations for %s (id=%s)", slug, s.ID)
				if err := o.cfg.Repo.ReleaseAndDelete(ctx, s.ID); err != nil {
					return err
				}
				o.publishSiteEvent(slug, "deleted")
				return nil
			},
		},
		{
			Name:      StepCreateFilesystem,
			Weight:    15,
			Resumable: resumable,
			Timeout:   45 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepCreateFilesystem); err != nil {
					return err
				}
				s, err := o.cfg.Repo.GetBySlug(ctx, slug)
				if err != nil {
					return err
				}
				dir, err := PrepareSiteDir(ctx, o.cfg.Paths, s.Slug, s.UID)
				if err != nil {
					return err
				}
				if s.Kind == KindBlank {
					indexPath := filepath.Join(dir, "public", "index.php")
					if _, stErr := os.Stat(indexPath); errors.Is(stErr, os.ErrNotExist) {
						body := fmt.Sprintf("<?php\nheader('Content-Type: text/plain; charset=utf-8');\necho \"WooDev site: %s (PHP \" . PHP_VERSION . \")\\n\";\n", s.Slug)
						if wErr := fsutil.AtomicWrite(indexPath, []byte(body), 0o664); wErr != nil {
							return wErr
						}
					}
				}
				sc.Logf("Prepared site directory %s with ADR-004 ACLs (uid=%d)", dir, s.UID)
				return nil
			},
			Undo: func(ctx context.Context, sc *jobs.StepContext) error {
				rtID := params.Runtime
				if s, err := o.cfg.Repo.GetBySlug(ctx, slug); err == nil && s.RuntimeID != "" {
					rtID = s.RuntimeID
				}
				sc.Logf("Removing site directory sites/%s", slug)
				phpCID := o.findRunningContainer(ctx, rtID)
				return UnlockAndRemoveSiteDir(ctx, o.cfg.Paths, slug, o.cfg.Docker, phpCID)
			},
		},
		{
			Name:      StepProvisionDatabase,
			Weight:    15,
			Resumable: resumable,
			Timeout:   60 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepProvisionDatabase); err != nil {
					return err
				}
				if o.cfg.DB == nil {
					sc.Logf("Database provisioner disabled; skipping.")
					return nil
				}
				s, err := o.cfg.Repo.GetBySlug(ctx, slug)
				if err != nil {
					return err
				}
				if !s.HasDatabase() {
					sc.Logf("Blank PHP site configured without database; skipping MariaDB provisioning.")
					return nil
				}
				dbPass, err := o.cfg.Repo.GetSecret(ctx, s.ID, SecretDBPassword)
				if err != nil {
					return err
				}
				if err := o.cfg.DB.ProvisionSiteDB(ctx, s.DBName, s.DBUser, dbPass); err != nil {
					return err
				}
				sc.Logf("Provisioned MariaDB database %s and user %s", s.DBName, s.DBUser)
				return nil
			},
			Undo: func(ctx context.Context, sc *jobs.StepContext) error {
				if o.cfg.DB == nil {
					return nil
				}
				s, err := o.cfg.Repo.GetBySlug(ctx, slug)
				if err != nil || !s.HasDatabase() {
					return nil
				}
				sc.Logf("Dropping MariaDB database %s and user %s", s.DBName, s.DBUser)
				return o.cfg.DB.DropSiteDB(ctx, s.DBName, s.DBUser)
			},
		},
		{
			Name:      StepApplyFPMPool,
			Weight:    15,
			Resumable: resumable,
			Timeout:   60 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepApplyFPMPool); err != nil {
					return err
				}
				if o.cfg.Pools == nil {
					sc.Logf("FPM pool applier disabled; skipping.")
					return nil
				}
				s, err := o.cfg.Repo.GetBySlug(ctx, slug)
				if err != nil {
					return err
				}
				if err := o.cfg.Pools.ApplyPool(ctx, o.buildPoolSpec(ctx, s, s.RuntimeID)); err != nil {
					return err
				}
				sc.Logf("Applied PHP-FPM pool %s on %s (uid=%d)", s.Slug, s.RuntimeID, s.UID)
				return nil
			},
			Undo: func(ctx context.Context, sc *jobs.StepContext) error {
				if o.cfg.Pools == nil {
					return nil
				}
				rtID := params.Runtime
				if s, err := o.cfg.Repo.GetBySlug(ctx, slug); err == nil && s.RuntimeID != "" {
					rtID = s.RuntimeID
				}
				sc.Logf("Removing PHP-FPM pool %s from %s", slug, rtID)
				return o.cfg.Pools.RemovePool(ctx, rtID, slug)
			},
		},
		{
			Name:      StepApplyNginxVhost,
			Weight:    15,
			Resumable: resumable,
			Timeout:   60 * time.Second,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepApplyNginxVhost); err != nil {
					return err
				}
				s, err := o.cfg.Repo.GetBySlug(ctx, slug)
				if err != nil {
					return err
				}
				if o.cfg.Web != nil {
					if err := o.cfg.Web.ApplyVhost(ctx, webserver.VhostSpec{
						Slug:         s.Slug,
						Domain:       s.Domain,
						RuntimeID:    s.RuntimeID,
						HTTPPort:     params.HTTPPort,
						HTTPSPort:    params.HTTPSPort,
						HTTPSEnabled: s.HTTPSEnabled,
						Enabled:      true,
						GenericPHP:   s.Kind == KindBlank,
					}); err != nil {
						return err
					}
					sc.Logf("Applied Nginx vhost for %s", s.Domain)
				}
				if o.cfg.DNS != nil {
					domains := o.collectActiveDomains(ctx, s.Domain, "")
					if err := o.cfg.DNS.SyncNginxAliases(ctx, domains); err != nil {
						return err
					}
					sc.Logf("Synchronized %d Nginx Docker network aliases", len(domains))
				}
				return nil
			},
			Undo: func(ctx context.Context, sc *jobs.StepContext) error {
				var firstErr error
				if o.cfg.Web != nil {
					sc.Logf("Removing Nginx vhost for %s", slug)
					if err := o.cfg.Web.RemoveVhost(ctx, slug); err != nil {
						firstErr = err
					}
				}
				if o.cfg.DNS != nil {
					domains := o.collectActiveDomains(ctx, "", params.Domain)
					if err := o.cfg.DNS.SyncNginxAliases(ctx, domains); err != nil && firstErr == nil {
						firstErr = err
					}
				}
				return firstErr
			},
		},
	}

	if params.Request.Kind != KindBlank && o.cfg.WP != nil {
		steps = append(steps, jobs.Step{
			Name:      StepInstallWordPress,
			Weight:    20,
			Resumable: resumable,
			Timeout:   5 * time.Minute,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				if err := checkFault(StepInstallWordPress); err != nil {
					return err
				}
				s, err := o.cfg.Repo.GetBySlug(ctx, slug)
				if err != nil {
					return err
				}
				if !s.HasDatabase() {
					sc.Logf("Blank PHP site configured without database; skipping MariaDB provisioning.")
					return nil
				}
				dbPass, err := o.cfg.Repo.GetSecret(ctx, s.ID, SecretDBPassword)
				if err != nil {
					return err
				}
				adminUser, _ := o.cfg.Repo.GetSecret(ctx, s.ID, SecretWPAdminUser)
				if adminUser == "" {
					adminUser = params.Request.AdminUser
				}
				adminPass, err := o.cfg.Repo.GetSecret(ctx, s.ID, SecretWPAdminPassword)
				if err != nil {
					return err
				}
				return o.cfg.WP.Install(ctx, *s, WPInstallOptions{
					AdminUser:  adminUser,
					AdminPass:  adminPass,
					AdminEmail: params.Request.AdminEmail,
					DBPassword: dbPass,
					HTTPPort:   params.HTTPPort,
					HTTPSPort:  params.HTTPSPort,
					WPDebug:    params.Request.WPDebug,
				}, sc)
			},
			// WordPress files and DB tables are cleanly removed by StepCreateFilesystem & StepProvisionDatabase Undo.
		})
	}

	steps = append(steps, jobs.Step{
		Name:      StepVerifyHealth,
		Weight:    10,
		Resumable: resumable,
		Timeout:   30 * time.Second,
		Do: func(ctx context.Context, sc *jobs.StepContext) error {
			if err := checkFault(StepVerifyHealth); err != nil {
				return err
			}
			s, err := o.cfg.Repo.GetBySlug(ctx, slug)
			if err != nil {
				return err
			}
			if !o.cfg.SkipHealthProbe && params.HTTPPort > 0 {
				if err := probeSiteHTTP(ctx, params.HTTPPort, s.Domain); err != nil {
					return err
				}
				sc.Logf("Verified HTTP health for http://%s:%d/", s.Domain, params.HTTPPort)
			}
			if err := o.cfg.Repo.UpdateLifecycle(ctx, s.ID, LifecycleReady, ""); err != nil {
				return err
			}
			o.publishSiteEvent(s.Slug, string(LifecycleReady))
			return nil
		},
		Undo: func(ctx context.Context, sc *jobs.StepContext) error {
			s, err := o.cfg.Repo.GetBySlug(ctx, slug)
			if err != nil {
				return nil
			}
			_ = o.cfg.Repo.UpdateLifecycle(ctx, s.ID, LifecycleFailed, "rolled back")
			return nil
		},
	})

	return jobs.Spec{
		Type:       "site.create",
		TargetType: "site",
		TargetID:   slug,
		Actor:      actor,
		ParamsJSON: string(rawParams),
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "runtime:" + params.Runtime, Mode: jobs.LockRead},
			{Key: "site:" + slug, Mode: jobs.LockWrite},
		},
		Steps: steps,
	}, nil
}

// Get loads a site by slug (without exposing secrets), enriched with live StatusView when StatusAgg is wired.
func (o *Orchestrator) Get(ctx context.Context, slug string) (*Site, error) {
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if o.cfg.StatusAgg != nil {
		v := o.cfg.StatusAgg.EvaluateSite(ctx, *s)
		s.Status = &v
	}
	return s, nil
}

// List queries sites matching filter, enriched with live StatusView when StatusAgg is wired.
func (o *Orchestrator) List(ctx context.Context, filter ListFilter) ([]Site, error) {
	list, err := o.cfg.Repo.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	if o.cfg.StatusAgg != nil {
		list = o.cfg.StatusAgg.EnrichSites(ctx, list)
	}
	return list, nil
}

// RevealSecret loads a specific site secret and records a structured audit log entry (FR-08.4 / SITE-01).
func (o *Orchestrator) RevealSecret(ctx context.Context, slug string, kind SecretKind) (string, error) {
	switch kind {
	case SecretDBPassword, SecretWPAdminUser, SecretWPAdminPassword, SecretRedisPassword:
	default:
		return "", core.ValidationError("kind", fmt.Sprintf("unknown secret kind %q", kind), "Valid kinds: db_password, wp_admin_user, wp_admin_password, redis_password.", nil)
	}
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	val, err := o.cfg.Repo.GetSecret(ctx, s.ID, kind)
	if err != nil {
		return "", err
	}
	o.cfg.Logger.Info("site secret revealed",
		slog.String("op", "site.reveal_secret"),
		slog.String("site", slug),
		slog.String("kind", string(kind)),
	)
	return val, nil
}

// GetWPConfig reads a site's WP_DEBUG/WP_ENVIRONMENT_TYPE constants via WP-CLI (WP-02).
func (o *Orchestrator) GetWPConfig(ctx context.Context, slug string) (WPConfigState, error) {
	if o.cfg.WPConfig == nil {
		return WPConfigState{}, core.PreconditionError("WP config manager is not configured", "", nil)
	}
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return WPConfigState{}, err
	}
	return o.cfg.WPConfig.GetWPConfig(ctx, *s)
}

// SetWPConfig updates a site's WP_DEBUG/WP_ENVIRONMENT_TYPE constants via WP-CLI and syncs SQLite metadata (WP-02).
func (o *Orchestrator) SetWPConfig(ctx context.Context, slug string, desired WPConfigState) (WPConfigState, error) {
	if o.cfg.WPConfig == nil {
		return WPConfigState{}, core.PreconditionError("WP config manager is not configured", "", nil)
	}
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return WPConfigState{}, err
	}
	applied, err := o.cfg.WPConfig.SetWPConfig(ctx, *s, desired)
	if err != nil {
		return WPConfigState{}, err
	}
	_ = o.cfg.Repo.UpdateWPEnvType(ctx, s.ID, applied.WPEnvType)
	o.cfg.Logger.Info("updated wp-config constants",
		slog.String("op", "site.set_wp_config"),
		slog.String("site", slug),
		slog.Bool("wp_debug", applied.WPDebug),
		slog.Bool("wp_debug_log", applied.WPDebugLog),
		slog.Bool("wp_debug_display", applied.WPDebugDisplay),
		slog.String("wp_env_type", applied.WPEnvType),
	)
	return applied, nil
}

// FixPermissions repairs ADR-004 POSIX ACLs on both host and container sides for a site (FS-01 / SITE-06).
func (o *Orchestrator) FixPermissions(ctx context.Context, slug string) error {
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return err
	}
	phpCID := o.findRunningContainer(ctx, s.RuntimeID)
	if err := FixPermissions(ctx, o.cfg.Paths, s.Slug, s.UID, o.cfg.Docker, phpCID); err != nil {
		return err
	}
	o.cfg.Logger.Info("fixed site permissions",
		slog.String("op", "site.fix_permissions"),
		slog.String("site", slug),
		slog.Int("uid", s.UID),
	)
	return nil
}

// RefreshSitePool re-renders and reloads the site's PHP-FPM pool (e.g. after attaching/detaching external mounts).
func (o *Orchestrator) RefreshSitePool(ctx context.Context, slug string) error {
	if o.cfg.Pools == nil {
		return nil
	}
	s, err := o.cfg.Repo.GetBySlug(ctx, slug)
	if err != nil {
		return err
	}
	if !s.Enabled || s.Lifecycle == LifecycleDisabled {
		return nil
	}
	return o.cfg.Pools.ApplyPool(ctx, o.buildPoolSpec(ctx, s, s.RuntimeID))
}

// RefreshVhostAndAliases re-renders and reloads Nginx vhost & Docker network aliases for an existing site (SITE-21/TLS-02).
func (o *Orchestrator) RefreshVhostAndAliases(ctx context.Context, s *Site, excludeOldDomain string) error {
	return o.RefreshVhostWithOptions(ctx, s, excludeOldDomain, false)
}

// RefreshVhostWithOptions re-renders and reloads Nginx vhost with optional HTTP->HTTPS redirect (TLS-02).
func (o *Orchestrator) RefreshVhostWithOptions(ctx context.Context, s *Site, excludeOldDomain string, httpsRedirect bool) error {
	if s == nil {
		return nil
	}
	httpPort, httpsPort := 8080, 8443
	if o.cfg.ConfigProvider != nil {
		defs := o.cfg.ConfigProvider(ctx)
		if defs.HTTPPort > 0 {
			httpPort = defs.HTTPPort
		}
		if defs.HTTPSPort > 0 {
			httpsPort = defs.HTTPSPort
		}
	}
	if o.cfg.Web != nil {
		if err := o.cfg.Web.ApplyVhost(ctx, webserver.VhostSpec{
			Slug:          s.Slug,
			Name:          s.Name,
			Domain:        s.Domain,
			RuntimeID:     s.RuntimeID,
			HTTPPort:      httpPort,
			HTTPSPort:     httpsPort,
			HTTPSEnabled:  s.HTTPSEnabled,
			HTTPSRedirect: httpsRedirect,
			Enabled:       s.Enabled && s.Lifecycle != LifecycleDisabled,
			GenericPHP:    s.Kind == KindBlank,
		}); err != nil {
			return err
		}
	}
	if o.cfg.DNS != nil {
		domains := o.collectActiveDomains(ctx, s.Domain, excludeOldDomain)
		if err := o.cfg.DNS.SyncNginxAliases(ctx, domains); err != nil {
			return err
		}
	}
	return nil
}

func (o *Orchestrator) collectActiveDomains(ctx context.Context, includeDomain, excludeDomain string) []string {
	sites, err := o.cfg.Repo.List(ctx, ListFilter{})
	seen := make(map[string]bool)
	var domains []string
	add := func(d string) {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" || seen[d] {
			return
		}
		if excludeDomain != "" && strings.EqualFold(d, excludeDomain) {
			return
		}
		seen[d] = true
		domains = append(domains, d)
	}
	if err == nil {
		for _, s := range sites {
			if s.Lifecycle == LifecycleDisabled || s.Lifecycle == LifecycleDeleting {
				continue
			}
			add(s.Domain)
		}
	}
	add(includeDomain)
	return domains
}

func (o *Orchestrator) findRunningContainer(ctx context.Context, service string) string {
	if o.cfg.Docker == nil || strings.TrimSpace(service) == "" {
		return ""
	}
	list, err := o.cfg.Docker.ListContainers(ctx, o.cfg.Project)
	if err != nil {
		return ""
	}
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == service && c.State == "running" {
			return c.ID
		}
	}
	return ""
}

func (o *Orchestrator) publishSiteEvent(slug, lifecycle string) {
	if o.cfg.Bus == nil {
		return
	}
	o.cfg.Bus.Publish(events.Event{
		Topic:     events.TopicSites,
		Type:      events.EventSiteStatusChanged,
		Timestamp: time.Now().UTC(),
		Payload: map[string]any{
			"slug":      slug,
			"lifecycle": lifecycle,
		},
	})
}

func probeSiteHTTP(ctx context.Context, httpPort int, domain string) error {
	deadline := time.Now().Add(6 * time.Second)
	client := &http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	var lastErr error
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
		if err != nil {
			return err
		}
		req.Host = domain
		resp, err := client.Do(req)
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode < 500 && !strings.Contains(string(body), "WooDev: no site configured for this host") {
				return nil
			}
			lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, domain)
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			return core.ExternalError("site", fmt.Sprintf("site health probe failed for http://%s:%d/: %v", domain, httpPort, lastErr), "Check Nginx and PHP-FPM logs for this site.", lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// readSiteCustomINI reads sites/<slug>/conf/php/custom.ini if present so user overrides are validated & applied on pool render.
func (o *Orchestrator) readSiteCustomINI(slug string) string {
	if strings.TrimSpace(o.cfg.Paths.Root) == "" || strings.TrimSpace(slug) == "" {
		return ""
	}
	p := filepath.Join(o.cfg.Paths.SiteDir(slug), "conf", "php", "custom.ini")
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

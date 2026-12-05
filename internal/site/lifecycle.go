package site

import (
	"fmt"
	"strings"

	"github.com/accnet/woodev/internal/stack"
)

// Health represents the site's own observed health, separated from shared stack dependency warnings (SITE-02, FR-02.6).
type Health string

const (
	HealthOK          Health = "ok"
	HealthPoolMissing Health = "pool_missing"
	HealthHTTPError   Health = "http_error"
	HealthDisabled    Health = "disabled"
	HealthUnknown     Health = "unknown"
)

// StatusView combines Site Lifecycle, Site Health, and Shared Stack Dependency status without conflating them.
type StatusView struct {
	Lifecycle          Lifecycle `json:"lifecycle"`
	SiteHealth         Health    `json:"site_health"`
	DisplayLabel       string    `json:"display_label"`
	DisplayTone        string    `json:"display_tone"` // ok | info | warn | err | muted
	DependencyWarning  string    `json:"dependency_warning,omitempty"`
	SharedServiceState string    `json:"shared_service_state"` // healthy | degraded | stopped | docker_unavailable
}

// Canonical step names shared across orchestration jobs and UI step trackers (contracts/lifecycle.md).
const (
	StepValidateAndAllocate = "validate_and_allocate"
	StepCreateFilesystem    = "create_filesystem"
	StepProvisionDatabase   = "provision_database"
	StepApplyFPMPool        = "apply_fpm_pool"
	StepApplyNginxVhost     = "apply_nginx_vhost"
	StepInstallWordPress    = "install_wordpress"
	StepVerifyHealth        = "verify_health"

	StepMarkDeleting         = "mark_deleting"
	StepOptionalExportDB     = "optional_export_db"
	StepRemoveVhostAndAlias  = "remove_nginx_vhost_and_alias"
	StepRemoveFPMPool        = "remove_fpm_pool"
	StepDropDatabaseAndUser  = "drop_database_and_user"
	StepUnlinkExternalMounts = "unlink_external_mount_symlinks"
	StepSafeRemoveSiteDir    = "unlock_and_safe_remove_dir"
	StepReleaseAllocations   = "delete_registry_and_release_allocations"
)

// CanTransition validates allowed transitions in the Site Lifecycle State Machine (SITE-02).
func CanTransition(from, to Lifecycle) bool {
	if from == to {
		return true
	}
	switch from {
	case LifecycleProvisioning:
		return to == LifecycleReady || to == LifecycleFailed || to == LifecycleDeleting
	case LifecycleReady:
		return to == LifecycleDisabled || to == LifecycleDeleting || to == LifecycleFailed
	case LifecycleDisabled:
		return to == LifecycleReady || to == LifecycleDeleting
	case LifecycleFailed:
		return to == LifecycleDeleting || to == LifecycleProvisioning
	case LifecycleDeleting:
		return to == LifecycleFailed
	default:
		return false
	}
}

// ComputeStatusView cleanly separates site lifecycle/health from shared service dependency warnings (FR-02.6, SITE-10).
func ComputeStatusView(s Site, poolPresent, httpOK bool, snap stack.Snapshot) StatusView {
	view := StatusView{
		Lifecycle:          s.Lifecycle,
		SharedServiceState: snap.StackHealth,
	}
	if view.SharedServiceState == "" {
		view.SharedServiceState = "unknown"
	}

	// Evaluate shared service dependencies required by this site (nginx, site's PHP runtime, mariadb for wp/woo).
	if !snap.DockerReachable {
		view.DependencyWarning = "Docker daemon unavailable"
	} else if len(snap.Services) > 0 {
		svcMap := make(map[string]stack.ServiceStatus, len(snap.Services))
		for _, svc := range snap.Services {
			svcMap[svc.Name] = svc
		}
		var issues []string
		checkDep := func(name, friendly string) {
			if st, ok := svcMap[name]; ok {
				if st.Observed != "running" {
					issues = append(issues, fmt.Sprintf("%s stopped", friendly))
				} else if st.Health == "unhealthy" {
					issues = append(issues, fmt.Sprintf("%s unhealthy", friendly))
				}
			}
		}
		checkDep("nginx", "web server (nginx)")
		checkDep(s.RuntimeID, fmt.Sprintf("PHP runtime (%s)", s.RuntimeID))
		if s.Kind != KindBlank {
			checkDep("mariadb", "database service")
		}
		if s.RedisEnabled {
			checkDep("redis", "object cache (valkey)")
		}
		if len(issues) > 0 {
			view.DependencyWarning = "degraded: " + strings.Join(issues, "; ")
		}
	}

	// Never overwrite site lifecycle when the only issue is a stopped shared service!
	switch s.Lifecycle {
	case LifecycleProvisioning:
		view.SiteHealth = HealthUnknown
		view.DisplayLabel = "Provisioning"
		view.DisplayTone = "info"
	case LifecycleDeleting:
		view.SiteHealth = HealthUnknown
		view.DisplayLabel = "Deleting"
		view.DisplayTone = "warn"
	case LifecycleDisabled:
		view.SiteHealth = HealthDisabled
		view.DisplayLabel = "Disabled"
		view.DisplayTone = "muted"
	case LifecycleFailed:
		view.SiteHealth = HealthHTTPError
		view.DisplayLabel = "Error"
		view.DisplayTone = "err"
	case LifecycleReady:
		switch {
		case view.DependencyWarning != "":
			view.SiteHealth = HealthOK
			view.DisplayLabel = "Degraded"
			view.DisplayTone = "warn"
		case !poolPresent:
			view.SiteHealth = HealthPoolMissing
			view.DisplayLabel = "Pool missing"
			view.DisplayTone = "err"
		case !httpOK:
			view.SiteHealth = HealthHTTPError
			view.DisplayLabel = "HTTP error"
			view.DisplayTone = "err"
		default:
			view.SiteHealth = HealthOK
			view.DisplayLabel = "Ready"
			view.DisplayTone = "ok"
		}
	default:
		view.SiteHealth = HealthUnknown
		view.DisplayLabel = string(s.Lifecycle)
		view.DisplayTone = "muted"
	}

	return view
}

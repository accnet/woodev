package site

import (
	"context"
	"strings"

	"github.com/accnet/woodev/internal/jobs"
)

// Kind identifies the site template installed on creation.
type Kind string

const (
	KindWordPress   Kind = "wp"
	KindWooCommerce Kind = "woo"
	KindBlank       Kind = "blank"
)

// Lifecycle is the canonical site state machine shared by orchestration and UI (SITE-02, contracts/lifecycle.md).
type Lifecycle string

const (
	LifecycleProvisioning Lifecycle = "provisioning"
	LifecycleReady        Lifecycle = "ready"
	LifecycleDisabled     Lifecycle = "disabled"
	LifecycleFailed       Lifecycle = "failed"
	LifecycleDeleting     Lifecycle = "deleting"
)

// SecretKind enumerates sensitive site credentials persisted in site_secrets.
type SecretKind string

const (
	SecretDBPassword      SecretKind = "db_password"
	SecretWPAdminUser     SecretKind = "wp_admin_user"
	SecretWPAdminPassword SecretKind = "wp_admin_password"
	SecretRedisPassword   SecretKind = "redis_password"
)

// Site is the core aggregate for a local WordPress / WooCommerce / Blank website (SITE-01).
type Site struct {
	ID            string    `json:"id"`
	Slug          string    `json:"slug"`
	Name          string    `json:"name"`
	Domain        string    `json:"domain"`
	Kind          Kind      `json:"kind"`
	RuntimeID     string    `json:"runtime_id"`
	UID           int       `json:"uid"`
	DBName        string    `json:"db_name"`
	DBUser        string    `json:"db_user"`
	RedisDB       int       `json:"redis_db"`
	Enabled       bool      `json:"enabled"`
	HTTPSEnabled  bool      `json:"https_enabled"`
	XdebugEnabled bool      `json:"xdebug_enabled"`
	RedisEnabled  bool      `json:"redis_enabled"`
	WPVersion     string    `json:"wp_version"`
	WPEnvType     string    `json:"wp_env_type"`
	Lifecycle     Lifecycle   `json:"lifecycle"`
	LastError     string      `json:"last_error,omitempty"`
	Status        *StatusView `json:"status,omitempty"`
	CreatedAt     string      `json:"created_at"`
	UpdatedAt     string      `json:"updated_at"`
}

// HasDatabase returns true if the site has a managed MariaDB database allocated (false for blank --no-db sites, SITE-22).
func (s Site) HasDatabase() bool {
	return s.DBName != "" && !strings.HasPrefix(s.DBName, "none:")
}

// CreateRequest holds validated user input for creating a new website.
type CreateRequest struct {
	Name         string `json:"name"`
	Slug         string `json:"slug,omitempty"`
	DomainSuffix string `json:"domain_suffix,omitempty"` // ".localhost" (default) or ".test"
	Kind         Kind   `json:"kind,omitempty"`          // "wp" (default), "woo", "blank"
	RuntimeID    string `json:"runtime_id,omitempty"`    // e.g. "php-8.3"
	WPVersion    string `json:"wp_version,omitempty"`    // "latest" or semver
	AdminUser    string `json:"admin_user,omitempty"`    // default "admin"
	AdminEmail   string `json:"admin_email,omitempty"`   // default "admin@<domain>"
	WPDebug      bool   `json:"wp_debug"`
	SkipDB       bool   `json:"skip_db,omitempty"` // SITE-22: optional DB skip for KindBlank
}

// CloneRequest holds inputs for cloning an existing website (SITE-20).
type CloneRequest struct {
	SourceSlug   string `json:"source_slug"`
	NewName      string `json:"new_name"`
	NewSlug      string `json:"new_slug,omitempty"`
	DomainSuffix string `json:"domain_suffix,omitempty"`
}

// EditRequest holds inputs for editing a website's display name, domain, or WP_ENVIRONMENT_TYPE (SITE-21).
type EditRequest struct {
	Name      string `json:"name,omitempty"`
	Domain    string `json:"domain,omitempty"`
	WPEnvType string `json:"wp_env_type,omitempty"`
}

// ListFilter filters and sorts sites in Websites list and `/api/v1/sites`.
type ListFilter struct {
	Query     string
	Status    string // ready | disabled | failed | provisioning
	RuntimeID string
	SortBy    string // name | created_at | domain | runtime_id | lifecycle
	SortDir   string // asc | desc
}

// WPConfigState represents WordPress debug and environment constants managed via WP-CLI `wp config set` (WP-02).
type WPConfigState struct {
	WPDebug        bool   `json:"wp_debug"`
	WPDebugLog     bool   `json:"wp_debug_log"`
	WPDebugDisplay bool   `json:"wp_debug_display"`
	WPEnvType      string `json:"wp_env_type"` // local | development | staging | production
}

// Service is the application-layer contract consumed by UI, JSON API, and CLI (SITE-01).
type Service interface {
	Create(ctx context.Context, req CreateRequest, actor string) (jobs.JobID, string, error)
	Get(ctx context.Context, slug string) (*Site, error)
	List(ctx context.Context, filter ListFilter) ([]Site, error)
	Enable(ctx context.Context, slug, actor string) (jobs.JobID, error)
	Disable(ctx context.Context, slug, actor string) (jobs.JobID, error)
	Delete(ctx context.Context, slug string, exportDB bool, actor string) (jobs.JobID, error)
	RevealSecret(ctx context.Context, slug string, kind SecretKind) (string, error)
}

package api

import (
	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/site"
)

const (
	APIVersion        = "v1"
	HeaderCLIVersion  = "X-WooDev-CLI-Version"
	HeaderDaemonVer   = "X-WooDev-Daemon-Version"
	HeaderAPIVersion  = "X-WooDev-API-Version"
)

// APIError is the serialized error detail inside ErrorEnvelope (docs/contracts/api.md).
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

// ErrorEnvelope wraps API errors consistently across all /api/v1 endpoints.
type ErrorEnvelope struct {
	Error APIError `json:"error"`
}

// VersionResponse matches GET /api/v1/version.
type VersionResponse struct {
	Version      string `json:"version"`
	Commit       string `json:"commit"`
	APIVersion   string `json:"api_version"`
	PID          int    `json:"pid"`
	PanelURL     string `json:"panel_url"`
	BootstrapURL string `json:"bootstrap_url"`
	Workspace    string `json:"workspace"`
}

// ServiceSummary summarizes a shared stack service for status reporting.
type ServiceSummary struct {
	Name     string `json:"name"`
	Desired  string `json:"desired"`
	Observed string `json:"observed"`
	Health   string `json:"health"`
}

// SitesSummary counts sites by lifecycle state.
type SitesSummary struct {
	Total    int `json:"total"`
	Ready    int `json:"ready"`
	Disabled int `json:"disabled"`
	Degraded int `json:"degraded"`
	Error    int `json:"error"`
}

// StatusResponse matches GET /api/v1/status.
type StatusResponse struct {
	Initialized     bool             `json:"initialized"`
	DockerReachable bool             `json:"docker_reachable"`
	StackHealth     string           `json:"stack_health"`
	Services        []ServiceSummary `json:"services"`
	SitesSummary    SitesSummary     `json:"sites_summary"`
	ActiveJobs      int              `json:"active_jobs"`
	PID             int              `json:"pid"`
	PanelURL        string           `json:"panel_url"`
	Workspace       string           `json:"workspace"`
	ProjectName     string           `json:"project_name,omitempty"`
	HTTPPort        int              `json:"http_port,omitempty"`
}

// LogSourcesResponse matches GET /api/v1/logs/sources.
type LogSourcesResponse struct {
	Sources []logs.Source `json:"sources"`
}

// RuntimesResponse matches GET /api/v1/runtimes.
type RuntimesResponse struct {
	Runtimes []runtime.Record       `json:"runtimes"`
	Catalog  []runtime.CatalogEntry `json:"catalog"`
}

// InstallRuntimeRequest matches POST /api/v1/runtimes.
type InstallRuntimeRequest struct {
	PHPVersion string `json:"php_version"`
}

// SwitchSiteRuntimeRequest matches PATCH /api/v1/sites/{slug}/runtime.
type SwitchSiteRuntimeRequest struct {
	RuntimeID string `json:"runtime_id"`
}

// JobsResponse matches GET /api/v1/jobs.
type JobsResponse struct {
	Jobs []jobs.Job `json:"jobs"`
}

// JobAcceptedResponse is returned with 202 Accepted for async infrastructure mutations.
type JobAcceptedResponse struct {
	JobID  jobs.JobID `json:"job_id"`
	Status string     `json:"status"`
}

// ServicesResponse matches GET /api/v1/services.
type ServicesResponse struct {
	DockerReachable bool             `json:"docker_reachable"`
	StackHealth     string           `json:"stack_health"`
	Services        []ServiceSummary `json:"services"`
}

// InitRequest matches POST /api/v1/init.
type InitRequest struct {
	WorkspacePath    string `json:"workspace_path,omitempty"`
	ProjectName      string `json:"project_name,omitempty"`
	HTTPPort         int    `json:"http_port,omitempty"`
	HTTPSPort        int    `json:"https_port,omitempty"`
	MailpitPort      int    `json:"mailpit_port,omitempty"`
	DomainSuffix     string `json:"domain_suffix,omitempty"`
	DefaultRuntimeID string `json:"default_runtime_id,omitempty"`
	AutoStart        bool   `json:"auto_start"`
	SkipStackStart   bool   `json:"skip_stack_start,omitempty"`
}

// SitesResponse matches GET /api/v1/sites.
type SitesResponse struct {
	Sites []site.Site `json:"sites"`
}

// CreateSiteResponse matches 202 Accepted from POST /api/v1/sites.
type CreateSiteResponse struct {
	JobID  jobs.JobID `json:"job_id"`
	Slug   string     `json:"slug"`
	Status string     `json:"status"`
}

// RevealSecretRequest matches POST /api/v1/sites/{slug}/secrets/reveal.
type RevealSecretRequest struct {
	Kind site.SecretKind `json:"kind"`
}

// RevealSecretResponse returns a single revealed secret value (audit-logged).
type RevealSecretResponse struct {
	Kind  site.SecretKind `json:"kind"`
	Value string          `json:"value"`
}

// BackupsResponse matches GET /api/v1/backups (BKP-05).
type BackupsResponse struct {
	Backups []backup.Record     `json:"backups"`
	Stats   backup.StorageStats `json:"stats"`
}

// CreateBackupRequest matches POST /api/v1/backups (BKP-05).
type CreateBackupRequest struct {
	Slug string      `json:"slug"`
	Kind backup.Kind `json:"kind"`
}

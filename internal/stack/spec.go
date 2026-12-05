package stack

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/accnet/woodev/internal/core"
)

const (
	DefaultProjectName   = "woodev"
	DefaultHTTPPort      = 8080
	DefaultHTTPSPort     = 8443
	DefaultMailpitPort   = 8025
	DefaultAdminerPort   = 8081
	DefaultRestartPolicy = "unless-stopped"

	DefaultNginxImage   = "nginx:1.27-alpine"
	DefaultMariaDBImage = "mariadb:11.4"
	DefaultValkeyImage  = "valkey/valkey:8-alpine"
	DefaultMailpitImage = "axllent/mailpit:v1.31.6"
	DefaultAdminerImage = "adminer:4.8.1-standalone"
	DefaultPHP83Image   = "woodev/php-8.3:local"
)

var serviceNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// ImagePins holds pinned Docker image references for shared stack services.
type ImagePins struct {
	Nginx   string
	MariaDB string
	Valkey  string
	Mailpit string
	Adminer string
}

// PHPRuntimeSpec describes one shared PHP-FPM service in the stack (e.g. php-8.3, php-8.3-debug).
type PHPRuntimeSpec struct {
	ID      string // compose service name, e.g. "php-8.3" or "php-8.3-debug"
	Version string // e.g. "8.3"
	Image   string // e.g. "woodev/php-8.3:local"
	Debug   bool   // true for Xdebug profile (ADR-011)
}

// ExternalMountSpec maps a host directory outside workspace/sites into container(s) (ADR-008).
type ExternalMountSpec struct {
	HostPath     string // absolute path on host
	ContainerDir string // path inside container, e.g. /srv/ext/my-plugin
	ReadOnly     bool
	MountInNginx bool
}

// Spec models the desired state of the WooDev shared LEMP Docker Compose stack.
type Spec struct {
	ProjectName        string
	WorkspaceDir       string
	HTTPPort           int
	HTTPSPort          int
	MailpitPort        int
	AdminerEnabled     bool
	AdminerPort        int
	LANAccess          bool
	PublishMariaDBPort int
	PublishRedisPort   int
	RestartPolicy      string
	DomainAliases      []string
	PHPRuntimes        []PHPRuntimeSpec
	ExternalMounts     []ExternalMountSpec
	Images             ImagePins
}

// WithDefaults fills unset fields with canonical WooDev defaults without mutating the caller's slices.
func (s Spec) WithDefaults() Spec {
	out := s
	if strings.TrimSpace(out.ProjectName) == "" {
		out.ProjectName = DefaultProjectName
	}
	if out.HTTPPort <= 0 {
		out.HTTPPort = DefaultHTTPPort
	}
	if out.HTTPSPort <= 0 {
		out.HTTPSPort = DefaultHTTPSPort
	}
	if out.MailpitPort <= 0 {
		out.MailpitPort = DefaultMailpitPort
	}
	if out.AdminerPort <= 0 {
		out.AdminerPort = DefaultAdminerPort
	}
	if strings.TrimSpace(out.RestartPolicy) == "" {
		out.RestartPolicy = DefaultRestartPolicy
	}
	if strings.TrimSpace(out.Images.Nginx) == "" {
		out.Images.Nginx = DefaultNginxImage
	}
	if strings.TrimSpace(out.Images.MariaDB) == "" {
		out.Images.MariaDB = DefaultMariaDBImage
	}
	if strings.TrimSpace(out.Images.Valkey) == "" {
		out.Images.Valkey = DefaultValkeyImage
	}
	if strings.TrimSpace(out.Images.Mailpit) == "" {
		out.Images.Mailpit = DefaultMailpitImage
	}
	if strings.TrimSpace(out.Images.Adminer) == "" {
		out.Images.Adminer = DefaultAdminerImage
	}
	if len(out.PHPRuntimes) == 0 {
		out.PHPRuntimes = []PHPRuntimeSpec{
			{ID: "php-8.3", Version: "8.3", Image: DefaultPHP83Image},
		}
	}
	return out
}

// Validate checks Spec invariants before rendering compose.yaml.
func (s Spec) Validate() error {
	if !serviceNameRe.MatchString(s.ProjectName) {
		return core.ValidationError("project_name", fmt.Sprintf("invalid compose project name %q", s.ProjectName), "Use lowercase letters, digits, hyphens, underscores.", nil)
	}
	if strings.TrimSpace(s.WorkspaceDir) == "" || !filepath.IsAbs(s.WorkspaceDir) {
		return core.ValidationError("workspace_dir", "workspace_dir must be an absolute path", "Resolve workspace via core.ResolvePaths first.", nil)
	}
	for name, p := range map[string]int{
		"http_port":    s.HTTPPort,
		"https_port":   s.HTTPSPort,
		"mailpit_port": s.MailpitPort,
	} {
		if p < 1 || p > 65535 {
			return core.ValidationError(name, fmt.Sprintf("invalid port %d", p), "Choose a TCP port between 1 and 65535.", nil)
		}
	}
	if s.HTTPPort == s.HTTPSPort {
		return core.ValidationError("https_port", "HTTP and HTTPS ports must differ", "Use distinct ports such as 8080 and 8443.", nil)
	}
	if s.AdminerEnabled && (s.AdminerPort < 1 || s.AdminerPort > 65535) {
		return core.ValidationError("adminer_port", fmt.Sprintf("invalid adminer port %d", s.AdminerPort), "Choose a TCP port between 1 and 65535.", nil)
	}
	if s.PublishMariaDBPort < 0 || s.PublishMariaDBPort > 65535 {
		return core.ValidationError("publish_mariadb_port", fmt.Sprintf("invalid MariaDB publish port %d", s.PublishMariaDBPort), "Use 0 to keep private or 1..65535.", nil)
	}
	if s.PublishRedisPort < 0 || s.PublishRedisPort > 65535 {
		return core.ValidationError("publish_redis_port", fmt.Sprintf("invalid Redis publish port %d", s.PublishRedisPort), "Use 0 to keep private or 1..65535.", nil)
	}
	if len(s.PHPRuntimes) == 0 {
		return core.ValidationError("php_runtimes", "at least one PHP runtime is required", "Configure default PHP runtime (e.g. php-8.3).", nil)
	}
	seenRT := make(map[string]bool, len(s.PHPRuntimes))
	for _, rt := range s.PHPRuntimes {
		if !serviceNameRe.MatchString(rt.ID) || !strings.HasPrefix(rt.ID, "php-") {
			return core.ValidationError("php_runtimes", fmt.Sprintf("invalid PHP runtime ID %q", rt.ID), "Use names starting with 'php-' (e.g. php-8.3).", nil)
		}
		if seenRT[rt.ID] {
			return core.ValidationError("php_runtimes", fmt.Sprintf("duplicate PHP runtime ID %q", rt.ID), "Each runtime ID must be unique.", nil)
		}
		seenRT[rt.ID] = true
		if strings.TrimSpace(rt.Image) == "" {
			return core.ValidationError("php_runtimes", fmt.Sprintf("runtime %q missing image tag", rt.ID), "Provide a pinned Docker image reference.", nil)
		}
	}
	for _, m := range s.ExternalMounts {
		if !filepath.IsAbs(m.HostPath) || !strings.HasPrefix(m.ContainerDir, "/") {
			return core.ValidationError("external_mounts", fmt.Sprintf("mount %q -> %q must use absolute paths", m.HostPath, m.ContainerDir), "Provide absolute host and container directory paths.", nil)
		}
	}
	return nil
}

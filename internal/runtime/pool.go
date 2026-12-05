package runtime

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/accnet/woodev/internal/core"
)

var (
	poolSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
	iniKeyRe   = regexp.MustCompile(`^[a-zA-Z0-9_.]+$`)
)

// blockedCustomINIKeys cannot be overridden by site custom.ini because they enforce cross-site isolation.
var blockedCustomINIKeys = map[string]bool{
	"open_basedir":                true,
	"sendmail_path":               true,
	"opcache.validate_permission": true,
	"opcache.validate_root":       true,
	"error_log":                   true,
	"upload_tmp_dir":              true,
	"sys_temp_dir":                true,
}

// PoolSpec configures a single per-site PHP-FPM pool (RT-02, RT-12, RT-14, ADR-005).
type PoolSpec struct {
	Slug              string
	RuntimeID         string
	UID               int
	PM                string // "ondemand" (default) or "dynamic"
	MaxChildren       int
	IdleTimeout       string
	MemoryLimit       string
	UploadMaxFilesize string
	PostMaxSize       string
	MaxExecutionTime  int
	SlowlogEnabled    bool
	SlowlogTimeout    string
	ExternalMountDirs []string
	CustomINIContent  string
}

// SocketPath returns the shared Unix socket path inside `/run/woodev-fpm` for a site on a runtime.
func SocketPath(runtimeID, slug string) string {
	return fmt.Sprintf("/run/woodev-fpm/%s-%s.sock", runtimeID, slug)
}

// CustomINIOverride represents one validated key=value pair from sites/<slug>/conf/php/custom.ini.
type CustomINIOverride struct {
	Key   string
	Value string
}

// ParseCustomINI parses user-supplied custom.ini lines into validated php_value overrides.
// Returns a clear ValidationError with line number on syntax errors or disallowed isolation overrides.
func ParseCustomINI(content string) ([]CustomINIOverride, error) {
	if strings.TrimSpace(content) == "" {
		return nil, nil
	}
	var out []CustomINIOverride
	lines := strings.Split(content, "\n")
	for idx, raw := range lines {
		lineNo := idx + 1
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			return nil, core.ValidationError("custom_ini",
				fmt.Sprintf("custom.ini line %d: expected 'key = value', got %q", lineNo, line),
				"Use standard PHP INI syntax like `memory_limit = 512M`.",
				nil,
			)
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		if !iniKeyRe.MatchString(key) {
			return nil, core.ValidationError("custom_ini",
				fmt.Sprintf("custom.ini line %d: invalid INI directive name %q", lineNo, key),
				"Directive names may only contain letters, digits, dots, and underscores.",
				nil,
			)
		}
		if blockedCustomINIKeys[strings.ToLower(key)] {
			return nil, core.ValidationError("custom_ini",
				fmt.Sprintf("custom.ini line %d: directive %q is managed by WooDev for site isolation", lineNo, key),
				"Remove this directive from custom.ini.",
				nil,
			)
		}
		if strings.ContainsAny(val, "\r\n") {
			return nil, core.ValidationError("custom_ini",
				fmt.Sprintf("custom.ini line %d: invalid newline in value", lineNo),
				"",
				nil,
			)
		}
		out = append(out, CustomINIOverride{Key: key, Value: val})
	}
	return out, nil
}

// RenderPool deterministically renders `<slug>.conf` for PHP-FPM (RT-02, SPK-02).
func RenderPool(spec PoolSpec) ([]byte, error) {
	if !poolSlugRe.MatchString(spec.Slug) || strings.HasSuffix(spec.Slug, "-") {
		return nil, core.ValidationError("slug", fmt.Sprintf("invalid pool slug %q", spec.Slug), "", nil)
	}
	if strings.TrimSpace(spec.RuntimeID) == "" || !strings.HasPrefix(spec.RuntimeID, "php-") {
		return nil, core.ValidationError("runtime_id", fmt.Sprintf("invalid runtime ID %q", spec.RuntimeID), "", nil)
	}
	if spec.UID < 20001 || spec.UID > 59999 {
		return nil, core.ValidationError("uid", fmt.Sprintf("pool UID %d out of range", spec.UID), "", nil)
	}

	if strings.TrimSpace(spec.PM) == "" {
		spec.PM = "ondemand"
	}
	if spec.PM != "ondemand" && spec.PM != "dynamic" {
		return nil, core.ValidationError("pm", fmt.Sprintf("unsupported pool pm mode %q", spec.PM), "Use ondemand or dynamic.", nil)
	}
	if spec.MaxChildren <= 0 {
		spec.MaxChildren = 8
	}
	if strings.TrimSpace(spec.IdleTimeout) == "" {
		spec.IdleTimeout = "60s"
	}
	if strings.TrimSpace(spec.SlowlogTimeout) == "" {
		spec.SlowlogTimeout = "5s"
	}
	if strings.TrimSpace(spec.MemoryLimit) == "" {
		spec.MemoryLimit = "256M"
	}
	if strings.TrimSpace(spec.UploadMaxFilesize) == "" {
		spec.UploadMaxFilesize = "64M"
	}
	if strings.TrimSpace(spec.PostMaxSize) == "" {
		spec.PostMaxSize = "64M"
	}
	if spec.MaxExecutionTime <= 0 {
		spec.MaxExecutionTime = 120
	}

	overrides, err := ParseCustomINI(spec.CustomINIContent)
	if err != nil {
		return nil, err
	}

	siteRoot := "/srv/sites/" + spec.Slug
	baseDirs := []string{siteRoot, "/tmp", "/usr/local/lib/php"}
	if len(spec.ExternalMountDirs) > 0 {
		extras := make([]string, 0, len(spec.ExternalMountDirs))
		for _, d := range spec.ExternalMountDirs {
			d = filepath.Clean(strings.TrimSpace(d))
			if strings.HasPrefix(d, "/") {
				extras = append(extras, d)
			}
		}
		sort.Strings(extras)
		baseDirs = append(baseDirs, extras...)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "; Managed by WooDev (RT-02). Pool for site %s on %s.\n", spec.Slug, spec.RuntimeID)
	fmt.Fprintf(&b, "[site_%s]\n", strings.ReplaceAll(spec.Slug, "-", "_"))
	fmt.Fprintf(&b, "user = %d\n", spec.UID)
	fmt.Fprintf(&b, "group = %d\n", spec.UID)
	fmt.Fprintf(&b, "listen = %s\n", SocketPath(spec.RuntimeID, spec.Slug))
	b.WriteString("listen.owner = 101\n")
	b.WriteString("listen.group = 101\n")
	b.WriteString("listen.mode = 0660\n")
	if spec.PM == "dynamic" {
		start := max(1, spec.MaxChildren/4)
		minSpare := max(1, spec.MaxChildren/4)
		maxSpare := max(minSpare, spec.MaxChildren/2)
		if maxSpare > spec.MaxChildren {
			maxSpare = spec.MaxChildren
		}
		b.WriteString("pm = dynamic\n")
		fmt.Fprintf(&b, "pm.max_children = %d\n", spec.MaxChildren)
		fmt.Fprintf(&b, "pm.start_servers = %d\n", start)
		fmt.Fprintf(&b, "pm.min_spare_servers = %d\n", minSpare)
		fmt.Fprintf(&b, "pm.max_spare_servers = %d\n", maxSpare)
	} else {
		b.WriteString("pm = ondemand\n")
		fmt.Fprintf(&b, "pm.max_children = %d\n", spec.MaxChildren)
		fmt.Fprintf(&b, "pm.process_idle_timeout = %s\n", spec.IdleTimeout)
	}
	b.WriteString("pm.max_requests = 500\n")
	if spec.SlowlogEnabled {
		fmt.Fprintf(&b, "slowlog = %s/logs/php-slow.log\n", siteRoot)
		fmt.Fprintf(&b, "request_slowlog_timeout = %s\n", spec.SlowlogTimeout)
	}
	b.WriteString("ping.path = /__woodev_ping\n")
	b.WriteString("ping.response = pong\n")
	fmt.Fprintf(&b, "chdir = %s/public\n", siteRoot)
	b.WriteString("clear_env = no\n")
	b.WriteString("catch_workers_output = yes\n")
	b.WriteString("decorate_workers_output = no\n")
	b.WriteString("\n; Isolation & logging\n")
	fmt.Fprintf(&b, "php_admin_value[error_log] = %s/logs/php-error.log\n", siteRoot)
	b.WriteString("php_admin_flag[log_errors] = on\n")
	fmt.Fprintf(&b, "php_admin_value[open_basedir] = %s\n", strings.Join(baseDirs, ":"))
	fmt.Fprintf(&b, "php_admin_value[upload_tmp_dir] = %s/tmp\n", siteRoot)
	fmt.Fprintf(&b, "php_admin_value[sys_temp_dir] = %s/tmp\n", siteRoot)
	b.WriteString("\n; Resource defaults\n")
	fmt.Fprintf(&b, "php_value[memory_limit] = %s\n", spec.MemoryLimit)
	fmt.Fprintf(&b, "php_value[upload_max_filesize] = %s\n", spec.UploadMaxFilesize)
	fmt.Fprintf(&b, "php_value[post_max_size] = %s\n", spec.PostMaxSize)
	fmt.Fprintf(&b, "php_value[max_execution_time] = %d\n", spec.MaxExecutionTime)

	if len(overrides) > 0 {
		b.WriteString("\n; User overrides from sites/" + spec.Slug + "/conf/php/custom.ini\n")
		for _, ov := range overrides {
			fmt.Fprintf(&b, "php_value[%s] = %s\n", ov.Key, ov.Value)
		}
	}
	return []byte(b.String()), nil
}

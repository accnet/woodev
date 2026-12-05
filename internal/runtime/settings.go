package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
)

var (
	sizeRe     = regexp.MustCompile(`^[1-9][0-9]{0,4}[MG]$`)
	durationRe = regexp.MustCompile(`^[1-9][0-9]{0,3}[sm]$`)
)

// ToggleableExtensions lists optional PHP extensions users may toggle at the runtime level (RT-12).
// Core WordPress/WooCommerce extensions (gd, mysqli, pdo_mysql, opcache, zip) are always enabled.
var ToggleableExtensions = []string{"bcmath", "exif", "imagick", "intl", "redis", "soap"}

// RuntimeSettings holds runtime-level PHP settings persisted in `runtimes.config_json` (RT-12).
// Changing these affects all sites running on the runtime.
type RuntimeSettings struct {
	OPcacheEnabled        bool     `json:"opcache_enabled"`
	OPcacheMemoryMB       int      `json:"opcache_memory_mb"`
	OPcacheRevalidateFreq int      `json:"opcache_revalidate_freq"`
	DefaultPM             string   `json:"default_pm"` // ondemand | dynamic
	DefaultMaxChildren    int      `json:"default_max_children"`
	DefaultIdleTimeout    string   `json:"default_idle_timeout"`
	DisabledExtensions    []string `json:"disabled_extensions"`
}

// DefaultRuntimeSettings returns WooDev's recommended runtime-level defaults.
func DefaultRuntimeSettings() RuntimeSettings {
	return RuntimeSettings{
		OPcacheEnabled:        true,
		OPcacheMemoryMB:       128,
		OPcacheRevalidateFreq: 0,
		DefaultPM:             "ondemand",
		DefaultMaxChildren:    8,
		DefaultIdleTimeout:    "60s",
		DisabledExtensions:    []string{},
	}
}

// ParseRuntimeSettings parses `runtimes.config_json`, filling defaults for unset fields.
func ParseRuntimeSettings(raw string) RuntimeSettings {
	def := DefaultRuntimeSettings()
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return def
	}
	parsed := def
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return def
	}
	if parsed.OPcacheMemoryMB <= 0 {
		parsed.OPcacheMemoryMB = def.OPcacheMemoryMB
	}
	if parsed.DefaultPM == "" {
		parsed.DefaultPM = def.DefaultPM
	}
	if parsed.DefaultMaxChildren <= 0 {
		parsed.DefaultMaxChildren = def.DefaultMaxChildren
	}
	if parsed.DefaultIdleTimeout == "" {
		parsed.DefaultIdleTimeout = def.DefaultIdleTimeout
	}
	if parsed.DisabledExtensions == nil {
		parsed.DisabledExtensions = []string{}
	}
	return parsed
}

// Validate checks bounds and allowlists on RuntimeSettings.
func (s *RuntimeSettings) Validate() error {
	if s.OPcacheMemoryMB < 32 || s.OPcacheMemoryMB > 1024 {
		return core.ValidationError("opcache_memory_mb", "OPcache memory must be between 32 and 1024 MB", "", nil)
	}
	if s.OPcacheRevalidateFreq < 0 || s.OPcacheRevalidateFreq > 300 {
		return core.ValidationError("opcache_revalidate_freq", "OPcache revalidate_freq must be between 0 and 300 seconds", "", nil)
	}
	s.DefaultPM = strings.ToLower(strings.TrimSpace(s.DefaultPM))
	if s.DefaultPM != "ondemand" && s.DefaultPM != "dynamic" {
		return core.ValidationError("default_pm", fmt.Sprintf("unsupported pm mode %q", s.DefaultPM), "Use ondemand or dynamic.", nil)
	}
	if s.DefaultMaxChildren < 2 || s.DefaultMaxChildren > 64 {
		return core.ValidationError("default_max_children", "default max_children must be between 2 and 64", "", nil)
	}
	s.DefaultIdleTimeout = strings.TrimSpace(s.DefaultIdleTimeout)
	if !durationRe.MatchString(s.DefaultIdleTimeout) {
		return core.ValidationError("default_idle_timeout", fmt.Sprintf("invalid idle timeout %q", s.DefaultIdleTimeout), "Use format like 60s or 5m.", nil)
	}
	seen := map[string]bool{}
	clean := make([]string, 0, len(s.DisabledExtensions))
	for _, ext := range s.DisabledExtensions {
		ext = strings.ToLower(strings.TrimSpace(ext))
		if ext == "" || seen[ext] {
			continue
		}
		if !slices.Contains(ToggleableExtensions, ext) {
			return core.ValidationError("disabled_extensions", fmt.Sprintf("extension %q cannot be toggled", ext), "Toggleable extensions: "+strings.Join(ToggleableExtensions, ", "), nil)
		}
		seen[ext] = true
		clean = append(clean, ext)
	}
	sort.Strings(clean)
	s.DisabledExtensions = clean
	return nil
}

// RenderRuntimeINI renders `generated/php/<rtID>/conf/conf.d/95-woodev-runtime.ini` deterministically.
func RenderRuntimeINI(s RuntimeSettings) []byte {
	enableVal := 0
	if s.OPcacheEnabled {
		enableVal = 1
	}
	var b strings.Builder
	b.WriteString("; Managed by WooDev (RT-12). Runtime-level PHP settings.\n")
	fmt.Fprintf(&b, "opcache.enable = %d\n", enableVal)
	fmt.Fprintf(&b, "opcache.memory_consumption = %d\n", s.OPcacheMemoryMB)
	fmt.Fprintf(&b, "opcache.revalidate_freq = %d\n", s.OPcacheRevalidateFreq)
	b.WriteString("opcache.validate_permission = 1\n")
	b.WriteString("opcache.validate_root = 1\n")
	return []byte(b.String())
}

// PoolSettings holds site-level PHP-FPM pool settings persisted in `sites.php_settings_json` (RT-12 / RT-14).
type PoolSettings struct {
	MemoryLimit       string `json:"memory_limit"`
	UploadMaxFilesize string `json:"upload_max_filesize"`
	PostMaxSize       string `json:"post_max_size"`
	MaxExecutionTime  int    `json:"max_execution_time"`
	PM                string `json:"pm"` // "" (inherit) | ondemand | dynamic
	MaxChildren       int    `json:"max_children"`
	IdleTimeout       string `json:"idle_timeout"`
	SlowlogEnabled    bool   `json:"slowlog_enabled"`
	SlowlogTimeout    string `json:"slowlog_timeout"`
}

// DefaultPoolSettings returns WooDev's default site-level PHP limits.
func DefaultPoolSettings() PoolSettings {
	return PoolSettings{
		MemoryLimit:       "256M",
		UploadMaxFilesize: "64M",
		PostMaxSize:       "64M",
		MaxExecutionTime:  120,
		PM:                "",
		MaxChildren:       0,
		IdleTimeout:       "",
		SlowlogEnabled:    false,
		SlowlogTimeout:    "5s",
	}
}

// ParsePoolSettings parses `sites.php_settings_json`, preserving sensible defaults.
func ParsePoolSettings(raw string) PoolSettings {
	def := DefaultPoolSettings()
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return def
	}
	out := def
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return def
	}
	if out.MemoryLimit == "" {
		out.MemoryLimit = def.MemoryLimit
	}
	if out.UploadMaxFilesize == "" {
		out.UploadMaxFilesize = def.UploadMaxFilesize
	}
	if out.PostMaxSize == "" {
		out.PostMaxSize = out.UploadMaxFilesize
	}
	if out.MaxExecutionTime <= 0 {
		out.MaxExecutionTime = def.MaxExecutionTime
	}
	if out.SlowlogTimeout == "" {
		out.SlowlogTimeout = def.SlowlogTimeout
	}
	return out
}

// Validate checks site-level PHP pool limits.
func (p *PoolSettings) Validate() error {
	p.MemoryLimit = strings.ToUpper(strings.TrimSpace(p.MemoryLimit))
	if !sizeRe.MatchString(p.MemoryLimit) {
		return core.ValidationError("memory_limit", fmt.Sprintf("invalid memory_limit %q", p.MemoryLimit), "Use values like 256M, 512M, or 1G.", nil)
	}
	p.UploadMaxFilesize = strings.ToUpper(strings.TrimSpace(p.UploadMaxFilesize))
	if !sizeRe.MatchString(p.UploadMaxFilesize) {
		return core.ValidationError("upload_max_filesize", fmt.Sprintf("invalid upload_max_filesize %q", p.UploadMaxFilesize), "Use values like 64M or 256M.", nil)
	}
	p.PostMaxSize = strings.ToUpper(strings.TrimSpace(p.PostMaxSize))
	if p.PostMaxSize == "" {
		p.PostMaxSize = p.UploadMaxFilesize
	}
	if !sizeRe.MatchString(p.PostMaxSize) {
		return core.ValidationError("post_max_size", fmt.Sprintf("invalid post_max_size %q", p.PostMaxSize), "Use values like 64M or 256M.", nil)
	}
	if sizeToMB(p.PostMaxSize) < sizeToMB(p.UploadMaxFilesize) {
		p.PostMaxSize = p.UploadMaxFilesize
	}
	if p.MaxExecutionTime < 15 || p.MaxExecutionTime > 600 {
		return core.ValidationError("max_execution_time", "max_execution_time must be between 15 and 600 seconds", "", nil)
	}
	p.PM = strings.ToLower(strings.TrimSpace(p.PM))
	if p.PM != "" && p.PM != "ondemand" && p.PM != "dynamic" {
		return core.ValidationError("pm", fmt.Sprintf("unsupported pm mode %q", p.PM), "Use ondemand, dynamic, or leave empty to inherit runtime default.", nil)
	}
	if p.MaxChildren != 0 && (p.MaxChildren < 2 || p.MaxChildren > 64) {
		return core.ValidationError("max_children", "max_children must be 0 (inherit) or between 2 and 64", "", nil)
	}
	p.IdleTimeout = strings.TrimSpace(p.IdleTimeout)
	if p.IdleTimeout != "" && !durationRe.MatchString(p.IdleTimeout) {
		return core.ValidationError("idle_timeout", fmt.Sprintf("invalid idle_timeout %q", p.IdleTimeout), "Use format like 60s or leave empty to inherit.", nil)
	}
	p.SlowlogTimeout = strings.TrimSpace(p.SlowlogTimeout)
	if p.SlowlogTimeout == "" {
		p.SlowlogTimeout = "5s"
	}
	if !durationRe.MatchString(p.SlowlogTimeout) {
		return core.ValidationError("slowlog_timeout", fmt.Sprintf("invalid slowlog_timeout %q", p.SlowlogTimeout), "Use format like 5s or 10s.", nil)
	}
	return nil
}

// Effective merges site overrides with runtime-level PM defaults.
func (p PoolSettings) Effective(rt RuntimeSettings) PoolSettings {
	out := p
	if out.PM == "" {
		out.PM = rt.DefaultPM
	}
	if out.PM == "" {
		out.PM = "ondemand"
	}
	if out.MaxChildren <= 0 {
		out.MaxChildren = rt.DefaultMaxChildren
	}
	if out.MaxChildren <= 0 {
		out.MaxChildren = 8
	}
	if out.IdleTimeout == "" {
		out.IdleTimeout = rt.DefaultIdleTimeout
	}
	if out.IdleTimeout == "" {
		out.IdleTimeout = "60s"
	}
	return out
}

func sizeToMB(val string) int {
	if len(val) < 2 {
		return 0
	}
	n, err := strconv.Atoi(val[:len(val)-1])
	if err != nil {
		return 0
	}
	if strings.HasSuffix(val, "G") {
		return n * 1024
	}
	return n
}

// GetSettings loads runtime-level settings from SQLite `runtimes.config_json`.
func (m *Manager) GetSettings(ctx context.Context, runtimeID string) (RuntimeSettings, error) {
	r, err := m.Get(ctx, runtimeID)
	if err != nil {
		return RuntimeSettings{}, err
	}
	return ParseRuntimeSettings(r.ConfigJSON), nil
}

// UpdateSettings submits a durable `runtime.update_settings` job that validates & writes runtime-level INI,
// toggles optional extensions in the running runtime container, persists `config_json`, and reloads PHP-FPM.
func (m *Manager) UpdateSettings(ctx context.Context, runtimeID string, next RuntimeSettings, actor string) (jobs.JobID, error) {
	if err := next.Validate(); err != nil {
		return "", err
	}
	rec, err := m.Get(ctx, runtimeID)
	if err != nil {
		return "", err
	}
	if actor == "" {
		actor = "daemon"
	}
	prev := ParseRuntimeSettings(rec.ConfigJSON)
	nextJSON, err := json.Marshal(next)
	if err != nil {
		return "", err
	}
	prevJSON, _ := json.Marshal(prev)
	iniPath := filepath.Join(m.cfg.Paths.PHPDir(), runtimeID, "conf", "conf.d", "95-woodev-runtime.ini")

	return m.cfg.Jobs.Submit(ctx, jobs.Spec{
		Type:       "runtime.update_settings",
		TargetType: "runtime",
		TargetID:   runtimeID,
		Actor:      actor,
		ParamsJSON: string(nextJSON),
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "runtime:" + runtimeID, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:      "write_runtime_ini",
				Weight:    30,
				Resumable: true,
				Timeout:   20 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if err := os.MkdirAll(filepath.Dir(iniPath), 0o750); err != nil {
						return core.ExternalError("fs", "cannot create runtime conf.d directory", "", err)
					}
					if err := fsutil.AtomicWrite(iniPath, RenderRuntimeINI(next), 0o644); err != nil {
						return core.ExternalError("fs", "cannot write 95-woodev-runtime.ini", "", err)
					}
					sc.Logf("Wrote runtime-level PHP INI (%s)", iniPath)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					_ = fsutil.AtomicWrite(iniPath, RenderRuntimeINI(prev), 0o644)
					return nil
				},
			},
			{
				Name:      "apply_extensions_and_reload",
				Weight:    50,
				Resumable: true,
				Timeout:   90 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					if m.cfg.Docker != nil && m.cfg.Project != "" {
						if err := m.applyExtensionToggles(ctx, runtimeID, next.DisabledExtensions); err != nil {
							return err
						}
					}
					if m.cfg.Stack != nil {
						if err := m.cfg.Stack.SyncComposeAndRestartService(ctx, runtimeID); err != nil {
							return err
						}
					}
					sc.Logf("Applied extension toggles & reloaded %s (affected sites: %d)", runtimeID, rec.SiteCount)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					if m.cfg.Docker != nil && m.cfg.Project != "" {
						_ = m.applyExtensionToggles(ctx, runtimeID, prev.DisabledExtensions)
					}
					if m.cfg.Stack != nil {
						_ = m.cfg.Stack.SyncComposeAndRestartService(ctx, runtimeID)
					}
					return nil
				},
			},
			{
				Name:      "persist_runtime_settings",
				Weight:    20,
				Resumable: true,
				Timeout:   15 * time.Second,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					now := time.Now().UTC().Format(time.RFC3339Nano)
					_, err := m.cfg.Store.Writer().ExecContext(ctx,
						`UPDATE runtimes SET config_json = ?, updated_at = ? WHERE id = ?`,
						string(nextJSON), now, runtimeID,
					)
					if err != nil {
						return core.ExternalError("sqlite", "failed to persist runtime settings", "", err)
					}
					sc.Logf("Saved runtime settings for %s", runtimeID)
					return nil
				},
				Undo: func(ctx context.Context, _ *jobs.StepContext) error {
					now := time.Now().UTC().Format(time.RFC3339Nano)
					_, _ = m.cfg.Store.Writer().ExecContext(ctx,
						`UPDATE runtimes SET config_json = ?, updated_at = ? WHERE id = ?`,
						string(prevJSON), now, runtimeID,
					)
					return nil
				},
			},
		},
	})
}

func (m *Manager) applyExtensionToggles(ctx context.Context, runtimeID string, disabled []string) error {
	list, err := m.cfg.Docker.ListContainers(ctx, m.cfg.Project)
	if err != nil {
		return nil // stack may not be running yet; INI is persisted for next start
	}
	var cid string
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == runtimeID && c.State == "running" {
			cid = c.ID
			break
		}
	}
	if cid == "" {
		return nil
	}
	disSet := map[string]bool{}
	for _, ext := range disabled {
		disSet[ext] = true
	}
	for _, ext := range ToggleableExtensions {
		ini := fmt.Sprintf("/usr/local/etc/php/conf.d/docker-php-ext-%s.ini", ext)
		off := ini + ".disabled"
		if disSet[ext] {
			_, _ = m.cfg.Docker.Exec(ctx, cid, docker.ExecConfig{
				User: "0:0",
				Cmd:  []string{"sh", "-c", fmt.Sprintf("if [ -f %s ]; then mv %s %s; fi", ini, ini, off)},
			})
		} else {
			_, _ = m.cfg.Docker.Exec(ctx, cid, docker.ExecConfig{
				User: "0:0",
				Cmd:  []string{"sh", "-c", fmt.Sprintf("if [ -f %s ]; then mv %s %s; fi", off, off, ini)},
			})
		}
	}
	return nil
}

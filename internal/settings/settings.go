package settings

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/store"
)

// Config represents persisted WooDev workspace settings (docs/architecture/data-model.md).
type Config struct {
	Initialized      bool   `json:"initialized"`
	ProjectName      string `json:"project_name"`
	WorkspacePath    string `json:"workspace_path"`
	BackupsPath      string `json:"backups_path"`
	HTTPPort         int    `json:"http_port"`
	HTTPSPort        int    `json:"https_port"`
	PanelPort        int    `json:"panel_port"`
	MailpitPort      int    `json:"mailpit_port"`
	AdminerPort        int    `json:"adminer_port"`
	AdminerEnabled     bool   `json:"adminer_enabled"`
	PublishMariaDBPort int    `json:"publish_mariadb_port"`
	DomainSuffix       string `json:"domain_suffix"`
	DefaultRuntimeID string `json:"default_runtime_id"`
	AutoStart        bool   `json:"auto_start"`
	Appearance       string `json:"appearance"`
	LANAccess        bool   `json:"lan_access"`
	OwnershipMode    string `json:"ownership_mode"`
	RetentionCount   int    `json:"retention_count"`
	DefaultIDE       string `json:"default_ide"`
	DefaultSiteKind  string `json:"default_site_kind"`
	DefaultWPDebug   bool   `json:"default_wp_debug"`
	ComposeHash      string `json:"compose_hash,omitempty"`
}

// DefaultConfig returns canonical WooDev defaults matching user decisions (2026-12-05).
func DefaultConfig(workspacePath string) Config {
	paths := core.Paths{Root: workspacePath}
	proj := strings.TrimSpace(os.Getenv("WOODEV_PROJECT_NAME"))
	if proj == "" {
		proj = "woodev"
	}
	return Config{
		Initialized:      false,
		ProjectName:      proj,
		WorkspacePath:    paths.Root,
		BackupsPath:      paths.BackupsDir(),
		HTTPPort:         8080,
		HTTPSPort:        8443,
		PanelPort:        7070,
		MailpitPort:      8025,
		AdminerPort:      8081,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
		AutoStart:        true,
		Appearance:       "system",
		LANAccess:        false,
		OwnershipMode:    "uid-acl",
		RetentionCount:   5,
		DefaultIDE:       "code",
		DefaultSiteKind:  "wp",
		DefaultWPDebug:   false,
	}
}

// Validate enforces domain and port invariants on Config.
func (c Config) Validate() error {
	if c.DomainSuffix != ".localhost" && c.DomainSuffix != ".test" {
		return core.ValidationError("domain_suffix", fmt.Sprintf("unsupported domain suffix %q", c.DomainSuffix), "Choose '.localhost' (default) or '.test'.", nil)
	}
	if c.HTTPPort < 1 || c.HTTPPort > 65535 || c.HTTPSPort < 1 || c.HTTPSPort > 65535 || c.HTTPPort == c.HTTPSPort {
		return core.ValidationError("ports", "HTTP and HTTPS ports must be valid and distinct (1..65535)", "Use distinct ports such as 8080 and 8443.", nil)
	}
	if c.PanelPort < 1 || c.PanelPort > 65535 || c.MailpitPort < 1 || c.MailpitPort > 65535 || c.AdminerPort < 1 || c.AdminerPort > 65535 {
		return core.ValidationError("ports", "panel, mailpit, and adminer ports must be between 1 and 65535", "Check configured port numbers.", nil)
	}
	if c.Appearance != "system" && c.Appearance != "light" && c.Appearance != "dark" {
		return core.ValidationError("appearance", fmt.Sprintf("invalid appearance %q", c.Appearance), "Choose 'system', 'light', or 'dark'.", nil)
	}
	if strings.TrimSpace(c.DefaultRuntimeID) == "" || !strings.HasPrefix(c.DefaultRuntimeID, "php-") {
		return core.ValidationError("default_runtime_id", fmt.Sprintf("invalid runtime ID %q", c.DefaultRuntimeID), "Use a PHP runtime ID such as 'php-8.3'.", nil)
	}
	return nil
}

// Service manages typed persistence of settings in SQLite.
type Service struct {
	store *store.Store
}

// NewService creates a settings repository backed by SQLite store.
func NewService(st *store.Store) *Service {
	return &Service{store: st}
}

// Load reads persisted settings overlaid onto DefaultConfig.
func (s *Service) Load(ctx context.Context, fallbackWorkspace string) (Config, error) {
	cfg := DefaultConfig(fallbackWorkspace)
	rows, err := s.store.Reader().QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return cfg, core.ExternalError("sqlite", "failed to load settings", "Check database integrity.", err)
	}
	defer func() { _ = rows.Close() }()

	kv := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return cfg, err
		}
		kv[k] = v
	}

	if v, ok := kv["initialized"]; ok {
		cfg.Initialized = v == "true" || v == "1"
	}
	if v := kv["project_name"]; v != "" {
		cfg.ProjectName = v
	}
	if v := kv["workspace_path"]; v != "" {
		cfg.WorkspacePath = v
	}
	if v := kv["backups_path"]; v != "" {
		cfg.BackupsPath = v
	}
	if v := kv["http_port"]; v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.HTTPPort = n
		}
	}
	if v := kv["https_port"]; v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.HTTPSPort = n
		}
	}
	if v := kv["panel_port"]; v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.PanelPort = n
		}
	}
	if v := kv["mailpit_port"]; v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.MailpitPort = n
		}
	}
	if v := kv["adminer_port"]; v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.AdminerPort = n
		}
	}
	if v, ok := kv["adminer_enabled"]; ok {
		cfg.AdminerEnabled = v == "true" || v == "1"
	}
	if v := kv["publish_mariadb_port"]; v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 65535 {
			cfg.PublishMariaDBPort = n
		}
	}
	if v := kv["domain_suffix"]; v != "" {
		cfg.DomainSuffix = v
	}
	if v := kv["default_runtime_id"]; v != "" {
		cfg.DefaultRuntimeID = v
	}
	if v, ok := kv["auto_start"]; ok {
		cfg.AutoStart = v == "true" || v == "1"
	}
	if v := kv["appearance"]; v != "" {
		cfg.Appearance = v
	}
	if v, ok := kv["lan_access"]; ok {
		cfg.LANAccess = v == "true" || v == "1"
	}
	if v := kv["ownership_mode"]; v != "" {
		cfg.OwnershipMode = v
	}
	if v := kv["retention_count"]; v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.RetentionCount = n
		}
	}
	if v := kv["default_ide"]; v != "" {
		cfg.DefaultIDE = v
	}
	if v := kv["default_site_kind"]; v != "" {
		cfg.DefaultSiteKind = v
	}
	if v, ok := kv["default_wp_debug"]; ok {
		cfg.DefaultWPDebug = v == "true" || v == "1"
	}
	if v := kv["compose_hash"]; v != "" {
		cfg.ComposeHash = v
	}
	return cfg, nil
}

// Save validates and atomically writes all Config fields into the SQLite settings table.
func (s *Service) Save(ctx context.Context, cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	pairs := map[string]string{
		"initialized":        strconv.FormatBool(cfg.Initialized),
		"project_name":       cfg.ProjectName,
		"workspace_path":     cfg.WorkspacePath,
		"backups_path":       cfg.BackupsPath,
		"http_port":          strconv.Itoa(cfg.HTTPPort),
		"https_port":         strconv.Itoa(cfg.HTTPSPort),
		"panel_port":         strconv.Itoa(cfg.PanelPort),
		"mailpit_port":       strconv.Itoa(cfg.MailpitPort),
		"adminer_port":         strconv.Itoa(cfg.AdminerPort),
		"adminer_enabled":      strconv.FormatBool(cfg.AdminerEnabled),
		"publish_mariadb_port": strconv.Itoa(cfg.PublishMariaDBPort),
		"domain_suffix":        cfg.DomainSuffix,
		"default_runtime_id": cfg.DefaultRuntimeID,
		"auto_start":         strconv.FormatBool(cfg.AutoStart),
		"appearance":         cfg.Appearance,
		"lan_access":         strconv.FormatBool(cfg.LANAccess),
		"ownership_mode":     cfg.OwnershipMode,
		"retention_count":    strconv.Itoa(cfg.RetentionCount),
		"default_ide":        cfg.DefaultIDE,
		"default_site_kind":  cfg.DefaultSiteKind,
		"default_wp_debug":   strconv.FormatBool(cfg.DefaultWPDebug),
		"compose_hash":       cfg.ComposeHash,
	}

	tx, err := s.store.Writer().BeginTx(ctx, nil)
	if err != nil {
		return core.ExternalError("sqlite", "cannot begin settings transaction", "", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO settings(key, value, updated_at) VALUES(?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()

	for k, v := range pairs {
		if _, err := stmt.ExecContext(ctx, k, v, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetKey updates a single setting key.
func (s *Service) SetKey(ctx context.Context, key, value string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.store.Writer().ExecContext(ctx,
		`INSERT INTO settings(key, value, updated_at) VALUES(?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		key, value, now,
	)
	return err
}

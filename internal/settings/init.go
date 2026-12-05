package settings

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/platform"
	"github.com/accnet/woodev/internal/store"
)

// InitOptions configures ONB-03 workspace initialization.
type InitOptions struct {
	WorkspacePath    string
	ProjectName      string
	HTTPPort         int
	HTTPSPort        int
	PanelPort        int
	MailpitPort      int
	AdminerPort      int
	DomainSuffix     string
	DefaultRuntimeID string
	AutoStart        *bool
	Appearance       string
}

// InitWorkspace idempotently creates the WooDev workspace directory layout, verifies POSIX ACL support,
// writes non-overwriting base configs & secrets, seeds the default runtime row, and saves settings (ONB-03).
func InitWorkspace(ctx context.Context, st *store.Store, opts InitOptions) (Config, error) {
	ws := strings.TrimSpace(opts.WorkspacePath)
	if ws == "" {
		return Config{}, core.ValidationError("workspace_path", "workspace path is required", "Provide an absolute Linux filesystem path such as ~/WooDev.", nil)
	}
	absWS, err := filepath.Abs(ws)
	if err != nil {
		return Config{}, core.ValidationError("workspace_path", "invalid workspace path", "Provide a valid filesystem path.", err)
	}
	absWS = filepath.Clean(absWS)

	// Reject Windows /mnt/* paths and DrvFS/9p mounts explicitly (ONB-03 AC).
	if absWS == "/mnt" || strings.HasPrefix(absWS, "/mnt/") {
		return Config{}, core.ValidationError("workspace_path",
			fmt.Sprintf("workspace %q cannot be placed under /mnt/* (Windows DrvFS)", absWS),
			"Place WooDev workspace on the Linux ext4 filesystem (e.g. ~/WooDev) for performance and POSIX ACL support.",
			nil,
		)
	}
	fsInfo := platform.DetectWorkspaceFS(ctx, absWS)
	if fsInfo.IsDrvFS {
		return Config{}, core.ValidationError("workspace_path",
			fmt.Sprintf("workspace %q resides on unsupported filesystem %q", absWS, fsInfo.FSType),
			"Move WooDev workspace onto ext4/xfs inside WSL2 Linux.",
			nil,
		)
	}

	paths := core.Paths{Root: absWS}

	// Merge options over existing persisted config (if any) or defaults.
	svc := NewService(st)
	cfg, err := svc.Load(ctx, absWS)
	if err != nil {
		cfg = DefaultConfig(absWS)
	}
	cfg.WorkspacePath = paths.Root
	if cfg.BackupsPath == "" || !strings.HasPrefix(cfg.BackupsPath, "/") {
		cfg.BackupsPath = paths.BackupsDir()
	}
	if strings.TrimSpace(opts.ProjectName) != "" {
		cfg.ProjectName = strings.TrimSpace(opts.ProjectName)
	}
	if opts.HTTPPort > 0 {
		cfg.HTTPPort = opts.HTTPPort
	}
	if opts.HTTPSPort > 0 {
		cfg.HTTPSPort = opts.HTTPSPort
	}
	if opts.PanelPort > 0 {
		cfg.PanelPort = opts.PanelPort
	}
	if opts.MailpitPort > 0 {
		cfg.MailpitPort = opts.MailpitPort
	}
	if opts.AdminerPort > 0 {
		cfg.AdminerPort = opts.AdminerPort
	}
	if strings.TrimSpace(opts.DomainSuffix) != "" {
		cfg.DomainSuffix = strings.TrimSpace(opts.DomainSuffix)
	}
	if strings.TrimSpace(opts.DefaultRuntimeID) != "" {
		cfg.DefaultRuntimeID = strings.TrimSpace(opts.DefaultRuntimeID)
	}
	if opts.AutoStart != nil {
		cfg.AutoStart = *opts.AutoStart
	}
	if strings.TrimSpace(opts.Appearance) != "" {
		cfg.Appearance = strings.TrimSpace(opts.Appearance)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	// Create directory layout with strict permissions (idempotent; never touches existing files).
	dirs := []struct {
		path string
		perm os.FileMode
	}{
		{paths.Root, 0o750},
		{paths.SitesDir(), 0o751},
		{paths.BackupsDir(), 0o750},
		{paths.StateDir(), 0o700},
		{filepath.Join(paths.StateDir(), "secrets"), 0o700},
		{paths.CADir(), 0o750},
		{paths.GeneratedDir(), 0o750},
		{paths.ComposeDir(), 0o750},
		{paths.NginxDir(), 0o750},
		{filepath.Join(paths.PHPDir(), cfg.DefaultRuntimeID, "pools"), 0o750},
		{filepath.Join(paths.PHPDir(), cfg.DefaultRuntimeID, "conf"), 0o750},
		{filepath.Join(paths.PHPDir(), cfg.DefaultRuntimeID, "conf", "conf.d"), 0o750},
		{paths.ValkeyDir(), 0o750},
		{paths.CacheDir(), 0o750},
		{paths.WPCacheDir(), 0o750},
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d.path, d.perm); err != nil {
			return Config{}, core.ExternalError("fs", fmt.Sprintf("cannot create workspace directory %s", d.path), "Check parent directory permissions.", err)
		}
		_ = os.Chmod(d.path, d.perm)
	}

	// Verify real POSIX default ACL support on sites/ (ADR-004 — never silently fallback to shared-uid).
	if err := fsutil.TestACLSupport(ctx, paths.SitesDir()); err != nil {
		return Config{}, core.PreconditionError(
			fmt.Sprintf("POSIX ACL probe failed on %s: %v", paths.SitesDir(), err),
			"Ensure the 'acl' package (setfacl/getfacl) is installed and the filesystem supports POSIX ACLs (ext4/xfs).",
			err,
		)
	}

	// Seed base secrets & config files ONLY if missing (never overwrite existing user/workspace data).
	if err := seedIfMissing(filepath.Join(paths.StateDir(), "secrets", "mariadb_root_password"), func() ([]byte, error) {
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		return []byte(hex.EncodeToString(b) + "\n"), nil
	}, 0o644); err != nil {
		return Config{}, err
	}

	var valkeyAdminPass string
	valkeySecretPath := filepath.Join(paths.StateDir(), "secrets", "valkey_admin_password")
	if err := seedIfMissing(valkeySecretPath, func() ([]byte, error) {
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		return []byte(hex.EncodeToString(b) + "\n"), nil
	}, 0o600); err != nil {
		return Config{}, err
	}
	if raw, err := os.ReadFile(valkeySecretPath); err == nil {
		valkeyAdminPass = strings.TrimSpace(string(raw))
	}

	if err := seedIfMissing(filepath.Join(paths.ValkeyDir(), "valkey.conf"), func() ([]byte, error) {
		return []byte("databases 256\naclfile /etc/valkey/users.acl\nappendonly no\nsave \"\"\n"), nil
	}, 0o644); err != nil {
		return Config{}, err
	}

	if err := seedIfMissing(filepath.Join(paths.ValkeyDir(), "users.acl"), func() ([]byte, error) {
		if valkeyAdminPass != "" {
			return []byte(fmt.Sprintf("user default on nopass -@all +ping\nuser woodev_admin on >%s ~* &* +@all\n", valkeyAdminPass)), nil
		}
		return []byte("user default on nopass -@all +ping\n"), nil
	}, 0o644); err != nil {
		return Config{}, err
	}

	defaultNginxConf := fmt.Sprintf(`# WooDev default fallback server (returns 404 for unknown hosts)
server {
    listen %d default_server;
    listen [::]:%d default_server;
    server_name _;
    return 404 "WooDev: no site configured for this host.\n";
}
`, cfg.HTTPPort, cfg.HTTPPort)
	if err := seedIfMissing(filepath.Join(paths.NginxDir(), "00-default.conf"), func() ([]byte, error) {
		return []byte(defaultNginxConf), nil
	}, 0o644); err != nil {
		return Config{}, err
	}

	poolsDir := filepath.Join(paths.PHPDir(), cfg.DefaultRuntimeID, "pools")
	if err := seedIfMissing(filepath.Join(poolsDir, "00-global.conf"), func() ([]byte, error) {
		return []byte("[global]\nerror_log = /proc/self/fd/2\ndaemonize = no\n"), nil
	}, 0o644); err != nil {
		return Config{}, err
	}
	if err := seedIfMissing(filepath.Join(poolsDir, "01-default.conf"), func() ([]byte, error) {
		return []byte(fmt.Sprintf("[woodev_default]\nuser = www-data\ngroup = www-data\nlisten = /run/woodev-fpm/%s-default.sock\nlisten.owner = 101\nlisten.group = 101\nlisten.mode = 0660\npm = ondemand\npm.max_children = 2\npm.process_idle_timeout = 10s\n", cfg.DefaultRuntimeID)), nil
	}, 0o644); err != nil {
		return Config{}, err
	}

	// Seed default PHP runtime row in SQLite (idempotent).
	now := time.Now().UTC().Format(time.RFC3339Nano)
	phpVer := strings.TrimPrefix(cfg.DefaultRuntimeID, "php-")
	imageTag := fmt.Sprintf("woodev/%s:local", cfg.DefaultRuntimeID)
	if _, err := st.Writer().ExecContext(ctx,
		`INSERT OR IGNORE INTO runtimes(id, php_version, profile, image_tag, dockerfile_hash, is_default, config_json, status, created_at, updated_at)
		 VALUES(?, ?, 'standard', ?, '', 1, '{}', 'pending', ?, ?)`,
		cfg.DefaultRuntimeID, phpVer, imageTag, now, now,
	); err != nil {
		return Config{}, core.ExternalError("sqlite", "failed to seed default runtime row", "", err)
	}

	cfg.Initialized = true
	if err := svc.Save(ctx, cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func seedIfMissing(path string, gen func() ([]byte, error), mode os.FileMode) error {
	if _, err := os.Stat(path); err == nil {
		return nil // already exists — never overwrite
	} else if !errors.Is(err, os.ErrNotExist) {
		return core.ExternalError("fs", fmt.Sprintf("cannot stat %s", path), "", err)
	}
	data, err := gen()
	if err != nil {
		return err
	}
	if err := fsutil.AtomicWrite(path, data, mode); err != nil {
		return core.ExternalError("fs", fmt.Sprintf("cannot write %s", path), "", err)
	}
	return nil
}

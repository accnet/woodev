package core

import (
	"os"
	"path/filepath"
	"strings"
)

// EnvWorkspace overrides the default ~/WooDev workspace root.
const EnvWorkspace = "WOODEV_WORKSPACE"

// EnvSocket overrides the Unix domain socket path for CLI <-> daemon RPC.
const EnvSocket = "WOODEV_SOCKET"

// Paths standardizes every directory and file path owned by WooDev.
type Paths struct {
	Root string
}

// ResolvePaths resolves the WooDev workspace root in precedence order:
// 1. explicit flag value
// 2. WOODEV_WORKSPACE environment variable
// 3. ~/WooDev
func ResolvePaths(flagRoot string) (Paths, error) {
	root := strings.TrimSpace(flagRoot)
	if root == "" {
		root = strings.TrimSpace(os.Getenv(EnvWorkspace))
	}
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Paths{}, ExternalError("os", "cannot determine user home directory", "Set WOODEV_WORKSPACE or --workspace explicitly.", err)
		}
		root = filepath.Join(home, "WooDev")
	}
	if strings.HasPrefix(root, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return Paths{}, ExternalError("os", "cannot expand home directory", "Pass an absolute workspace path.", err)
		}
		root = filepath.Join(home, strings.TrimPrefix(root, "~/"))
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return Paths{}, ValidationError("workspace", "invalid workspace path", "Provide a valid filesystem path.", err)
	}
	return Paths{Root: filepath.Clean(abs)}, nil
}

func (p Paths) SitesDir() string      { return filepath.Join(p.Root, "sites") }
func (p Paths) SiteDir(slug string) string { return filepath.Join(p.SitesDir(), slug) }
func (p Paths) BackupsDir() string    { return filepath.Join(p.Root, "backups") }
func (p Paths) StateDir() string      { return filepath.Join(p.Root, "state") }
func (p Paths) DBPath() string        { return filepath.Join(p.StateDir(), "woodev.db") }
func (p Paths) LockPath() string      { return filepath.Join(p.StateDir(), "woodev.lock") }
func (p Paths) SecretsPath() string   { return filepath.Join(p.StateDir(), "secrets.json") }
func (p Paths) CADir() string         { return filepath.Join(p.StateDir(), "ca") }
func (p Paths) LogFilePath() string   { return filepath.Join(p.StateDir(), "woodev.log") }
func (p Paths) GeneratedDir() string  { return filepath.Join(p.Root, "generated") }
func (p Paths) ComposeDir() string    { return filepath.Join(p.GeneratedDir(), "compose") }
func (p Paths) ComposeFile() string   { return filepath.Join(p.ComposeDir(), "compose.yaml") }
func (p Paths) NginxDir() string      { return filepath.Join(p.GeneratedDir(), "nginx") }
func (p Paths) PHPDir() string        { return filepath.Join(p.GeneratedDir(), "php") }
func (p Paths) ValkeyDir() string     { return filepath.Join(p.GeneratedDir(), "valkey") }
func (p Paths) CacheDir() string      { return filepath.Join(p.Root, "cache") }
func (p Paths) WPCacheDir() string    { return filepath.Join(p.CacheDir(), "wp") }

// SocketPath returns the Unix socket path: WOODEV_SOCKET -> $XDG_RUNTIME_DIR/woodev.sock -> state/woodev.sock.
func (p Paths) SocketPath() string {
	if s := strings.TrimSpace(os.Getenv(EnvSocket)); s != "" {
		return filepath.Clean(s)
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" {
		return filepath.Join(xdg, "woodev.sock")
	}
	return filepath.Join(p.StateDir(), "woodev.sock")
}

package wordpress

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
)

const (
	// DisabledPluginsDirName is the sibling directory used when temporarily disabling all WP plugins (WP-10).
	DisabledPluginsDirName = "plugins.woodev-disabled"
	recoveryStateFileName  = "wp-recovery.json"
)

// RecoveryState persists reversible WP recovery metadata under sites/<slug>/conf/wp-recovery.json.
type RecoveryState struct {
	DisabledPluginsAt string `json:"disabled_plugins_at,omitempty"`
	PreviousTheme     string `json:"previous_theme,omitempty"`
	SwitchedThemeAt   string `json:"switched_theme_at,omitempty"`
	LastPasswordReset string `json:"last_password_reset,omitempty"`
	LastBackupFile    string `json:"last_backup_file,omitempty"`
}

// RecoveryStatus summarizes current WP recovery & tool state for the UI/API.
type RecoveryStatus struct {
	PluginsDisabled bool   `json:"plugins_disabled"`
	PreviousTheme   string `json:"previous_theme,omitempty"`
	ActiveTheme     string `json:"active_theme,omitempty"`
	AdminUser       string `json:"admin_user,omitempty"`
	LastBackupFile  string `json:"last_backup_file,omitempty"`
}

// ClearCacheResult details which cache layers were flushed for a site.
type ClearCacheResult struct {
	RedisFlushed     bool   `json:"redis_flushed"`
	ObjectFlushed    bool   `json:"object_flushed"`
	TransientFlushed bool   `json:"transient_flushed"`
	RewriteFlushed   bool   `json:"rewrite_flushed"`
	Summary          string `json:"summary"`
}

// ResetAdminPasswordResult holds the generated/applied admin password and pre-reset backup path.
type ResetAdminPasswordResult struct {
	AdminUser   string `json:"admin_user"`
	NewPassword string `json:"new_password"`
	BackupFile  string `json:"backup_file,omitempty"`
}

// LoadRecoveryState reads sites/<slug>/conf/wp-recovery.json (returns empty state if absent).
func LoadRecoveryState(siteDir string) (RecoveryState, error) {
	p, err := fsutil.SafeJoin(siteDir, filepath.Join("conf", recoveryStateFileName))
	if err != nil {
		return RecoveryState{}, err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RecoveryState{}, nil
		}
		return RecoveryState{}, err
	}
	var st RecoveryState
	if err := json.Unmarshal(raw, &st); err != nil {
		return RecoveryState{}, nil
	}
	return st, nil
}

// SaveRecoveryState atomically writes sites/<slug>/conf/wp-recovery.json.
func SaveRecoveryState(siteDir string, st RecoveryState) error {
	p, err := fsutil.SafeJoin(siteDir, filepath.Join("conf", recoveryStateFileName))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.AtomicWrite(p, append(raw, '\n'), 0o600)
}

// ArePluginsDisabled returns true if wp-content/plugins.woodev-disabled exists as a real directory.
func ArePluginsDisabled(siteDir string) bool {
	p, err := fsutil.SafeJoin(siteDir, filepath.Join("public", "wp-content", DisabledPluginsDirName))
	if err != nil {
		return false
	}
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0
}

// DisableAllPlugins moves wp-content/plugins -> wp-content/plugins.woodev-disabled and creates an empty
// wp-content/plugins directory so WordPress boots cleanly with zero plugins (reversible via RestoreAllPlugins).
func DisableAllPlugins(siteDir string) error {
	wpContent, err := fsutil.SafeJoin(siteDir, filepath.Join("public", "wp-content"))
	if err != nil {
		return err
	}
	pluginsDir, err := fsutil.SafeJoin(wpContent, "plugins")
	if err != nil {
		return err
	}
	disabledDir, err := fsutil.SafeJoin(wpContent, DisabledPluginsDirName)
	if err != nil {
		return err
	}

	if fi, err := os.Lstat(disabledDir); err == nil {
		if fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
			return core.PreconditionError("plugins are already disabled for recovery", "Use 'Restore Plugins' to undo.", nil)
		}
		return core.PreconditionError("unexpected non-directory at plugins.woodev-disabled", "", nil)
	}

	fi, err := os.Lstat(pluginsDir)
	if err != nil {
		return core.NotFoundError("wp-content/plugins", pluginsDir, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return core.PreconditionError("wp-content/plugins is not a regular directory", "", nil)
	}

	if err := os.Rename(pluginsDir, disabledDir); err != nil {
		return core.ExternalError("fs", "failed moving wp-content/plugins aside", "", err)
	}
	if err := os.MkdirAll(pluginsDir, 0o775); err != nil {
		// Best-effort undo on error.
		_ = os.Rename(disabledDir, pluginsDir)
		return core.ExternalError("fs", "failed creating empty wp-content/plugins placeholder", "", err)
	}
	// Create standard WordPress silence index.php inside empty placeholder.
	_ = fsutil.AtomicWrite(filepath.Join(pluginsDir, "index.php"), []byte("<?php\n// Silence is golden.\n"), 0o664)

	st, _ := LoadRecoveryState(siteDir)
	st.DisabledPluginsAt = time.Now().UTC().Format(time.RFC3339)
	_ = SaveRecoveryState(siteDir, st)
	return nil
}

// RestoreAllPlugins reverses DisableAllPlugins by moving wp-content/plugins.woodev-disabled back to wp-content/plugins.
func RestoreAllPlugins(siteDir string) error {
	wpContent, err := fsutil.SafeJoin(siteDir, filepath.Join("public", "wp-content"))
	if err != nil {
		return err
	}
	pluginsDir, err := fsutil.SafeJoin(wpContent, "plugins")
	if err != nil {
		return err
	}
	disabledDir, err := fsutil.SafeJoin(wpContent, DisabledPluginsDirName)
	if err != nil {
		return err
	}

	fi, err := os.Lstat(disabledDir)
	if err != nil {
		return core.PreconditionError("plugins are not currently disabled in recovery mode", "", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return core.PreconditionError("plugins.woodev-disabled is not a regular directory", "", nil)
	}

	// Verify placeholder wp-content/plugins contains no newly installed plugins before replacing it.
	if pfi, err := os.Lstat(pluginsDir); err == nil {
		if pfi.Mode()&os.ModeSymlink != 0 {
			return core.PreconditionError("wp-content/plugins is a symlink; refusing automatic overwrite", "", nil)
		}
		entries, err := os.ReadDir(pluginsDir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Name() != "index.php" {
				return core.PreconditionError(
					fmt.Sprintf("wp-content/plugins contains new entry %q; remove it first to safely restore disabled plugins", e.Name()),
					"Or manually merge wp-content/plugins.woodev-disabled.",
					nil,
				)
			}
		}
		if err := fsutil.SafeRemoveAll(wpContent, pluginsDir); err != nil {
			return core.ExternalError("fs", "failed removing empty plugins placeholder", "", err)
		}
	}

	if err := os.Rename(disabledDir, pluginsDir); err != nil {
		return core.ExternalError("fs", "failed restoring wp-content/plugins", "", err)
	}

	st, _ := LoadRecoveryState(siteDir)
	st.DisabledPluginsAt = ""
	_ = SaveRecoveryState(siteDir, st)
	return nil
}

// SelectDefaultTheme picks the best installed core default WordPress theme from an installed theme list.
func SelectDefaultTheme(installed []string, active string) (string, error) {
	clean := make([]string, 0, len(installed))
	present := make(map[string]bool, len(installed))
	for _, t := range installed {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		clean = append(clean, t)
		present[t] = true
	}
	if len(clean) == 0 {
		return "", core.PreconditionError("no installed WordPress themes found", "", nil)
	}
	preferred := []string{
		"twentytwentyfive",
		"twentytwentyfour",
		"twentytwentythree",
		"twentytwentytwo",
		"twentytwentyone",
		"twentytwenty",
	}
	for _, p := range preferred {
		if present[p] {
			return p, nil
		}
	}
	for _, t := range clean {
		if strings.HasPrefix(t, "twenty") {
			return t, nil
		}
	}
	for _, t := range clean {
		if t != active {
			return t, nil
		}
	}
	return clean[0], nil
}

// GenerateRandomPassword returns a strong, URL-safe, shell-safe random password of the requested length.
func GenerateRandomPassword(length int) (string, error) {
	if length < 12 {
		length = 20
	}
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!@#%^*_-"
	maxIdx := big.NewInt(int64(len(alphabet)))
	out := make([]byte, length)
	for i := range out {
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out), nil
}

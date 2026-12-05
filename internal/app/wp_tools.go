package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/wordpress"
)

func (d *Daemon) requireReadyWPSite(ctx context.Context, slug string) (*site.Site, string, error) {
	s, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		return nil, "", err
	}
	if s.Kind == site.KindBlank {
		return nil, "", core.PreconditionError("WP tools & recovery are only available for WordPress/WooCommerce sites", "", nil)
	}
	siteDir, err := fsutil.SafeJoin(d.cfg.Paths.SitesDir(), s.Slug)
	if err != nil {
		return nil, "", err
	}
	return s, siteDir, nil
}

// runSiteWPCLIOutput runs WP-CLI as non-root `<uid>:<uid>` and returns stdout.
func (d *Daemon) runSiteWPCLIOutput(ctx context.Context, s *site.Site, wpArgs ...string) (string, error) {
	if s.UID < 20001 || s.UID > 59999 {
		return "", core.PreconditionError(fmt.Sprintf("invalid site UID %d", s.UID), "", nil)
	}
	cfg, _ := d.settings.Load(ctx, d.cfg.Paths.Root)
	list, err := d.docker.ListContainers(ctx, cfg.ProjectName)
	if err != nil {
		return "", err
	}
	var cid string
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == s.RuntimeID && c.State == "running" {
			cid = c.ID
			break
		}
	}
	if cid == "" {
		return "", core.PreconditionError(fmt.Sprintf("PHP runtime %q is not running", s.RuntimeID), "Start the stack first.", nil)
	}
	home := fmt.Sprintf("/srv/sites/%s/tmp", s.Slug)
	res, err := d.docker.Exec(ctx, cid, docker.ExecConfig{
		User:       fmt.Sprintf("%d:%d", s.UID, s.UID),
		WorkingDir: fmt.Sprintf("/srv/sites/%s/public", s.Slug),
		Env:        []string{"HOME=" + home, "WP_CLI_CACHE_DIR=" + home + "/.wp-cli/cache"},
		Cmd:        append([]string{"wp"}, wpArgs...),
	})
	if err != nil {
		return "", core.ExternalError("wp-cli", "failed executing wp-cli", "", err)
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		return "", core.ExternalError("wp-cli", fmt.Sprintf("wp %s failed (exit %d): %s", strings.Join(wpArgs, " "), res.ExitCode, msg), "", nil)
	}
	return strings.TrimSpace(res.Stdout), nil
}

// GetSiteWPRecoveryStatus inspects recovery state (plugins disabled, active/previous theme, admin user) (WP-10).
func (d *Daemon) GetSiteWPRecoveryStatus(ctx context.Context, slug string) (wordpress.RecoveryStatus, error) {
	s, siteDir, err := d.requireReadyWPSite(ctx, slug)
	if err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	st, _ := wordpress.LoadRecoveryState(siteDir)
	adminUser := "admin"
	if u, err := d.siteRepo.GetSecret(ctx, s.ID, site.SecretWPAdminUser); err == nil && strings.TrimSpace(u) != "" {
		adminUser = strings.TrimSpace(u)
	}
	out := wordpress.RecoveryStatus{
		PluginsDisabled: wordpress.ArePluginsDisabled(siteDir),
		PreviousTheme:   st.PreviousTheme,
		AdminUser:       adminUser,
		LastBackupFile:  st.LastBackupFile,
	}
	if s.Lifecycle == site.LifecycleReady {
		if active, err := d.runSiteWPCLIOutput(ctx, s, "theme", "list", "--status=active", "--field=name", "--skip-plugins"); err == nil {
			lines := strings.Split(strings.TrimSpace(active), "\n")
			if len(lines) > 0 {
				out.ActiveTheme = strings.TrimSpace(lines[0])
			}
		}
	}
	return out, nil
}

// ClearSiteCaches flushes Valkey/Redis DB (if enabled), WP object cache, WP transients, and rewrite rules (WP-10).
func (d *Daemon) ClearSiteCaches(ctx context.Context, slug string) (wordpress.ClearCacheResult, error) {
	s, _, err := d.requireReadyWPSite(ctx, slug)
	if err != nil {
		return wordpress.ClearCacheResult{}, err
	}
	if s.Lifecycle != site.LifecycleReady {
		return wordpress.ClearCacheResult{}, core.PreconditionError("site must be enabled/ready to clear caches", "", nil)
	}
	d.fixSiteTmpACLMask(ctx, s)

	res := wordpress.ClearCacheResult{}
	var cleared []string

	if s.RedisEnabled {
		if err := d.FlushSiteRedis(ctx, s.Slug); err != nil {
			return res, err
		}
		res.RedisFlushed = true
		cleared = append(cleared, fmt.Sprintf("Valkey DB #%d", s.RedisDB))
	}

	if _, err := d.runSiteWPCLIOutput(ctx, s, "cache", "flush"); err != nil {
		return res, err
	}
	res.ObjectFlushed = true
	cleared = append(cleared, "object cache")

	if _, err := d.runSiteWPCLIOutput(ctx, s, "transient", "delete", "--all"); err != nil {
		return res, err
	}
	res.TransientFlushed = true
	cleared = append(cleared, "transients")

	if _, err := d.runSiteWPCLIOutput(ctx, s, "rewrite", "flush", "--hard"); err != nil {
		// Retry without --hard in case nginx/.htaccess isn't writable or relevant.
		if _, err2 := d.runSiteWPCLIOutput(ctx, s, "rewrite", "flush"); err2 != nil {
			return res, err2
		}
	}
	res.RewriteFlushed = true
	cleared = append(cleared, "rewrite rules")

	res.Summary = "Cleared " + strings.Join(cleared, ", ") + "."
	d.logger.Info("cleared site caches", "op", "wp.clear_cache", "site", s.Slug, "summary", res.Summary)
	return res, nil
}

// DisableSitePlugins safely moves wp-content/plugins aside so WP boots without plugins (reversible via RestoreSitePlugins).
func (d *Daemon) DisableSitePlugins(ctx context.Context, slug string) (wordpress.RecoveryStatus, error) {
	s, siteDir, err := d.requireReadyWPSite(ctx, slug)
	if err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	if err := wordpress.DisableAllPlugins(siteDir); err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	_ = d.FixSitePermissions(ctx, s.Slug)
	d.logger.Info("disabled all plugins (recovery)", "op", "wp.plugins_disable", "site", s.Slug)
	return d.GetSiteWPRecoveryStatus(ctx, slug)
}

// RestoreSitePlugins undoes DisableSitePlugins by restoring wp-content/plugins.woodev-disabled.
func (d *Daemon) RestoreSitePlugins(ctx context.Context, slug string) (wordpress.RecoveryStatus, error) {
	s, siteDir, err := d.requireReadyWPSite(ctx, slug)
	if err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	if err := wordpress.RestoreAllPlugins(siteDir); err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	_ = d.FixSitePermissions(ctx, s.Slug)
	d.logger.Info("restored plugins (recovery undo)", "op", "wp.plugins_restore", "site", s.Slug)
	return d.GetSiteWPRecoveryStatus(ctx, slug)
}

// SwitchSiteDefaultTheme switches the site to an installed core default theme and remembers the previous theme for 1-click Undo.
func (d *Daemon) SwitchSiteDefaultTheme(ctx context.Context, slug string) (wordpress.RecoveryStatus, error) {
	s, siteDir, err := d.requireReadyWPSite(ctx, slug)
	if err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	if s.Lifecycle != site.LifecycleReady {
		return wordpress.RecoveryStatus{}, core.PreconditionError("site must be enabled/ready to switch theme", "", nil)
	}
	d.fixSiteTmpACLMask(ctx, s)

	activeRaw, err := d.runSiteWPCLIOutput(ctx, s, "theme", "list", "--status=active", "--field=name", "--skip-plugins")
	if err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	active := strings.TrimSpace(strings.Split(activeRaw, "\n")[0])

	installedRaw, err := d.runSiteWPCLIOutput(ctx, s, "theme", "list", "--field=name", "--skip-plugins")
	if err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	var installed []string
	for _, line := range strings.Split(installedRaw, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			installed = append(installed, t)
		}
	}
	target, err := wordpress.SelectDefaultTheme(installed, active)
	if err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	if target == active {
		return d.GetSiteWPRecoveryStatus(ctx, slug)
	}

	if _, err := d.runSiteWPCLIOutput(ctx, s, "theme", "activate", target, "--skip-plugins"); err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	st, _ := wordpress.LoadRecoveryState(siteDir)
	if st.PreviousTheme == "" && active != "" {
		st.PreviousTheme = active
	}
	st.SwitchedThemeAt = time.Now().UTC().Format(time.RFC3339)
	_ = wordpress.SaveRecoveryState(siteDir, st)

	d.logger.Info("switched to default theme (recovery)", "op", "wp.theme_default", "site", s.Slug, "from", active, "to", target)
	return d.GetSiteWPRecoveryStatus(ctx, slug)
}

// RestoreSitePreviousTheme restores the previously active theme recorded by SwitchSiteDefaultTheme.
func (d *Daemon) RestoreSitePreviousTheme(ctx context.Context, slug string) (wordpress.RecoveryStatus, error) {
	s, siteDir, err := d.requireReadyWPSite(ctx, slug)
	if err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	if s.Lifecycle != site.LifecycleReady {
		return wordpress.RecoveryStatus{}, core.PreconditionError("site must be enabled/ready to restore theme", "", nil)
	}
	st, err := wordpress.LoadRecoveryState(siteDir)
	if err != nil || strings.TrimSpace(st.PreviousTheme) == "" {
		return wordpress.RecoveryStatus{}, core.PreconditionError("no previous theme recorded to restore", "", nil)
	}
	d.fixSiteTmpACLMask(ctx, s)
	if _, err := d.runSiteWPCLIOutput(ctx, s, "theme", "activate", st.PreviousTheme, "--skip-plugins"); err != nil {
		return wordpress.RecoveryStatus{}, err
	}
	restored := st.PreviousTheme
	st.PreviousTheme = ""
	st.SwitchedThemeAt = ""
	_ = wordpress.SaveRecoveryState(siteDir, st)
	d.logger.Info("restored previous theme (recovery undo)", "op", "wp.theme_restore", "site", s.Slug, "theme", restored)
	return d.GetSiteWPRecoveryStatus(ctx, slug)
}

// ResetSiteWPAdminPassword takes an automatic pre-reset SQL safety backup, resets the WP admin password via non-root WP-CLI,
// and updates site_secrets so the Overview Reveal button stays in sync (WP-10).
func (d *Daemon) ResetSiteWPAdminPassword(ctx context.Context, slug, customPass string) (wordpress.ResetAdminPasswordResult, error) {
	s, siteDir, err := d.requireReadyWPSite(ctx, slug)
	if err != nil {
		return wordpress.ResetAdminPasswordResult{}, err
	}
	if s.Lifecycle != site.LifecycleReady {
		return wordpress.ResetAdminPasswordResult{}, core.PreconditionError("site must be enabled/ready to reset admin password", "", nil)
	}

	newPass := strings.TrimSpace(customPass)
	if newPass == "" {
		newPass, err = wordpress.GenerateRandomPassword(20)
		if err != nil {
			return wordpress.ResetAdminPasswordResult{}, err
		}
	} else if len(newPass) < 8 {
		return wordpress.ResetAdminPasswordResult{}, core.ValidationError("password", "admin password must be at least 8 characters", "", nil)
	}

	adminUser := "admin"
	if u, err := d.siteRepo.GetSecret(ctx, s.ID, site.SecretWPAdminUser); err == nil && strings.TrimSpace(u) != "" {
		adminUser = strings.TrimSpace(u)
	}

	// Automatic pre-reset safety DB backup (AC: every recovery action has undo or backup).
	backupFile := ""
	if d.dbMgr != nil {
		bDir, err := fsutil.SafeJoin(d.cfg.Paths.BackupsDir(), s.Slug)
		if err == nil {
			_ = os.MkdirAll(bDir, 0o755)
			name := fmt.Sprintf("%s-pre-pwreset-%s.sql.gz", s.Slug, time.Now().UTC().Format("20060102-150405"))
			dst := filepath.Join(bDir, name)
			if _, bErr := d.dbMgr.ExportSQLGzipToFile(ctx, s.DBName, dst, nil); bErr == nil {
				backupFile = name
			}
		}
	}

	d.fixSiteTmpACLMask(ctx, s)
	if _, err := d.runSiteWPCLIOutput(ctx, s, "user", "update", adminUser, "--user_pass="+newPass, "--skip-email", "--skip-plugins"); err != nil {
		return wordpress.ResetAdminPasswordResult{}, err
	}
	if err := d.siteRepo.SetSecret(ctx, s.ID, site.SecretWPAdminPassword, newPass); err != nil {
		return wordpress.ResetAdminPasswordResult{}, err
	}

	st, _ := wordpress.LoadRecoveryState(siteDir)
	st.LastPasswordReset = time.Now().UTC().Format(time.RFC3339)
	if backupFile != "" {
		st.LastBackupFile = backupFile
	}
	_ = wordpress.SaveRecoveryState(siteDir, st)

	d.logger.Info("reset WP admin password", "op", "wp.reset_admin_password", "site", s.Slug, "user", adminUser, "backup", backupFile)
	return wordpress.ResetAdminPasswordResult{
		AdminUser:   adminUser,
		NewPassword: newPass,
		BackupFile:  backupFile,
	}, nil
}

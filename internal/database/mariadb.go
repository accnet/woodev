package database

import (
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
)

var (
	managedDBRe   = regexp.MustCompile(`^wp_[a-z0-9_]{2,56}$`)
	managedUserRe = regexp.MustCompile(`^u_[a-z0-9_]{2,30}$`)
	safePassRe    = regexp.MustCompile(`^[A-Za-z0-9_\-]{16,128}$`)
)

// Manager provisions and manages per-site MariaDB databases and users inside the shared mariadb container (DB-01).
type Manager struct {
	Paths   core.Paths
	Project string
	Docker  docker.Engine
}

// NewManager creates a MariaDB manager scoped to workspace paths and compose project.
func NewManager(paths core.Paths, project string, eng docker.Engine) *Manager {
	if strings.TrimSpace(project) == "" {
		project = "woodev"
	}
	return &Manager{
		Paths:   paths,
		Project: project,
		Docker:  eng,
	}
}

// ValidateManagedDB ensures dbName strictly matches WooDev's managed `wp_*` naming (prevents dropping system/foreign DBs).
func ValidateManagedDB(dbName string) error {
	if !managedDBRe.MatchString(dbName) {
		return core.ValidationError("db_name", fmt.Sprintf("database name %q is not a valid WooDev-managed identifier", dbName), "Managed databases must match ^wp_[a-z0-9_]{2,56}$.", nil)
	}
	return nil
}

// ValidateManagedUser ensures dbUser strictly matches WooDev's managed `u_*` naming.
func ValidateManagedUser(dbUser string) error {
	if !managedUserRe.MatchString(dbUser) {
		return core.ValidationError("db_user", fmt.Sprintf("database user %q is not a valid WooDev-managed identifier", dbUser), "Managed DB users must match ^u_[a-z0-9_]{2,30}$.", nil)
	}
	return nil
}

// ProvisionSiteDB idempotently creates `wp_<slug>` (utf8mb4) and `u_<slug>@'%'` with grants scoped strictly to that DB (DB-01).
func (m *Manager) ProvisionSiteDB(ctx context.Context, dbName, dbUser, password string) error {
	if err := ValidateManagedDB(dbName); err != nil {
		return err
	}
	if err := ValidateManagedUser(dbUser); err != nil {
		return err
	}
	if !safePassRe.MatchString(password) {
		return core.ValidationError("db_password", "invalid generated database password format", "Use 16..128 alphanumeric characters.", nil)
	}

	sql := fmt.Sprintf(
		"CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\n"+
			"CREATE USER IF NOT EXISTS '%s'@'%%' IDENTIFIED BY '%s';\n"+
			"ALTER USER '%s'@'%%' IDENTIFIED BY '%s';\n"+
			"REVOKE ALL PRIVILEGES, GRANT OPTION FROM '%s'@'%%';\n"+
			"GRANT ALL PRIVILEGES ON `%s`.* TO '%s'@'%%';\n"+
			"FLUSH PRIVILEGES;\n",
		dbName, dbUser, password, dbUser, password, dbUser, dbName, dbUser,
	)
	_, err := m.execRootSQL(ctx, sql)
	return err
}

// DropSiteDB safely drops a WooDev-managed database and user (refuses any non-wp_/non-u_ identifier).
func (m *Manager) DropSiteDB(ctx context.Context, dbName, dbUser string) error {
	if err := ValidateManagedDB(dbName); err != nil {
		return err
	}
	if err := ValidateManagedUser(dbUser); err != nil {
		return err
	}
	sql := fmt.Sprintf(
		"DROP DATABASE IF EXISTS `%s`;\n"+
			"DROP USER IF EXISTS '%s'@'%%';\n"+
			"FLUSH PRIVILEGES;\n",
		dbName, dbUser,
	)
	_, err := m.execRootSQL(ctx, sql)
	return err
}

// ExportSQLGzip dumps a managed database into a gzip-compressed file atomically (used by SITE-08 export-before-delete).
func (m *Manager) ExportSQLGzip(ctx context.Context, dbName, dstPath string) error {
	if err := ValidateManagedDB(dbName); err != nil {
		return err
	}
	cid, rootPass, err := m.findMariaDBAndPass(ctx)
	if err != nil {
		return err
	}
	res, err := m.Docker.Exec(ctx, cid, docker.ExecConfig{
		User: "0:0",
		Env:  []string{"MYSQL_PWD=" + rootPass},
		Cmd: []string{
			"mariadb-dump",
			"-u", "root",
			"--single-transaction",
			"--quick",
			"--routines",
			"--triggers",
			"--default-character-set=utf8mb4",
			dbName,
		},
	})
	if err != nil {
		return core.ExternalError("mariadb-dump", "failed executing mariadb-dump", "Verify MariaDB container is running.", err)
	}
	if res.ExitCode != 0 {
		return core.ExternalError("mariadb-dump", fmt.Sprintf("mariadb-dump failed (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Stderr)), "Check database state.", nil)
	}

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return core.ExternalError("fs", "cannot create backup export directory", "", err)
	}
	tmpPath := dstPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return core.ExternalError("fs", "cannot create temporary SQL export file", "", err)
	}
	gw := gzip.NewWriter(f)
	if _, err := gw.Write([]byte(res.Stdout)); err != nil {
		_ = gw.Close()
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := gw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, dstPath)
}

func (m *Manager) execRootSQL(ctx context.Context, sql string) (string, error) {
	cid, rootPass, err := m.findMariaDBAndPass(ctx)
	if err != nil {
		return "", err
	}
	res, err := m.Docker.Exec(ctx, cid, docker.ExecConfig{
		User:  "0:0",
		Env:   []string{"MYSQL_PWD=" + rootPass},
		Cmd:   []string{"mariadb", "-u", "root", "--batch", "--raw"},
		Stdin: strings.NewReader(sql),
	})
	if err != nil {
		return "", core.ExternalError("mariadb", "failed executing MariaDB command", "Verify MariaDB container is running.", err)
	}
	if res.ExitCode != 0 {
		return "", core.ExternalError("mariadb", fmt.Sprintf("MariaDB error (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Stderr)), "Check MariaDB container health and credentials.", nil)
	}
	return res.Stdout, nil
}

func (m *Manager) findMariaDBAndPass(ctx context.Context) (string, string, error) {
	if m.Docker == nil {
		return "", "", core.PreconditionError("docker engine unavailable", "", nil)
	}
	passPath := filepath.Join(m.Paths.StateDir(), "secrets", "mariadb_root_password")
	raw, err := os.ReadFile(passPath)
	if err != nil {
		return "", "", core.PreconditionError("MariaDB root secret missing in state/secrets/mariadb_root_password", "Initialize workspace first.", err)
	}
	rootPass := strings.TrimSpace(string(raw))
	if rootPass == "" {
		return "", "", core.PreconditionError("MariaDB root secret file is empty", "Re-initialize workspace.", nil)
	}

	list, err := m.Docker.ListContainers(ctx, m.Project)
	if err != nil {
		return "", "", err
	}
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == "mariadb" {
			if c.State != "running" {
				return "", "", core.PreconditionError(fmt.Sprintf("mariadb container is not running (state=%s)", c.State), "Start MariaDB service first.", nil)
			}
			return c.ID, rootPass, nil
		}
	}
	return "", "", core.PreconditionError(fmt.Sprintf("mariadb container not found in project %q", m.Project), "Ensure the shared stack is started.", nil)
}

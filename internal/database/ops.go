package database

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/accnet/woodev/internal/core"
)

// DBStats summarizes table count and disk usage for a managed MariaDB database (DB-12).
type DBStats struct {
	DBName     string `json:"db_name"`
	TableCount int    `json:"table_count"`
	SizeBytes  int64  `json:"size_bytes"`
	HumanSize  string `json:"human_size"`
}

// SiteDBInfo aggregates connection details, storage stats, and saved SQL dumps for a site (DB-12 / DB-14).
type SiteDBInfo struct {
	DBName        string            `json:"db_name"`
	DBUser        string            `json:"db_user"`
	InternalHost  string            `json:"internal_host"`
	InternalPort  int               `json:"internal_port"`
	HostPublished bool              `json:"host_published"`
	HostAddr      string            `json:"host_addr"`
	HostPort      int               `json:"host_port"`
	Stats         DBStats           `json:"stats"`
	Exports       []ExportFileEntry `json:"exports"`
}

// Stats queries information_schema.TABLES for table count and byte size of `dbName`.
func (m *Manager) Stats(ctx context.Context, dbName string) (DBStats, error) {
	if err := ValidateManagedDB(dbName); err != nil {
		return DBStats{}, err
	}
	out, err := m.execRootSQL(ctx, fmt.Sprintf(
		"SELECT COUNT(*), COALESCE(SUM(data_length + index_length), 0) FROM information_schema.TABLES WHERE TABLE_SCHEMA = '%s';",
		dbName,
	))
	if err != nil {
		return DBStats{DBName: dbName, HumanSize: "0 B"}, err
	}
	var tables int
	var size int64
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "COUNT") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) >= 2 {
			tables, _ = strconv.Atoi(strings.TrimSpace(parts[0]))
			size, _ = strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		}
	}
	return DBStats{
		DBName:     dbName,
		TableCount: tables,
		SizeBytes:  size,
		HumanSize:  FormatBytes(size),
	}, nil
}

// ResetSiteDB exports a mandatory pre-reset safety backup, drops & recreates `dbName` (utf8mb4),
// and re-grants `dbUser@'%'` without touching any other database (DB-12).
func (m *Manager) ResetSiteDB(ctx context.Context, dbName, dbUser, safetyBackupPath string) error {
	if err := ValidateManagedDB(dbName); err != nil {
		return err
	}
	if err := ValidateManagedUser(dbUser); err != nil {
		return err
	}
	if _, err := m.ExportSQLGzipToFile(ctx, dbName, safetyBackupPath, nil); err != nil {
		return core.ExternalError("mariadb-dump", fmt.Sprintf("pre-reset backup (%s) failed; aborting reset", filepath.Base(safetyBackupPath)), "Check MariaDB health and disk space.", err)
	}
	sql := fmt.Sprintf(
		"DROP DATABASE IF EXISTS `%s`;\n"+
			"CREATE DATABASE `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\n"+
			"GRANT ALL PRIVILEGES ON `%s`.* TO '%s'@'%%';\n"+
			"FLUSH PRIVILEGES;\n",
		dbName, dbName, dbName, dbUser,
	)
	_, err := m.execRootSQL(ctx, sql)
	return err
}

// FormatBytes formats a byte count into a clean human-readable string (e.g. "1.4 MiB").
func FormatBytes(b int64) string {
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case b >= gib:
		return fmt.Sprintf("%.2f GiB", float64(b)/float64(gib))
	case b >= mib:
		return fmt.Sprintf("%.2f MiB", float64(b)/float64(mib))
	case b >= kib:
		return fmt.Sprintf("%.1f KiB", float64(b)/float64(kib))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

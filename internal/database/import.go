package database

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
)

// ImportSummary summarizes a safe transactional SQL import (DB-11).
type ImportSummary struct {
	SafetyBackupPath string `json:"safety_backup_path"`
	BytesStreamed    int64  `json:"bytes_streamed"`
	Strategy         string `json:"strategy"` // atomic_rename | backup_and_reimport
	TablesImported   int    `json:"tables_imported"`
	DurationMs       int64  `json:"duration_ms"`
}

// ImportSQLSafe safely imports a `.sql` or `.sql.gz` file into `dbName` (DB-11, SPK-10):
//  1. Exports an automatic safety backup to `safetyBackupPath` before mutating anything.
//  2. Stages the import into a temporary database (`wp_imp_<rand>`). If the SQL file is broken,
//     MariaDB reports the exact error line, the temporary DB is dropped, and `dbName` is untouched.
//  3. If the temporary DB has only base tables, atomically swaps them into `dbName` via a single
//     `RENAME TABLE` statement. If views/triggers/routines are present (per SPK-10), drops/recreates
//     `dbName` and re-streams the validated dump, auto-restoring `safetyBackupPath` on any failure.
func (m *Manager) ImportSQLSafe(ctx context.Context, dbName, dbUser, srcPath, safetyBackupPath string, onProgress func(msg string)) (ImportSummary, error) {
	start := time.Now()
	if err := ValidateManagedDB(dbName); err != nil {
		return ImportSummary{}, err
	}
	if dbUser != "" {
		if err := ValidateManagedUser(dbUser); err != nil {
			return ImportSummary{}, err
		}
	}
	if _, err := os.Stat(srcPath); err != nil {
		return ImportSummary{}, core.ValidationError("file", fmt.Sprintf("SQL import file not found: %s", filepath.Base(srcPath)), "", err)
	}

	report := func(format string, args ...any) {
		if onProgress != nil {
			onProgress(fmt.Sprintf(format, args...))
		}
	}

	// 1. Mandatory automatic safety backup before import.
	report("Creating pre-import safety backup of %s...", dbName)
	if _, err := m.ExportSQLGzipToFile(ctx, dbName, safetyBackupPath, nil); err != nil {
		return ImportSummary{}, core.ExternalError("mariadb-dump", "pre-import safety backup failed; aborting import", "Check MariaDB health and disk space.", err)
	}
	report("Saved safety backup to %s", filepath.Base(safetyBackupPath))

	// 2. Stage import into isolated temporary DB `wp_imp_<rand>`.
	tmpDB := "wp_imp_" + shortRandHex(6)
	oldDB := "wp_old_" + shortRandHex(6)
	if _, err := m.execRootSQL(ctx, fmt.Sprintf("CREATE DATABASE `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;", tmpDB)); err != nil {
		return ImportSummary{}, err
	}
	dropTmp := true
	defer func() {
		if dropTmp {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = m.execRootSQL(cleanCtx, fmt.Sprintf("DROP DATABASE IF EXISTS `%s`;", tmpDB))
			_, _ = m.execRootSQL(cleanCtx, fmt.Sprintf("DROP DATABASE IF EXISTS `%s`;", oldDB))
		}
	}()

	report("Validating & staging SQL dump into temporary database %s...", tmpDB)
	streamed, err := m.streamFileIntoDB(ctx, tmpDB, srcPath, func(n int64) {
		report("Staged %.2f MiB SQL...", float64(n)/(1024*1024))
	})
	if err != nil {
		// dbName was NEVER touched! Report exact MariaDB line error cleanly.
		return ImportSummary{}, core.ValidationError(
			"sql",
			fmt.Sprintf("SQL import failed (original database %s untouched): %s", dbName, err.Error()),
			"Fix the SQL syntax error reported above and retry. Pre-import safety backup was also preserved.",
			err,
		)
	}

	// 3. Inspect temporary DB for views/triggers/routines (SPK-10 decision).
	tmpTables, hasComplex, err := m.inspectDBObjects(ctx, tmpDB)
	if err != nil {
		return ImportSummary{}, err
	}

	if !hasComplex {
		report("Performing atomic RENAME TABLE swap (%d tables) into %s...", len(tmpTables), dbName)
		if err := m.atomicSwapTables(ctx, dbName, tmpDB, oldDB, tmpTables); err != nil {
			return ImportSummary{}, err
		}
		_, _ = m.execRootSQL(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%s`; DROP DATABASE IF EXISTS `%s`;", oldDB, tmpDB))
		dropTmp = false
		return ImportSummary{
			SafetyBackupPath: safetyBackupPath,
			BytesStreamed:    streamed,
			Strategy:         "atomic_rename",
			TablesImported:   len(tmpTables),
			DurationMs:       time.Since(start).Milliseconds(),
		}, nil
	}

	// Fallback path for dumps containing VIEW / TRIGGER / ROUTINE (already proven valid in tmpDB!).
	report("Dump contains views/triggers/routines; applying validated import into %s...", dbName)
	_, _ = m.execRootSQL(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%s`;", tmpDB))
	if _, err := m.execRootSQL(ctx, fmt.Sprintf(
		"DROP DATABASE IF EXISTS `%s`; CREATE DATABASE `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;",
		dbName, dbName,
	)); err != nil {
		return ImportSummary{}, err
	}
	if _, err := m.streamFileIntoDB(ctx, dbName, srcPath, nil); err != nil {
		report("Direct import failed; auto-restoring safety backup %s...", filepath.Base(safetyBackupPath))
		_, _ = m.execRootSQL(context.Background(), fmt.Sprintf(
			"DROP DATABASE IF EXISTS `%s`; CREATE DATABASE `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;",
			dbName, dbName,
		))
		_, _ = m.streamFileIntoDB(context.Background(), dbName, safetyBackupPath, nil)
		return ImportSummary{}, core.ExternalError("mariadb", "SQL import failed and was restored from safety backup: "+err.Error(), "", err)
	}
	if dbUser != "" {
		_, _ = m.execRootSQL(ctx, fmt.Sprintf("GRANT ALL PRIVILEGES ON `%s`.* TO '%s'@'%%'; FLUSH PRIVILEGES;", dbName, dbUser))
	}
	dropTmp = false
	return ImportSummary{
		SafetyBackupPath: safetyBackupPath,
		BytesStreamed:    streamed,
		Strategy:         "backup_and_reimport",
		TablesImported:   len(tmpTables),
		DurationMs:       time.Since(start).Milliseconds(),
	}, nil
}

// streamFileIntoDB streams `.sql` or `.sql.gz` (detected by gzip magic header) directly into MariaDB via stdin.
func (m *Manager) streamFileIntoDB(ctx context.Context, dbName, srcPath string, onProgress func(rawBytes int64)) (int64, error) {
	cid, rootPass, err := m.findMariaDBAndPass(ctx)
	if err != nil {
		return 0, err
	}
	f, err := os.Open(srcPath)
	if err != nil {
		return 0, core.ExternalError("fs", "cannot open SQL file", "", err)
	}
	defer func() { _ = f.Close() }()

	br := bufio.NewReaderSize(f, 64*1024)
	magic, _ := br.Peek(2)
	var reader io.Reader = br
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return 0, core.ValidationError("file", "corrupt gzip SQL archive: "+err.Error(), "Verify the .sql.gz file is intact.", err)
		}
		defer func() { _ = gz.Close() }()
		reader = gz
	}

	if _, isRealDocker := m.Docker.(*docker.Client); isRealDocker {
		cmd := exec.CommandContext(ctx, "docker",
			"exec", "-i",
			"--user", "0:0",
			"-e", "MYSQL_PWD="+rootPass,
			cid,
			"mariadb",
			"-u", "root",
			"--default-character-set=utf8mb4",
			"--one-database",
			dbName,
		)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return 0, err
		}
		var stderrBuf bytes.Buffer
		cmd.Stderr = &limitedWriter{w: &stderrBuf, remain: 32 * 1024}

		if err := cmd.Start(); err != nil {
			return 0, core.ExternalError("mariadb", "failed starting mariadb import process", "", err)
		}

		buf := make([]byte, 64*1024)
		var total int64
		var lastReported int64
		var copyErr error
		for {
			if ctx.Err() != nil {
				copyErr = ctx.Err()
				break
			}
			nr, rErr := reader.Read(buf)
			if nr > 0 {
				if _, wErr := stdin.Write(buf[:nr]); wErr != nil {
					// Broken pipe typically means mariadb exited early on a SQL syntax error; let cmd.Wait surface stderr.
					break
				}
				total += int64(nr)
				if onProgress != nil && total-lastReported >= 256*1024 {
					lastReported = total
					onProgress(total)
				}
			}
			if rErr == io.EOF {
				break
			}
			if rErr != nil {
				copyErr = rErr
				break
			}
		}
		_ = stdin.Close()
		waitErr := cmd.Wait()
		if waitErr != nil {
			if ctx.Err() != nil {
				return total, ctx.Err()
			}
			msg := strings.TrimSpace(stderrBuf.String())
			if msg == "" {
				msg = waitErr.Error()
			}
			return total, fmt.Errorf("%s", msg)
		}
		if copyErr != nil {
			return total, copyErr
		}
		return total, nil
	}

	// Unit-test fallback via Engine.Exec.
	raw, err := io.ReadAll(reader)
	if err != nil {
		return 0, err
	}
	res, err := m.Docker.Exec(ctx, cid, docker.ExecConfig{
		User:  "0:0",
		Env:   []string{"MYSQL_PWD=" + rootPass},
		Cmd:   []string{"mariadb", "-u", "root", "--default-character-set=utf8mb4", "--one-database", dbName},
		Stdin: bytes.NewReader(raw),
	})
	if err != nil {
		return int64(len(raw)), err
	}
	if res.ExitCode != 0 {
		return int64(len(raw)), fmt.Errorf("%s", strings.TrimSpace(res.Stderr))
	}
	return int64(len(raw)), nil
}

func (m *Manager) inspectDBObjects(ctx context.Context, dbName string) ([]string, bool, error) {
	tablesOut, err := m.execRootSQL(ctx, fmt.Sprintf(
		"SELECT TABLE_NAME, TABLE_TYPE FROM information_schema.TABLES WHERE TABLE_SCHEMA = '%s' ORDER BY TABLE_NAME;",
		dbName,
	))
	if err != nil {
		return nil, false, err
	}
	var tables []string
	hasComplex := false
	for _, line := range strings.Split(strings.TrimSpace(tablesOut), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "TABLE_NAME") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) >= 2 && strings.EqualFold(strings.TrimSpace(parts[1]), "VIEW") {
			hasComplex = true
			continue
		}
		if parts[0] != "" {
			tables = append(tables, strings.TrimSpace(parts[0]))
		}
	}

	// Check triggers and routines.
	extraOut, err := m.execRootSQL(ctx, fmt.Sprintf(
		"SELECT (SELECT COUNT(*) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA='%s') + (SELECT COUNT(*) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA='%s');",
		dbName, dbName,
	))
	if err == nil {
		lines := strings.Split(strings.TrimSpace(extraOut), "\n")
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "0" {
			hasComplex = true
		}
	}
	return tables, hasComplex, nil
}

func (m *Manager) atomicSwapTables(ctx context.Context, prodDB, tmpDB, oldDB string, tmpTables []string) error {
	prodTables, _, err := m.inspectDBObjects(ctx, prodDB)
	if err != nil {
		return err
	}
	if len(prodTables) == 0 && len(tmpTables) == 0 {
		return nil
	}
	if _, err := m.execRootSQL(ctx, fmt.Sprintf("CREATE DATABASE `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;", oldDB)); err != nil {
		return err
	}
	var pairs []string
	for _, t := range prodTables {
		pairs = append(pairs, fmt.Sprintf("`%s`.`%s` TO `%s`.`%s`", prodDB, escapeIdent(t), oldDB, escapeIdent(t)))
	}
	for _, t := range tmpTables {
		pairs = append(pairs, fmt.Sprintf("`%s`.`%s` TO `%s`.`%s`", tmpDB, escapeIdent(t), prodDB, escapeIdent(t)))
	}
	sql := "SET FOREIGN_KEY_CHECKS=0;\nRENAME TABLE " + strings.Join(pairs, ", ") + ";\nSET FOREIGN_KEY_CHECKS=1;\n"
	_, err = m.execRootSQL(ctx, sql)
	return err
}

func escapeIdent(name string) string {
	return strings.ReplaceAll(name, "`", "``")
}

func shortRandHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Store wraps SQLite with WAL mode, 1 serialized writer, and concurrent read connections.
type Store struct {
	path   string
	writer *sql.DB
	reader *sql.DB
}

type migration struct {
	version int
	name    string
	sql     string
}

// Open opens (or creates) the SQLite database at dbPath with mode 0600, verifies integrity,
// creates a pre-migration backup when pending migrations exist on an existing DB, and runs migrations.
func Open(ctx context.Context, dbPath string) (*Store, error) {
	return openWithMigrations(ctx, dbPath, embeddedMigrations, "migrations")
}

func openWithMigrations(ctx context.Context, dbPath string, migFS fs.FS, migDir string) (*Store, error) {
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, core.ValidationError("db_path", "invalid database path", "Check workspace configuration.", err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o700); err != nil {
		return nil, core.ExternalError("sqlite", fmt.Sprintf("cannot create state directory for %q", absPath), "Check workspace permissions.", err)
	}

	preExisting := false
	if st, err := os.Stat(absPath); err == nil && st.Size() > 0 {
		preExisting = true
	}

	// Ensure file exists with 0600 before opening so SQLite never creates world-readable DB.
	f, err := os.OpenFile(absPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, core.ExternalError("sqlite", fmt.Sprintf("cannot open database file %q", absPath), "Check file permissions on state directory.", err)
	}
	_ = f.Close()
	if err := os.Chmod(absPath, 0o600); err != nil {
		return nil, core.ExternalError("sqlite", fmt.Sprintf("cannot set mode 0600 on %q", absPath), "Check file ownership.", err)
	}

	writerDSN := buildDSN(absPath, false)
	writer, err := sql.Open("sqlite", writerDSN)
	if err != nil {
		return nil, core.ExternalError("sqlite", "failed to open SQLite writer", "Inspect state/woodev.db.", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)

	if err := checkIntegrity(ctx, writer, absPath); err != nil {
		_ = writer.Close()
		return nil, err
	}

	migs, err := loadMigrations(migFS, migDir)
	if err != nil {
		_ = writer.Close()
		return nil, err
	}

	if err := applyMigrations(ctx, writer, absPath, preExisting, migs); err != nil {
		_ = writer.Close()
		return nil, err
	}

	readerDSN := buildDSN(absPath, true)
	reader, err := sql.Open("sqlite", readerDSN)
	if err != nil {
		_ = writer.Close()
		return nil, core.ExternalError("sqlite", "failed to open SQLite reader pool", "Inspect state/woodev.db.", err)
	}
	reader.SetMaxOpenConns(4)
	reader.SetMaxIdleConns(4)

	if err := reader.PingContext(ctx); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return nil, core.ExternalError("sqlite", "failed to ping SQLite reader", "Inspect state/woodev.db.", err)
	}

	return &Store{path: absPath, writer: writer, reader: reader}, nil
}

func buildDSN(absPath string, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(ON)")
	if readOnly {
		q.Add("_pragma", "query_only(ON)")
	} else {
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(NORMAL)")
	}
	return "file:" + absPath + "?" + q.Encode()
}

func checkIntegrity(ctx context.Context, db *sql.DB, absPath string) error {
	var res string
	err := db.QueryRowContext(ctx, "PRAGMA quick_check;").Scan(&res)
	if err != nil || strings.ToLower(strings.TrimSpace(res)) != "ok" {
		return core.ExternalError(
			"sqlite",
			fmt.Sprintf("SQLite database %q appears corrupted (%v / %q)", absPath, err, res),
			fmt.Sprintf("Restore from an automatic backup (%s.bak-*) or inspect state directory before restarting.", absPath),
			err,
		)
	}
	return nil
}

func loadMigrations(migFS fs.FS, migDir string) ([]migration, error) {
	entries, err := fs.ReadDir(migFS, migDir)
	if err != nil {
		return nil, core.ExternalError("sqlite", "failed to read embedded migrations", "Rebuild binary.", err)
	}
	var migs []migration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		parts := strings.SplitN(e.Name(), "_", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid migration filename %q", e.Name())
		}
		ver, err := strconv.Atoi(parts[0])
		if err != nil {
			return nil, fmt.Errorf("invalid migration version in %q: %w", e.Name(), err)
		}
		raw, err := fs.ReadFile(migFS, filepath.ToSlash(filepath.Join(migDir, e.Name())))
		if err != nil {
			return nil, err
		}
		migs = append(migs, migration{version: ver, name: e.Name(), sql: string(raw)})
	}
	sort.Slice(migs, func(i, j int) bool { return migs[i].version < migs[j].version })
	return migs, nil
}

func applyMigrations(ctx context.Context, db *sql.DB, absPath string, preExisting bool, migs []migration) error {
	const createTable = `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			applied_at TEXT NOT NULL
		);`
	if _, err := db.ExecContext(ctx, createTable); err != nil {
		return core.ExternalError("sqlite", "failed to ensure schema_migrations table", "Check database integrity.", err)
	}

	applied := make(map[int]bool)
	rows, err := db.QueryContext(ctx, "SELECT version FROM schema_migrations")
	if err != nil {
		return core.ExternalError("sqlite", "failed to query schema_migrations", "Check database integrity.", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			_ = rows.Close()
			return err
		}
		applied[v] = true
	}
	_ = rows.Close()

	var pending []migration
	for _, m := range migs {
		if !applied[m.version] {
			pending = append(pending, m)
		}
	}
	if len(pending) == 0 {
		return nil
	}

	// Automatically backup existing DB before applying any pending migration.
	if preExisting {
		if _, err := db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE);"); err != nil {
			return core.ExternalError("sqlite", "failed WAL checkpoint before backup", "Check disk space.", err)
		}
		if _, err := backupFile(absPath); err != nil {
			return core.ExternalError("sqlite", "failed pre-migration backup", "Check disk space and permissions on state directory.", err)
		}
	}

	for _, m := range pending {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return core.ExternalError("sqlite", fmt.Sprintf("begin migration %03d", m.version), "Check database lock.", err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return core.ExternalError("sqlite", fmt.Sprintf("migration %s failed", m.name), "Restore from state/woodev.db.bak-* if needed.", err)
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)", m.version, m.name, now); err != nil {
			_ = tx.Rollback()
			return core.ExternalError("sqlite", fmt.Sprintf("record migration %s failed", m.name), "Check database permissions.", err)
		}
		if err := tx.Commit(); err != nil {
			return core.ExternalError("sqlite", fmt.Sprintf("commit migration %s failed", m.name), "Check disk space.", err)
		}
	}
	return nil
}

func backupFile(src string) (string, error) {
	dst := fmt.Sprintf("%s.bak-%s", src, time.Now().UTC().Format("20060102-150405.000"))
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return "", err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return dst, nil
}

// Writer returns the serialized single-connection write handle.
func (s *Store) Writer() *sql.DB { return s.writer }

// Reader returns the concurrent read-only connection pool.
func (s *Store) Reader() *sql.DB { return s.reader }

// Path returns the absolute SQLite file path.
func (s *Store) Path() string { return s.path }

// Close closes both reader and writer pools.
func (s *Store) Close() error {
	var firstErr error
	if s.reader != nil {
		if err := s.reader.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.writer != nil {
		if err := s.writer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// SchemaVersion returns the highest applied migration version.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v sql.NullInt64
	if err := s.reader.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&v); err != nil {
		return 0, err
	}
	if !v.Valid {
		return 0, nil
	}
	return int(v.Int64), nil
}

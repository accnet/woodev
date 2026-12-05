package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/store"
)

// Repository persists backup archive records in SQLite (`backups` table).
type Repository struct {
	store *store.Store
}

// NewRepository creates a SQLite-backed backup repository.
func NewRepository(st *store.Store) *Repository {
	return &Repository{store: st}
}

// Insert persists a new verified backup record.
func (r *Repository) Insert(ctx context.Context, rec Record) error {
	manifestRaw, err := json.Marshal(rec.Manifest)
	if err != nil {
		return err
	}
	verifiedInt := 0
	if rec.Verified {
		verifiedInt = 1
	}
	var siteIDArg any
	if rec.SiteID != "" {
		siteIDArg = rec.SiteID
	}
	_, err = r.store.Writer().ExecContext(ctx, `
		INSERT INTO backups (id, site_id, site_slug, kind, file_path, size_bytes, sha256, manifest_json, verified, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, rec.ID, siteIDArg, rec.SiteSlug, string(rec.Kind), rec.FilePath, rec.SizeBytes, rec.SHA256, string(manifestRaw), verifiedInt, rec.CreatedAt)
	if err != nil {
		return core.ExternalError("sqlite", "failed inserting backup record", "", err)
	}
	return nil
}

// Get fetches a single backup record by ID.
func (r *Repository) Get(ctx context.Context, id string) (*Record, error) {
	row := r.store.Reader().QueryRowContext(ctx, `
		SELECT id, COALESCE(site_id, ''), site_slug, kind, file_path, size_bytes, sha256, manifest_json, verified, created_at
		FROM backups WHERE id = ?
	`, id)
	rec, err := scanRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, core.NotFoundError("backup", id, err)
	}
	if err != nil {
		return nil, err
	}
	return rec, nil
}

// List returns backup records newest-first, optionally filtered by siteSlug.
func (r *Repository) List(ctx context.Context, siteSlug string) ([]Record, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if siteSlug != "" {
		rows, err = r.store.Reader().QueryContext(ctx, `
			SELECT id, COALESCE(site_id, ''), site_slug, kind, file_path, size_bytes, sha256, manifest_json, verified, created_at
			FROM backups WHERE site_slug = ? ORDER BY created_at DESC, id DESC
		`, siteSlug)
	} else {
		rows, err = r.store.Reader().QueryContext(ctx, `
			SELECT id, COALESCE(site_id, ''), site_slug, kind, file_path, size_bytes, sha256, manifest_json, verified, created_at
			FROM backups ORDER BY created_at DESC, id DESC
		`)
	}
	if err != nil {
		return nil, core.ExternalError("sqlite", "failed listing backups", "", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Record
	for rows.Next() {
		rec, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rec)
	}
	return out, rows.Err()
}

// MarkVerified updates the verified flag and sha256 checksum on a backup record.
func (r *Repository) MarkVerified(ctx context.Context, id string, verified bool, sha string) error {
	v := 0
	if verified {
		v = 1
	}
	_, err := r.store.Writer().ExecContext(ctx, `UPDATE backups SET verified = ?, sha256 = COALESCE(NULLIF(?, ''), sha256) WHERE id = ?`, v, sha, id)
	return err
}

// Delete removes a backup record from SQLite.
func (r *Repository) Delete(ctx context.Context, id string) error {
	res, err := r.store.Writer().ExecContext(ctx, `DELETE FROM backups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return core.NotFoundError("backup", id, nil)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRecord(s rowScanner) (*Record, error) {
	var (
		rec         Record
		kindStr     string
		manifestStr string
		verifiedInt int
	)
	if err := s.Scan(&rec.ID, &rec.SiteID, &rec.SiteSlug, &kindStr, &rec.FilePath, &rec.SizeBytes, &rec.SHA256, &manifestStr, &verifiedInt, &rec.CreatedAt); err != nil {
		return nil, err
	}
	rec.Kind = Kind(kindStr)
	rec.FileName = filepath.Base(rec.FilePath)
	rec.Verified = verifiedInt != 0
	_ = json.Unmarshal([]byte(manifestStr), &rec.Manifest)
	if _, err := os.Stat(rec.FilePath); errors.Is(err, os.ErrNotExist) {
		rec.FileMissing = true
	}
	return &rec, nil
}

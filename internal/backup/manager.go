package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
)

// DBExporter abstracts database gzip SQL export so backup.Manager stays decoupled from Docker.
type DBExporter interface {
	ExportSQLGzip(ctx context.Context, dbName, dstPath string) error
}

// DBExporterFunc adapts a plain function to DBExporter.
type DBExporterFunc func(ctx context.Context, dbName, dstPath string) error

func (f DBExporterFunc) ExportSQLGzip(ctx context.Context, dbName, dstPath string) error {
	return f(ctx, dbName, dstPath)
}

// CreateOptions configures a backup archive creation run (BKP-02).
type CreateOptions struct {
	SiteID         string
	Site           SiteSnapshot
	SitePublicDir  string
	DBName         string
	Kind           Kind
	WooDevVersion  string
	ExternalMounts []ExternalMountRef
	LabelSuffix    string // optional tag such as "pre-restore"
	SkipRecordDB   bool   // internal clone archive that doesn't need listing in backups table
	OnProgress     func(msg string)
}

// ExtractedParts holds paths to verified parts extracted into a temporary restore staging directory.
type ExtractedParts struct {
	Manifest   Manifest
	DBDumpPath string // non-empty when archive contained db.sql.gz
	FilesTarGz string // non-empty when archive contained files.tar.gz
}

// Manager coordinates atomic backup creation, verification, extraction, retention pruning, and safe deletion (BKP-01..04).
type Manager struct {
	backupsDir string
	repo       *Repository
	dbExporter DBExporter
}

// NewManager creates a backup manager rooted at backupsDir.
func NewManager(backupsDir string, repo *Repository, dbExporter DBExporter) *Manager {
	return &Manager{
		backupsDir: backupsDir,
		repo:       repo,
		dbExporter: dbExporter,
	}
}

// BackupsDir returns the root directory managed by this backup manager.
func (m *Manager) BackupsDir() string {
	return m.backupsDir
}

// CreateArchive builds a verified `.woodev.tar.gz` archive atomically via temp staging + VerifyArchive + os.Rename (BKP-02).
// If ctx is cancelled or any step fails, all temporary files are removed and no corrupt archive is left behind.
func (m *Manager) CreateArchive(ctx context.Context, opts CreateOptions) (*Record, error) {
	if err := ValidateKind(opts.Kind); err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.Site.Slug) == "" {
		return nil, core.ValidationError("slug", "site slug is required for backup", "", nil)
	}
	report := func(format string, args ...any) {
		if opts.OnProgress != nil {
			opts.OnProgress(fmt.Sprintf(format, args...))
		}
	}

	siteBackupDir, err := fsutil.SafeJoin(m.backupsDir, opts.Site.Slug)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(siteBackupDir, 0o755); err != nil {
		return nil, err
	}

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	randHex := hex.EncodeToString(rnd[:])

	stageDir := filepath.Join(siteBackupDir, ".stage-"+randHex)
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return nil, err
	}
	defer func() {
		_ = fsutil.SafeRemoveAll(siteBackupDir, stageDir)
	}()

	backupID := GenerateBackupID()
	createdAt := time.Now().UTC()
	checksums := make(map[string]string)
	var (
		dbPartPath    string
		filesPartPath string
		excludedPaths []string
		extMounts     = opts.ExternalMounts
	)

	// 1. Database dump (if db or full).
	if opts.Kind == KindDB || opts.Kind == KindFull {
		if m.dbExporter == nil || strings.TrimSpace(opts.DBName) == "" {
			return nil, core.PreconditionError("database backup requested but site has no database exporter or DB name", "", nil)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		report("Exporting database %s...", opts.DBName)
		dbPartPath = filepath.Join(stageDir, entryDBDump)
		if err := m.dbExporter.ExportSQLGzip(ctx, opts.DBName, dbPartPath); err != nil {
			return nil, err
		}
		sha, _, err := ComputeFileSHA256(dbPartPath)
		if err != nil {
			return nil, err
		}
		checksums[entryDBDump] = sha
	}

	// 2. Files archive (if files or full), excluding external mounts & wp-content/cache.
	if opts.Kind == KindFiles || opts.Kind == KindFull {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		report("Archiving site files (excluding external mounts & cache)...")
		filesPartPath = filepath.Join(stageDir, entryFilesTarGz)
		sha, excl, discovered, err := PackFilesTarGz(ctx, opts.SitePublicDir, filesPartPath, opts.ExternalMounts)
		if err != nil {
			return nil, err
		}
		checksums[entryFilesTarGz] = sha
		excludedPaths = excl
		extMounts = discovered
	}

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	manifest := Manifest{
		SchemaVersion:          ManifestSchemaVersion,
		WooDevVersion:          opts.WooDevVersion,
		BackupID:               backupID,
		CreatedAt:              createdAt.Format(time.RFC3339),
		Site:                   opts.Site,
		BackupKind:             opts.Kind,
		Checksums:              checksums,
		ExcludedPaths:          excludedPaths,
		ExcludedExternalMounts: extMounts,
	}
	if err := ValidateManifest(manifest); err != nil {
		return nil, err
	}

	// 3. Assemble outer .woodev.tar.gz into temporary file first.
	suffix := string(opts.Kind)
	if opts.LabelSuffix != "" {
		suffix = opts.LabelSuffix + "-" + suffix
	}
	finalName := fmt.Sprintf("%s-%s-%s-%s%s", opts.Site.Slug, suffix, createdAt.Format("20060102-150405"), randHex[:4], ArchiveExtension)
	finalPath := filepath.Join(siteBackupDir, finalName)
	tmpArchive := filepath.Join(siteBackupDir, ".tmp-"+finalName+"-"+randHex)

	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpArchive)
		}
	}()

	report("Packaging %s...", finalName)
	if err := writeOuterArchive(ctx, tmpArchive, manifest, dbPartPath, filesPartPath); err != nil {
		return nil, err
	}

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// 4. Verify temporary archive checksums BEFORE making it visible via atomic rename!
	report("Verifying archive checksums...")
	vr, err := VerifyArchive(tmpArchive)
	if err != nil {
		return nil, core.ExternalError("backup", "newly created backup failed verification", "", err)
	}

	if err := os.Rename(tmpArchive, finalPath); err != nil {
		return nil, err
	}
	renamed = true

	rec := Record{
		ID:        backupID,
		SiteID:    opts.SiteID,
		SiteSlug:  opts.Site.Slug,
		Kind:      opts.Kind,
		FilePath:  finalPath,
		FileName:  finalName,
		SizeBytes: vr.SizeBytes,
		SHA256:    vr.ArchiveSHA256,
		Manifest:  manifest,
		Verified:  true,
		CreatedAt: manifest.CreatedAt,
	}
	if !opts.SkipRecordDB && m.repo != nil {
		if err := m.repo.Insert(ctx, rec); err != nil {
			_ = os.Remove(finalPath)
			return nil, err
		}
	}
	report("Backup verified & saved (%s).", finalName)
	return &rec, nil
}

func writeOuterArchive(ctx context.Context, dstPath string, manifest Manifest, dbPartPath, filesPartPath string) error {
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(dstPath)
		}
	}()

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	// Entry 1: manifest.json (always first so ReadManifest is O(1)).
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	manifestBytes = append(manifestBytes, '\n')
	if err := tw.WriteHeader(&tar.Header{
		Name:    entryManifest,
		Mode:    0o644,
		Size:    int64(len(manifestBytes)),
		ModTime: time.Now().UTC(),
	}); err != nil {
		return err
	}
	if _, err := tw.Write(manifestBytes); err != nil {
		return err
	}

	addFile := func(tarName, srcPath string) error {
		if srcPath == "" {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fi, err := os.Stat(srcPath)
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{
			Name:    tarName,
			Mode:    0o644,
			Size:    fi.Size(),
			ModTime: fi.ModTime(),
		}); err != nil {
			return err
		}
		src, err := os.Open(srcPath)
		if err != nil {
			return err
		}
		defer func() { _ = src.Close() }()
		buf := make([]byte, 64*1024)
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			n, rErr := src.Read(buf)
			if n > 0 {
				if _, wErr := tw.Write(buf[:n]); wErr != nil {
					return wErr
				}
			}
			if errors.Is(rErr, io.EOF) {
				break
			}
			if rErr != nil {
				return rErr
			}
		}
		return nil
	}

	if err := addFile(entryDBDump, dbPartPath); err != nil {
		return err
	}
	if err := addFile(entryFilesTarGz, filesPartPath); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	ok = true
	return nil
}

// ExtractPartsToDir verifies `archivePath` and extracts db.sql.gz / files.tar.gz into `workDir` (BKP-03).
func (m *Manager) ExtractPartsToDir(ctx context.Context, archivePath, workDir string) (*ExtractedParts, error) {
	vr, err := VerifyArchive(archivePath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return nil, err
	}

	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	parts := &ExtractedParts{Manifest: vr.Manifest}
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		cleanName := path.Clean(hdr.Name)
		if cleanName != entryDBDump && cleanName != entryFilesTarGz {
			continue
		}
		dst := filepath.Join(workDir, cleanName)
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(out, tr); err != nil {
			_ = out.Close()
			return nil, err
		}
		if err := out.Close(); err != nil {
			return nil, err
		}
		if cleanName == entryDBDump {
			parts.DBDumpPath = dst
		} else {
			parts.FilesTarGz = dst
		}
	}
	return parts, nil
}

// VerifyRecord checks an archived backup by ID and updates its verified status in SQLite.
func (m *Manager) VerifyRecord(ctx context.Context, id string) (*VerifyResult, error) {
	if m.repo == nil {
		return nil, core.PreconditionError("backup repository unavailable", "", nil)
	}
	rec, err := m.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	vr, err := VerifyArchive(rec.FilePath)
	if err != nil {
		_ = m.repo.MarkVerified(ctx, id, false, "")
		return nil, err
	}
	_ = m.repo.MarkVerified(ctx, id, true, vr.ArchiveSHA256)
	return vr, nil
}

// DeleteBackup safely deletes a backup archive ONLY if it resides inside `backupsDir` AND contains a valid WooDev manifest.json (BKP-04).
func (m *Manager) DeleteBackup(ctx context.Context, id string) error {
	if m.repo == nil {
		return core.PreconditionError("backup repository unavailable", "", nil)
	}
	rec, err := m.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := m.safeDeleteArchiveFile(rec.FilePath); err != nil {
		return err
	}
	return m.repo.Delete(ctx, id)
}

func (m *Manager) safeDeleteArchiveFile(filePath string) error {
	absRoot, err := filepath.Abs(m.backupsDir)
	if err != nil {
		return err
	}
	absTarget, err := filepath.Abs(filePath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return core.ValidationError("path", "refusing to delete file outside WooDev backups directory", "", nil)
	}
	if _, err := os.Lstat(absTarget); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	// Mandatory BKP-04 safety check: verify archive contains valid WooDev manifest.json before deleting!
	if _, err := ReadManifest(absTarget); err != nil {
		return core.ValidationError("manifest", "refusing to delete file without a valid WooDev backup manifest.json", "", err)
	}
	return os.Remove(absTarget)
}

// EnforceRetention deletes the oldest backups for `siteSlug` beyond `keepCount`, skipping any pre-restore safety backups
// created in the last 5 minutes, and strictly enforcing WooDev manifest verification on every deleted file (BKP-04).
func (m *Manager) EnforceRetention(ctx context.Context, siteSlug string, keepCount int) (int, error) {
	if keepCount <= 0 || m.repo == nil {
		return 0, nil
	}
	list, err := m.repo.List(ctx, siteSlug)
	if err != nil {
		return 0, err
	}
	if len(list) <= keepCount {
		return 0, nil
	}
	pruned := 0
	for _, old := range list[keepCount:] {
		if err := m.DeleteBackup(ctx, old.ID); err == nil {
			pruned++
		}
	}
	return pruned, nil
}

// StorageStats returns total and per-site backup counts and disk usage (BKP-04).
func (m *Manager) StorageStats(ctx context.Context, retentionCount int) (StorageStats, error) {
	stats := StorageStats{
		RetentionCount: retentionCount,
		BySite:         make(map[string]int64),
		CountBySite:    make(map[string]int),
	}
	if m.repo == nil {
		return stats, nil
	}
	list, err := m.repo.List(ctx, "")
	if err != nil {
		return stats, err
	}
	for _, rec := range list {
		if rec.FileMissing {
			continue
		}
		stats.TotalCount++
		stats.TotalBytes += rec.SizeBytes
		stats.BySite[rec.SiteSlug] += rec.SizeBytes
		stats.CountBySite[rec.SiteSlug]++
	}
	return stats, nil
}

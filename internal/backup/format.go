package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
)

const (
	// ManifestSchemaVersion is the current backup manifest format version (BKP-01).
	ManifestSchemaVersion = 1
	// ArchiveExtension is the canonical suffix for verified WooDev backup archives.
	ArchiveExtension = ".woodev.tar.gz"

	entryManifest   = "manifest.json"
	entryDBDump     = "db.sql.gz"
	entryFilesTarGz = "files.tar.gz"
)

// Kind defines what parts a backup archive includes.
type Kind string

const (
	KindFull  Kind = "full"
	KindDB    Kind = "db"
	KindFiles Kind = "files"
)

// ValidateKind checks whether k is a supported backup kind.
func ValidateKind(k Kind) error {
	switch k {
	case KindFull, KindDB, KindFiles:
		return nil
	default:
		return core.ValidationError("kind", fmt.Sprintf("invalid backup kind %q", k), "Allowed values: full, db, files.", nil)
	}
}

// SiteSnapshot captures site metadata at the moment of backup creation.
type SiteSnapshot struct {
	Slug       string `json:"slug"`
	Name       string `json:"name,omitempty"`
	Domain     string `json:"domain"`
	Kind       string `json:"kind"`
	RuntimeID  string `json:"runtime_id"`
	PHPVersion string `json:"php_version,omitempty"`
	WPVersion  string `json:"wp_version,omitempty"`
	HTTPPort   int    `json:"http_port,omitempty"`
}

// ExternalMountRef records an external host repository mounted into the site (referenced only, NEVER copied into backup!).
type ExternalMountRef struct {
	HostPath  string `json:"host_path"`
	TargetRel string `json:"target_rel"`
	Mode      string `json:"mode,omitempty"`
}

// Manifest is stored as manifest.json inside every WooDev backup archive (docs/contracts/lifecycle.md §4).
type Manifest struct {
	SchemaVersion          int                `json:"schema_version"`
	WooDevVersion          string             `json:"woodev_version"`
	BackupID               string             `json:"backup_id"`
	CreatedAt              string             `json:"created_at"`
	Site                   SiteSnapshot       `json:"site"`
	BackupKind             Kind               `json:"backup_kind"`
	Checksums              map[string]string  `json:"checksums"`
	ExcludedPaths          []string           `json:"excluded_paths,omitempty"`
	ExcludedExternalMounts []ExternalMountRef `json:"excluded_external_mounts,omitempty"`
}

// Record is the persisted SQLite metadata row for a backup archive.
type Record struct {
	ID           string   `json:"id"`
	SiteID       string   `json:"site_id,omitempty"`
	SiteSlug     string   `json:"site_slug"`
	Kind         Kind     `json:"kind"`
	FilePath     string   `json:"file_path"`
	FileName     string   `json:"file_name"`
	SizeBytes    int64    `json:"size_bytes"`
	SHA256       string   `json:"sha256"`
	Manifest     Manifest `json:"manifest"`
	Verified     bool     `json:"verified"`
	CreatedAt    string   `json:"created_at"`
	FileMissing  bool     `json:"file_missing,omitempty"`
}

// VerifyResult reports the integrity and manifest validation outcome of a backup archive.
type VerifyResult struct {
	Valid         bool     `json:"valid"`
	ArchiveSHA256 string   `json:"archive_sha256"`
	SizeBytes     int64    `json:"size_bytes"`
	Manifest      Manifest `json:"manifest"`
	FilesChecked  int      `json:"files_checked"`
}

// StorageStats aggregates backup disk usage globally and per site (BKP-04).
type StorageStats struct {
	TotalCount     int              `json:"total_count"`
	TotalBytes     int64            `json:"total_bytes"`
	RetentionCount int              `json:"retention_count"`
	BySite         map[string]int64 `json:"by_site"`
	CountBySite    map[string]int   `json:"count_by_site"`
}

// RestoreRequest configures restoring a backup archive into an existing site or a brand-new site (BKP-03/BKP-05).
type RestoreRequest struct {
	BackupID      string `json:"backup_id"`
	TargetSlug    string `json:"target_slug,omitempty"`
	ConfirmSlug   string `json:"confirm_slug,omitempty"`
	CreateNewSite bool   `json:"create_new_site,omitempty"`
	NewSiteName   string `json:"new_site_name,omitempty"`
	NewSiteSlug   string `json:"new_site_slug,omitempty"`
	DomainSuffix  string `json:"domain_suffix,omitempty"`
}

// GenerateBackupID returns a collision-resistant backup ID (`bkp_<hex>`).
func GenerateBackupID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "bkp_" + hex.EncodeToString(b[:])
}

// ValidateManifest enforces BKP-01 schema invariants.
func ValidateManifest(m Manifest) error {
	if m.SchemaVersion != ManifestSchemaVersion {
		return core.ValidationError("manifest", fmt.Sprintf("unsupported backup manifest schema_version %d", m.SchemaVersion), "", nil)
	}
	if strings.TrimSpace(m.BackupID) == "" || strings.TrimSpace(m.Site.Slug) == "" {
		return core.ValidationError("manifest", "backup manifest missing required backup_id or site.slug", "", nil)
	}
	if err := ValidateKind(m.BackupKind); err != nil {
		return err
	}
	if m.Checksums == nil {
		return core.ValidationError("manifest", "backup manifest missing checksums map", "", nil)
	}
	if (m.BackupKind == KindDB || m.BackupKind == KindFull) && strings.TrimSpace(m.Checksums[entryDBDump]) == "" {
		return core.ValidationError("manifest", "backup manifest missing db.sql.gz checksum", "", nil)
	}
	if (m.BackupKind == KindFiles || m.BackupKind == KindFull) && strings.TrimSpace(m.Checksums[entryFilesTarGz]) == "" {
		return core.ValidationError("manifest", "backup manifest missing files.tar.gz checksum", "", nil)
	}
	return nil
}

// ReadManifest opens a `.woodev.tar.gz` archive and extracts/validates its WooDev manifest.json.
func ReadManifest(archivePath string) (*Manifest, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, core.ValidationError("archive", "file is not a valid gzip backup archive", "", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, core.ValidationError("archive", "corrupt tar stream while reading manifest", "", err)
		}
		if path.Clean(hdr.Name) == entryManifest {
			if hdr.Size > 4*1024*1024 {
				return nil, core.ValidationError("manifest", "manifest.json exceeds maximum size", "", nil)
			}
			raw, err := io.ReadAll(io.LimitReader(tr, 4*1024*1024))
			if err != nil {
				return nil, err
			}
			var m Manifest
			if err := json.Unmarshal(raw, &m); err != nil {
				return nil, core.ValidationError("manifest", "invalid JSON in manifest.json", "", err)
			}
			if err := ValidateManifest(m); err != nil {
				return nil, err
			}
			return &m, nil
		}
	}
	return nil, core.ValidationError("manifest", "archive does not contain WooDev manifest.json", "", nil)
}

// VerifyArchive performs full streaming SHA-256 verification of a backup archive and all included parts,
// plus TarSlip / symlink-escape verification of `files.tar.gz` (BKP-01).
func VerifyArchive(archivePath string) (*VerifyResult, error) {
	fi, err := os.Stat(archivePath)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	archiveHash := sha256.New()
	tee := io.TeeReader(f, archiveHash)

	gz, err := gzip.NewReader(tee)
	if err != nil {
		return nil, core.ValidationError("archive", "invalid gzip stream in backup archive", "", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	var (
		manifestFound bool
		manifest      Manifest
		actualHashes  = make(map[string]string)
		filesChecked  int
	)

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, core.ValidationError("archive", "corrupt tar entry in backup archive", "", err)
		}
		cleanName := path.Clean(hdr.Name)
		if strings.HasPrefix(cleanName, "..") || strings.HasPrefix(hdr.Name, "/") {
			return nil, core.ValidationError("archive", fmt.Sprintf("unsafe archive entry path %q", hdr.Name), "", nil)
		}

		switch cleanName {
		case entryManifest:
			raw, err := io.ReadAll(io.LimitReader(tr, 4*1024*1024))
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(raw, &manifest); err != nil {
				return nil, core.ValidationError("manifest", "invalid JSON in manifest.json", "", err)
			}
			if err := ValidateManifest(manifest); err != nil {
				return nil, err
			}
			manifestFound = true

		case entryDBDump:
			h := sha256.New()
			if _, err := io.Copy(h, tr); err != nil {
				return nil, core.ValidationError("archive", "corrupt db.sql.gz stream", "", err)
			}
			actualHashes[entryDBDump] = "sha256:" + hex.EncodeToString(h.Sum(nil))

		case entryFilesTarGz:
			h := sha256.New()
			innerTee := io.TeeReader(tr, h)
			nFiles, err := verifyInnerFilesTarGz(innerTee)
			if err != nil {
				return nil, err
			}
			// Drain any remaining gzip trailer bytes so SHA-256 matches raw file bytes.
			if _, err := io.Copy(io.Discard, innerTee); err != nil {
				return nil, err
			}
			filesChecked = nFiles
			actualHashes[entryFilesTarGz] = "sha256:" + hex.EncodeToString(h.Sum(nil))
		}
	}
	// Drain remaining gzip stream so gzip.Reader verifies CRC32 + ISIZE trailer on every archive!
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return nil, core.ValidationError("archive", "corrupt gzip trailer or CRC mismatch in backup archive", "The backup archive is corrupt or tampered with.", err)
	}
	// Drain any remaining bytes in outer file so archiveHash covers the complete file.
	_, _ = io.Copy(io.Discard, tee)

	if !manifestFound {
		return nil, core.ValidationError("manifest", "archive missing manifest.json", "", nil)
	}

	// Verify every checksum declared in manifest.json matches actual entry bytes.
	for name, expected := range manifest.Checksums {
		actual, ok := actualHashes[name]
		if !ok {
			return nil, core.ValidationError("checksum", fmt.Sprintf("backup archive missing required part %q", name), "", nil)
		}
		if actual != expected {
			return nil, core.ValidationError("checksum", fmt.Sprintf("checksum mismatch for %q: expected %s, got %s", name, expected, actual), "The backup archive is corrupt or tampered with.", nil)
		}
	}

	return &VerifyResult{
		Valid:         true,
		ArchiveSHA256: "sha256:" + hex.EncodeToString(archiveHash.Sum(nil)),
		SizeBytes:     fi.Size(),
		Manifest:      manifest,
		FilesChecked:  filesChecked,
	}, nil
}

func verifyInnerFilesTarGz(r io.Reader) (int, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return 0, core.ValidationError("archive", "files.tar.gz is not a valid gzip stream", "", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	count := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return count, core.ValidationError("archive", "corrupt files.tar.gz tar stream", "", err)
		}
		if err := validateTarEntrySafe(hdr); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func validateTarEntrySafe(hdr *tar.Header) error {
	raw := hdr.Name
	if raw == "" || raw == "." || raw == "./" {
		return nil
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "\\") {
		return core.ValidationError("archive", fmt.Sprintf("unsafe absolute path in archive: %q", raw), "", nil)
	}
	cleaned := path.Clean(raw)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return core.ValidationError("archive", fmt.Sprintf("path traversal detected in archive: %q", raw), "", nil)
	}
	switch hdr.Typeflag {
	case tar.TypeReg, tar.TypeDir:
		return nil
	case tar.TypeSymlink:
		// Only allow relative symlinks that stay strictly inside the archive root.
		if strings.HasPrefix(hdr.Linkname, "/") {
			return core.ValidationError("archive", fmt.Sprintf("unsafe absolute symlink in archive: %q -> %q", raw, hdr.Linkname), "", nil)
		}
		resolved := path.Clean(path.Join(path.Dir(cleaned), hdr.Linkname))
		if resolved == ".." || strings.HasPrefix(resolved, "../") {
			return core.ValidationError("archive", fmt.Sprintf("escaping symlink in archive: %q -> %q", raw, hdr.Linkname), "", nil)
		}
		return nil
	default:
		return core.ValidationError("archive", fmt.Sprintf("disallowed tar entry type %q for %q", hdr.Typeflag, raw), "", nil)
	}
}

// PackFilesTarGz archives `publicDir` into `dstPath` (tar.gz), excluding:
//   - any symlink whose target resolves outside `publicDir` (recorded as excluded external mount!)
//   - `wp-content/cache`
//
// Returns the `"sha256:<hex>"` digest, list of excluded paths, and discovered external mounts.
func PackFilesTarGz(ctx context.Context, publicDir, dstPath string, knownMounts []ExternalMountRef) (string, []string, []ExternalMountRef, error) {
	absPub, err := filepath.Abs(publicDir)
	if err != nil {
		return "", nil, nil, err
	}
	realPub, err := filepath.EvalSymlinks(absPub)
	if err != nil {
		return "", nil, nil, err
	}

	knownByRel := make(map[string]ExternalMountRef, len(knownMounts))
	for _, m := range knownMounts {
		knownByRel[filepath.ToSlash(strings.TrimPrefix(path.Clean(m.TargetRel), "/"))] = m
	}

	outFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", nil, nil, err
	}
	ok := false
	defer func() {
		_ = outFile.Close()
		if !ok {
			_ = os.Remove(dstPath)
		}
	}()

	hasher := sha256.New()
	mw := io.MultiWriter(outFile, hasher)
	gz := gzip.NewWriter(mw)
	tw := tar.NewWriter(gz)

	excludedSet := map[string]bool{
		"wp-content/cache": true,
	}
	discoveredMounts := make(map[string]ExternalMountRef)
	for rel, m := range knownByRel {
		discoveredMounts[rel] = m
	}

	walkErr := filepath.WalkDir(absPub, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		relFS, err := filepath.Rel(absPub, p)
		if err != nil {
			return err
		}
		if relFS == "." {
			return nil
		}
		rel := filepath.ToSlash(relFS)

		// Exclude ephemeral WP cache directory contents.
		if rel == "wp-content/cache" || strings.HasPrefix(rel, "wp-content/cache/") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Exclude any known external mount target (NEVER copy external host repos into backups!).
		if _, isExt := knownByRel[rel]; isExt {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		info, err := os.Lstat(p)
		if err != nil {
			return err
		}

		// Handle symlinks: skip any symlink pointing outside publicDir and record it as an external mount reference!
		if info.Mode()&os.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(p)
			if err != nil {
				return nil
			}
			resolvedTarget := linkTarget
			if !filepath.IsAbs(resolvedTarget) {
				resolvedTarget = filepath.Join(filepath.Dir(p), resolvedTarget)
			}
			evalTarget, evalErr := filepath.EvalSymlinks(resolvedTarget)
			if evalErr != nil {
				evalTarget = filepath.Clean(resolvedTarget)
			}
			outside := evalTarget != realPub && !strings.HasPrefix(evalTarget, realPub+string(os.PathSeparator))
			if outside || filepath.IsAbs(linkTarget) {
				if _, exists := discoveredMounts[rel]; !exists {
					discoveredMounts[rel] = ExternalMountRef{
						HostPath:  evalTarget,
						TargetRel: rel,
						Mode:      "symlink",
					}
				}
				excludedSet[rel] = true
				return nil
			}
			// Safe internal relative symlink
			hdr, err := tar.FileInfoHeader(info, linkTarget)
			if err != nil {
				return err
			}
			hdr.Name = rel
			return tw.WriteHeader(hdr)
		}

		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel
		if info.IsDir() && !strings.HasSuffix(hdr.Name, "/") {
			hdr.Name += "/"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, src)
		_ = src.Close()
		return copyErr
	})
	if walkErr != nil {
		return "", nil, nil, walkErr
	}
	if err := tw.Close(); err != nil {
		return "", nil, nil, err
	}
	if err := gz.Close(); err != nil {
		return "", nil, nil, err
	}
	if err := outFile.Sync(); err != nil {
		return "", nil, nil, err
	}
	ok = true

	excluded := make([]string, 0, len(excludedSet))
	for k := range excludedSet {
		excluded = append(excluded, k)
	}
	sort.Strings(excluded)

	mounts := make([]ExternalMountRef, 0, len(discoveredMounts))
	for _, m := range discoveredMounts {
		mounts = append(mounts, m)
	}
	sort.Slice(mounts, func(i, j int) bool { return mounts[i].TargetRel < mounts[j].TargetRel })

	return "sha256:" + hex.EncodeToString(hasher.Sum(nil)), excluded, mounts, nil
}

// ExtractFilesTarGzSafe extracts `files.tar.gz` into a clean directory strictly enforcing TarSlip/symlink safety
// via fsutil.SafeJoin (BKP-03).
func ExtractFilesTarGzSafe(ctx context.Context, srcTarGz, destDir string) error {
	if err := os.MkdirAll(destDir, 0o775); err != nil {
		return err
	}
	f, err := os.Open(srcTarGz)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return core.ValidationError("archive", "invalid files.tar.gz gzip stream", "", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return core.ValidationError("archive", "corrupt files.tar.gz tar entry", "", err)
		}
		if err := validateTarEntrySafe(hdr); err != nil {
			return err
		}
		cleanRel := path.Clean(hdr.Name)
		if cleanRel == "." || cleanRel == "" {
			continue
		}
		targetPath, err := fsutil.SafeJoin(destDir, filepath.FromSlash(cleanRel))
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, 0o775); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o775); err != nil {
				return err
			}
			mode := fs.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o664
			}
			// Ensure host owner always retains rw permissions (ADR-004 safety).
			mode |= 0o600
			out, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			if !hdr.ModTime.IsZero() {
				_ = os.Chtimes(targetPath, time.Now(), hdr.ModTime)
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o775); err != nil {
				return err
			}
			_ = os.Remove(targetPath)
			if err := os.Symlink(hdr.Linkname, targetPath); err != nil {
				return err
			}
		}
	}
	return nil
}

// ComputeFileSHA256 returns "sha256:<hex>" for a file on disk.
func ComputeFileSHA256(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), n, nil
}

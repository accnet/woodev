package mounts

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/store"
)

// Repository manages external mounts and site_mounts associations in SQLite (MNT-01).
type Repository struct {
	store    *store.Store
	sitesDir string
}

// NewRepository creates a SQLite-backed mounts repository.
func NewRepository(st *store.Store, sitesDir string) *Repository {
	return &Repository{store: st, sitesDir: sitesDir}
}

// UpsertMount inserts a new mount for `hostPath` or returns the existing mount (upgrading mode ro -> rw if requested).
func (r *Repository) UpsertMount(ctx context.Context, hostPath string, kind Kind, mode Mode, aclApplied bool) (*Mount, bool, error) {
	var existingID, existingKind, existingMode, createdAt string
	var existingACL int
	err := r.store.Reader().QueryRowContext(ctx,
		`SELECT id, kind, mode, acl_applied, created_at FROM mounts WHERE host_path = ?`, hostPath,
	).Scan(&existingID, &existingKind, &existingMode, &existingACL, &createdAt)
	if err == nil {
		// Upgrade ro -> rw if a site attaches the same repo in rw mode.
		nextMode := Mode(existingMode)
		nextACL := existingACL != 0
		if mode == ModeRW && nextMode != ModeRW {
			nextMode = ModeRW
			nextACL = nextACL || aclApplied
			aclInt := 0
			if nextACL {
				aclInt = 1
			}
			_, _ = r.store.Writer().ExecContext(ctx, `UPDATE mounts SET mode = ?, acl_applied = ? WHERE id = ?`, string(nextMode), aclInt, existingID)
		}
		return &Mount{
			ID:           existingID,
			HostPath:     hostPath,
			ContainerDir: ContainerDirForID(existingID),
			Kind:         Kind(existingKind),
			Mode:         nextMode,
			ACLApplied:   nextACL,
			ACLUndoCmd:   ACLUndoCommand(hostPath, 0),
			CreatedAt:    createdAt,
		}, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}

	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	id := "mnt_" + hex.EncodeToString(rnd[:])
	now := time.Now().UTC().Format(time.RFC3339)
	aclInt := 0
	if aclApplied {
		aclInt = 1
	}
	if _, err := r.store.Writer().ExecContext(ctx,
		`INSERT INTO mounts (id, host_path, kind, mode, acl_applied, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, hostPath, string(kind), string(mode), aclInt, now,
	); err != nil {
		return nil, false, core.ExternalError("sqlite", "failed inserting external mount", "", err)
	}
	return &Mount{
		ID:           id,
		HostPath:     hostPath,
		ContainerDir: ContainerDirForID(id),
		Kind:         kind,
		Mode:         mode,
		ACLApplied:   aclApplied,
		ACLUndoCmd:   ACLUndoCommand(hostPath, 0),
		CreatedAt:    now,
	}, true, nil
}

// AttachSite links siteID -> mountID at targetRel inside sites/<slug>/public/.
func (r *Repository) AttachSite(ctx context.Context, siteID, mountID, targetRel string) error {
	_, err := r.store.Writer().ExecContext(ctx,
		`INSERT INTO site_mounts (site_id, mount_id, target_rel) VALUES (?, ?, ?)`,
		siteID, mountID, targetRel,
	)
	if err != nil {
		return core.ConflictError("mount or target path is already attached to this website", "Choose a different target path or detach the existing mount first.", err)
	}
	return nil
}

// DetachSite removes a site_mounts row and deletes the parent mount if no other site uses it.
// Returns (targetRel, mountRemovedGlobally, error).
func (r *Repository) DetachSite(ctx context.Context, siteID, mountID string) (string, bool, error) {
	var targetRel string
	err := r.store.Reader().QueryRowContext(ctx,
		`SELECT target_rel FROM site_mounts WHERE site_id = ? AND mount_id = ?`, siteID, mountID,
	).Scan(&targetRel)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, core.NotFoundError("site_mount", mountID, err)
	}
	if err != nil {
		return "", false, err
	}

	if _, err := r.store.Writer().ExecContext(ctx, `DELETE FROM site_mounts WHERE site_id = ? AND mount_id = ?`, siteID, mountID); err != nil {
		return "", false, err
	}
	var remaining int
	_ = r.store.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM site_mounts WHERE mount_id = ?`, mountID).Scan(&remaining)
	removedGlobal := false
	if remaining == 0 {
		_, _ = r.store.Writer().ExecContext(ctx, `DELETE FROM mounts WHERE id = ?`, mountID)
		removedGlobal = true
	}
	return targetRel, removedGlobal, nil
}

// ListMounts returns all registered external mounts with their attached sites and live source-missing health checks.
func (r *Repository) ListMounts(ctx context.Context) ([]Mount, error) {
	rows, err := r.store.Reader().QueryContext(ctx, `
		SELECT id, host_path, kind, mode, acl_applied, created_at
		FROM mounts ORDER BY created_at DESC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []Mount
	byID := make(map[string]int)
	for rows.Next() {
		var m Mount
		var kindStr, modeStr string
		var aclInt int
		if err := rows.Scan(&m.ID, &m.HostPath, &kindStr, &modeStr, &aclInt, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Kind = Kind(kindStr)
		m.Mode = Mode(modeStr)
		m.ACLApplied = aclInt != 0
		m.ContainerDir = ContainerDirForID(m.ID)
		m.ACLUndoCmd = ACLUndoCommand(m.HostPath, 0)
		m.SourceMissing = isSourceMissing(m.HostPath)
		byID[m.ID] = len(out)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Populate attached sites.
	sRows, err := r.store.Reader().QueryContext(ctx, `
		SELECT sm.site_id, s.slug, sm.mount_id, sm.target_rel
		FROM site_mounts sm
		JOIN sites s ON s.id = sm.site_id
		ORDER BY s.slug ASC
	`)
	if err != nil {
		return out, nil
	}
	defer func() { _ = sRows.Close() }()
	for sRows.Next() {
		var siteID, siteSlug, mountID, targetRel string
		if err := sRows.Scan(&siteID, &siteSlug, &mountID, &targetRel); err != nil {
			continue
		}
		idx, ok := byID[mountID]
		if !ok {
			continue
		}
		m := &out[idx]
		symOK := r.checkSymlinkExists(siteSlug, targetRel)
		m.Sites = append(m.Sites, SiteAttachment{
			SiteID:        siteID,
			SiteSlug:      siteSlug,
			MountID:       mountID,
			HostPath:      m.HostPath,
			ContainerDir:  m.ContainerDir,
			Kind:          m.Kind,
			Mode:          m.Mode,
			TargetRel:     targetRel,
			SymlinkExists: symOK,
			SourceMissing: m.SourceMissing,
			ACLUndoCmd:    m.ACLUndoCmd,
		})
	}
	return out, nil
}

// ListSiteAttachments returns all external mounts attached to a specific siteSlug.
func (r *Repository) ListSiteAttachments(ctx context.Context, siteSlug string) ([]SiteAttachment, error) {
	all, err := r.ListMounts(ctx)
	if err != nil {
		return nil, err
	}
	var out []SiteAttachment
	for _, m := range all {
		for _, a := range m.Sites {
			if a.SiteSlug == siteSlug {
				out = append(out, a)
			}
		}
	}
	return out, nil
}

// SiteMountContainerDirs returns `/srv/ext/<id>` directories attached to siteID (for PHP-FPM open_basedir).
func (r *Repository) SiteMountContainerDirs(ctx context.Context, siteID string) []string {
	rows, err := r.store.Reader().QueryContext(ctx, `SELECT mount_id FROM site_mounts WHERE site_id = ? ORDER BY mount_id ASC`, siteID)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var dirs []string
	for rows.Next() {
		var mid string
		if err := rows.Scan(&mid); err == nil && mid != "" {
			dirs = append(dirs, ContainerDirForID(mid))
		}
	}
	return dirs
}

// ActiveExternalMountSpecs returns Compose bind mounts for all registered mounts whose host directory currently exists.
// Missing host directories are skipped so a moved/deleted host repo NEVER crashes the shared stack!
func (r *Repository) ActiveExternalMountSpecs(ctx context.Context) []stack.ExternalMountSpec {
	all, err := r.ListMounts(ctx)
	if err != nil {
		return nil
	}
	var specs []stack.ExternalMountSpec
	for _, m := range all {
		if m.SourceMissing {
			continue
		}
		specs = append(specs, stack.ExternalMountSpec{
			HostPath:     m.HostPath,
			ContainerDir: m.ContainerDir,
			ReadOnly:     m.Mode != ModeRW,
			MountInNginx: true,
		})
	}
	return specs
}

func (r *Repository) checkSymlinkExists(siteSlug, targetRel string) bool {
	if r.sitesDir == "" {
		return false
	}
	p, err := fsutil.SafeJoin(r.sitesDir, filepath.Join(siteSlug, "public", filepath.FromSlash(targetRel)))
	if err != nil {
		return false
	}
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

func isSourceMissing(hostPath string) bool {
	fi, err := os.Stat(hostPath)
	return err != nil || !fi.IsDir()
}

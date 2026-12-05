package fsutil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/accnet/woodev/internal/core"
)

// devIDFunc extracts the filesystem device ID (st_dev) from FileInfo. Overridable in tests to simulate mount points.
var devIDFunc = func(path string, info fs.FileInfo) (uint64, error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("cannot read st_dev for %s", path)
	}
	return st.Dev, nil
}

// SafeJoin joins rel onto root and verifies the resolved path cannot escape root via "..", absolute paths, or symlinks.
func SafeJoin(root, rel string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", core.ValidationError("path", "root directory must not be empty", "Provide an absolute workspace root.", nil)
	}
	if strings.ContainsRune(rel, '\x00') || strings.ContainsRune(root, '\x00') {
		return "", core.ValidationError("path", "path contains null byte", "Remove invalid characters from path.", nil)
	}
	if filepath.IsAbs(rel) {
		return "", core.ValidationError("path", fmt.Sprintf("relative path %q must not be absolute", rel), "Pass a path relative to the workspace root.", nil)
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", core.ValidationError("path", fmt.Sprintf("invalid root path %q", root), "Provide a valid root directory.", err)
	}
	resolvedRoot, err := resolveDeepest(absRoot)
	if err != nil {
		return "", core.ExternalError("fs", fmt.Sprintf("cannot resolve root %q", absRoot), "Ensure the root directory is accessible.", err)
	}

	cleanedRel := filepath.Clean(rel)
	if cleanedRel == ".." || strings.HasPrefix(cleanedRel, ".."+string(filepath.Separator)) {
		return "", core.ValidationError("path", fmt.Sprintf("path %q escapes root %q", rel, resolvedRoot), "Path traversal ('..') is not allowed.", nil)
	}

	joined := filepath.Join(resolvedRoot, cleanedRel)
	resolvedTarget, err := resolveDeepest(joined)
	if err != nil {
		return "", core.ExternalError("fs", fmt.Sprintf("cannot resolve path %q", joined), "Check path permissions and symlinks.", err)
	}

	if !isWithin(resolvedRoot, resolvedTarget) {
		return "", core.ValidationError("path", fmt.Sprintf("resolved path %q escapes root %q", resolvedTarget, resolvedRoot), "Symlinks or paths outside WooDev workspace are rejected.", nil)
	}

	return resolvedTarget, nil
}

// AtomicWrite writes data to a temporary file in the same directory, fsyncs it, renames atomically, and fsyncs the directory.
func AtomicWrite(path string, data []byte, perm os.FileMode) error {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return core.ValidationError("path", fmt.Sprintf("invalid target path %q", path), "Provide a valid file path.", err)
	}
	dir := filepath.Dir(absPath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return core.ExternalError("fs", fmt.Sprintf("failed to create parent directory for %q", absPath), "Check directory permissions.", err)
	}

	tmp, err := os.CreateTemp(dir, ".woodev-atomic-*")
	if err != nil {
		return core.ExternalError("fs", fmt.Sprintf("failed to create temp file in %q", dir), "Check disk space and permissions.", err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return core.ExternalError("fs", fmt.Sprintf("failed to chmod temp file %q", tmpPath), "Check filesystem permissions.", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return core.ExternalError("fs", fmt.Sprintf("failed to write temp file %q", tmpPath), "Check available disk space.", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return core.ExternalError("fs", fmt.Sprintf("failed to fsync temp file %q", tmpPath), "Check storage health.", err)
	}
	if err := tmp.Close(); err != nil {
		return core.ExternalError("fs", fmt.Sprintf("failed to close temp file %q", tmpPath), "Check storage health.", err)
	}
	if err := os.Rename(tmpPath, absPath); err != nil {
		return core.ExternalError("fs", fmt.Sprintf("failed atomic rename to %q", absPath), "Check permissions on target directory.", err)
	}
	cleanupTmp = false

	// Best-effort directory fsync for crash durability.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// SafeRemoveAll deletes target ONLY if it resolves strictly inside root, never follows symlinks,
// and refuses to cross filesystem mount boundaries (st_dev change).
func SafeRemoveAll(root, target string) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return core.ValidationError("path", fmt.Sprintf("invalid root %q", root), "Provide a valid root path.", err)
	}
	resolvedRoot, err := resolveDeepest(absRoot)
	if err != nil {
		return core.ExternalError("fs", fmt.Sprintf("cannot resolve root %q", absRoot), "Check root directory accessibility.", err)
	}

	absTarget, err := filepath.Abs(target)
	if err != nil {
		return core.ValidationError("path", fmt.Sprintf("invalid target %q", target), "Provide a valid target path.", err)
	}

	// Resolve parent of target so we never follow target itself if target is a symlink.
	parentResolved, err := resolveDeepest(filepath.Dir(absTarget))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return core.ExternalError("fs", fmt.Sprintf("cannot resolve parent of %q", absTarget), "Check target path.", err)
	}
	safeTarget := filepath.Join(parentResolved, filepath.Base(absTarget))

	if safeTarget == resolvedRoot || !isWithin(resolvedRoot, safeTarget) {
		return core.ValidationError("path", fmt.Sprintf("refusing to remove %q outside allowed root %q", safeTarget, resolvedRoot), "Target must be strictly inside the allowed WooDev directory.", nil)
	}

	info, err := os.Lstat(safeTarget)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return core.ExternalError("fs", fmt.Sprintf("cannot lstat %q", safeTarget), "Check permissions.", err)
	}

	// If target itself is a symlink or regular file, unlink directly without following.
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		if err := os.Remove(safeTarget); err != nil && !errors.Is(err, os.ErrNotExist) {
			return core.ExternalError("fs", fmt.Sprintf("failed to remove %q", safeTarget), "Check permissions on parent directory.", err)
		}
		return nil
	}

	rootDev, err := devIDFunc(safeTarget, info)
	if err != nil {
		return core.ExternalError("fs", fmt.Sprintf("cannot inspect device for %q", safeTarget), "Check filesystem support.", err)
	}

	return removeDirSafe(safeTarget, rootDev)
}

func removeDirSafe(dir string, expectedDev uint64) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return core.ExternalError("fs", fmt.Sprintf("cannot read directory %q", dir), "Run fix-permissions or check ACLs.", err)
	}
	for _, entry := range entries {
		child := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(child)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return core.ExternalError("fs", fmt.Sprintf("cannot lstat %q", child), "Check permissions.", err)
		}
		// Never follow symlinks: unlink the symlink itself.
		if info.Mode()&os.ModeSymlink != 0 {
			if err := os.Remove(child); err != nil {
				return core.ExternalError("fs", fmt.Sprintf("failed to unlink symlink %q", child), "Check directory permissions.", err)
			}
			continue
		}
		if info.IsDir() {
			dev, err := devIDFunc(child, info)
			if err != nil {
				return core.ExternalError("fs", fmt.Sprintf("cannot inspect device for %q", child), "Check filesystem.", err)
			}
			if dev != expectedDev {
				return core.PreconditionError(
					fmt.Sprintf("refusing to cross mount boundary at %q (st_dev %d != %d)", child, dev, expectedDev),
					"Unmount external directories before deleting this folder.",
					nil,
				)
			}
			if err := removeDirSafe(child, expectedDev); err != nil {
				return err
			}
			continue
		}
		if err := os.Remove(child); err != nil && !errors.Is(err, os.ErrNotExist) {
			return core.ExternalError("fs", fmt.Sprintf("failed to remove file %q", child), "Run fix-permissions or check file ownership.", err)
		}
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return core.ExternalError("fs", fmt.Sprintf("failed to remove directory %q", dir), "Check permissions on parent directory.", err)
	}
	return nil
}

// resolveDeepest resolves symlinks on the deepest existing ancestor and appends remaining segments.
func resolveDeepest(absPath string) (string, error) {
	cur := filepath.Clean(absPath)
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func isWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

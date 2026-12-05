package mounts

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/execx"
)

var forbiddenAbsoluteRoots = map[string]bool{
	"/":      true,
	"/bin":   true,
	"/boot":  true,
	"/dev":   true,
	"/etc":   true,
	"/home":  true,
	"/lib":   true,
	"/lib64": true,
	"/mnt":   true,
	"/opt":   true,
	"/proc":  true,
	"/root":  true,
	"/run":   true,
	"/sbin":  true,
	"/srv":   true,
	"/sys":   true,
	"/tmp":   true,
	"/usr":   true,
	"/var":   true,
}

// ValidateHostPath enforces MNT-01 safety invariants on an external host directory before mounting:
//  1. Must be an absolute path that exists and is a directory.
//  2. Must not be a forbidden system root, $HOME, or Windows drive root (/mnt/c, /mnt/d, ...).
//  3. Must not reside inside WooDev's workspace (or be a parent of it).
//  4. Must not overlap (ancestor/descendant) with another registered mount (exact match IS allowed so 1 repo can mount into 2+ sites!).
func ValidateHostPath(rawPath, workspaceRoot string, existing []Mount) (string, error) {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return "", core.ValidationError("host_path", "host directory path is required", "Provide an absolute path to a plugin or theme directory.", nil)
	}
	if !filepath.IsAbs(rawPath) {
		return "", core.ValidationError("host_path", "host path must be absolute", "Example: /home/user/src/my-plugin", nil)
	}
	fi, err := os.Stat(rawPath)
	if err != nil {
		return "", core.ValidationError("host_path", fmt.Sprintf("host path does not exist: %s", rawPath), "Create or check the directory path on the host first.", err)
	}
	if !fi.IsDir() {
		return "", core.ValidationError("host_path", "host path must be a directory (single-file bind mounts are prohibited)", "", nil)
	}

	resolved, err := filepath.EvalSymlinks(rawPath)
	if err != nil {
		return "", core.ValidationError("host_path", "failed resolving host path", "", err)
	}
	clean := filepath.Clean(resolved)

	if forbiddenAbsoluteRoots[clean] {
		return "", core.ValidationError("host_path", fmt.Sprintf("refusing to mount protected root directory %q", clean), "Choose a specific project or repository subdirectory.", nil)
	}
	// Reject Windows drive roots on WSL2 (/mnt/c, /mnt/d, ...).
	if strings.HasPrefix(clean, "/mnt/") && len(strings.Split(strings.TrimPrefix(clean, "/mnt/"), "/")) == 1 {
		return "", core.ValidationError("host_path", fmt.Sprintf("refusing to mount WSL drive root %q", clean), "Mount a specific subdirectory instead (Linux ext4 recommended for performance).", nil)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if realHome, err := filepath.EvalSymlinks(home); err == nil {
			home = realHome
		}
		if clean == filepath.Clean(home) {
			return "", core.ValidationError("host_path", "refusing to mount your entire $HOME directory", "Mount a specific plugin or theme repository directory instead.", nil)
		}
	}

	// Reject paths inside or containing WooDev workspace.
	if workspaceRoot != "" {
		wsClean := filepath.Clean(workspaceRoot)
		if realWS, err := filepath.EvalSymlinks(wsClean); err == nil {
			wsClean = realWS
		}
		if isSameOrSubpath(clean, wsClean) || isSameOrSubpath(wsClean, clean) {
			return "", core.ValidationError("host_path", "external mount cannot overlap with the WooDev workspace or sites directory", "External mounts are strictly for repositories outside WooDev workspace.", nil)
		}
	}

	// Reject ancestor/descendant overlap with another registered mount (exact same path IS allowed for sharing 1 repo across multiple sites!).
	for _, ex := range existing {
		exClean := filepath.Clean(ex.HostPath)
		if exClean == clean {
			continue
		}
		if isSameOrSubpath(clean, exClean) || isSameOrSubpath(exClean, clean) {
			return "", core.ValidationError("host_path", fmt.Sprintf("path %q overlaps with existing mount %q", clean, exClean), "External mounts cannot be nested inside one another.", nil)
		}
	}

	return clean, nil
}

// ResolveTargetRel computes the validated relative path inside `sites/<slug>/public/`.
func ResolveTargetRel(kind Kind, hostPath, targetName string) (string, error) {
	if err := ValidateKind(kind); err != nil {
		return "", err
	}
	base := filepath.Base(filepath.Clean(hostPath))
	switch kind {
	case KindPlugin:
		seg := targetName
		if strings.TrimSpace(seg) == "" {
			seg = base
		}
		cleanSeg, err := SanitizeTargetSegment(seg)
		if err != nil {
			return "", err
		}
		return path.Join("wp-content", "plugins", cleanSeg), nil
	case KindTheme:
		seg := targetName
		if strings.TrimSpace(seg) == "" {
			seg = base
		}
		cleanSeg, err := SanitizeTargetSegment(seg)
		if err != nil {
			return "", err
		}
		return path.Join("wp-content", "themes", cleanSeg), nil
	case KindCustom:
		raw := strings.TrimSpace(targetName)
		if raw == "" {
			return "", core.ValidationError("target_name", "custom mount requires a relative target path inside public/", "Example: wp-content/mu-plugins/my-lib", nil)
		}
		if strings.HasPrefix(raw, "/") || strings.Contains(raw, "\\") {
			return "", core.ValidationError("target_name", "custom target must be a relative path", "", nil)
		}
		cleaned := path.Clean(raw)
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || cleaned == "wp-config.php" || cleaned == ".git" {
			return "", core.ValidationError("target_name", fmt.Sprintf("unsafe custom target path %q", raw), "", nil)
		}
		return cleaned, nil
	default:
		return "", core.ValidationError("kind", "unsupported mount kind", "", nil)
	}
}

// ApplyHostACLs grants non-destructive POSIX ACLs on `hostPath` for siteUID and Nginx UID 101 (MNT-01 / ADR-004).
// Never runs chmod 777 and never touches ownership; strictly reversible via ACLUndoCommand.
func ApplyHostACLs(ctx context.Context, hostPath string, siteUID int, mode Mode) error {
	if siteUID < 20001 || siteUID > 59999 {
		return core.PreconditionError(fmt.Sprintf("invalid site UID %d for mount ACL", siteUID), "", nil)
	}
	// Ensure traverse (+x) ACL on parent directories isn't altered globally; apply ACL on the repo directory itself.
	perm := "rX"
	if mode == ModeRW {
		perm = "rwX"
	}
	spec := fmt.Sprintf("u:%d:%s,u:101:rX", siteUID, perm)
	defaultSpec := fmt.Sprintf("d:u:%d:%s,d:u:101:rX", siteUID, perm)
	// Best-effort recursive setfacl on Linux ext4 (WSL2 /mnt/c may not support POSIX ACLs; ignore ENOTSUP there).
	res, err := execx.Run(ctx, execx.Options{}, "setfacl", "-R", "-m", spec, hostPath)
	if err != nil {
		if strings.Contains(strings.ToLower(res.Stderr), "not supported") {
			return nil
		}
		return core.ExternalError("setfacl", "failed applying POSIX ACL on external mount: "+strings.TrimSpace(res.Stderr), "Ensure you own the host directory and setfacl is installed.", err)
	}
	if mode == ModeRW {
		_, _ = execx.Run(ctx, execx.Options{}, "setfacl", "-R", "-m", defaultSpec, hostPath)
	}
	return nil
}

func isSameOrSubpath(candidate, base string) bool {
	rel, err := filepath.Rel(base, candidate)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel))
}

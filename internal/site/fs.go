package site

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
)

const siteMarkerFile = ".woodev-site"

// PrepareSiteDir creates sites/<slug>/{public,logs,tmp,conf/{nginx,php}}, applies ADR-004 POSIX ACLs,
// and seeds non-overwriting user override files (conf/nginx/custom.conf, conf/php/custom.ini).
// Refuses with ErrConflict if sites/<slug> already exists without the WooDev managed marker (FS-01).
func PrepareSiteDir(ctx context.Context, paths core.Paths, slug string, siteUID int) (string, error) {
	if err := ValidateSlug(slug); err != nil {
		return "", err
	}
	if siteUID < minSiteUID || siteUID > maxSiteUID {
		return "", core.ValidationError("uid", fmt.Sprintf("site UID %d out of range", siteUID), "", nil)
	}

	// Ensure sites/ parent allows traversal (--x) for container site UIDs and nginx UID 101 without exposing directory listing.
	if err := os.MkdirAll(paths.SitesDir(), 0o711); err != nil {
		return "", core.ExternalError("fs", fmt.Sprintf("cannot create sites root %q", paths.SitesDir()), "Check workspace permissions.", err)
	}
	if st, err := os.Stat(paths.SitesDir()); err == nil && st.Mode().Perm()&0o001 == 0 {
		_ = os.Chmod(paths.SitesDir(), st.Mode().Perm()|0o001)
	}

	siteDir, err := fsutil.SafeJoin(paths.SitesDir(), slug)
	if err != nil {
		return "", err
	}
	markerPath := filepath.Join(siteDir, siteMarkerFile)

	// Refuse to overwrite an existing unmanaged directory (FS-01 failure handling AC).
	if st, statErr := os.Stat(siteDir); statErr == nil {
		if !st.IsDir() {
			return "", core.ConflictError(
				fmt.Sprintf("path %q already exists and is not a directory", siteDir),
				"Remove or rename the conflicting file before creating this site.",
				nil,
			)
		}
		if _, mErr := os.Stat(markerPath); errors.Is(mErr, os.ErrNotExist) {
			return "", core.ConflictError(
				fmt.Sprintf("directory %q already exists and is not managed by WooDev", siteDir),
				"Move or remove the unmanaged directory, or choose a different site slug.",
				nil,
			)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", core.ExternalError("fs", fmt.Sprintf("cannot inspect %q", siteDir), "", statErr)
	}

	subdirs := []string{
		siteDir,
		filepath.Join(siteDir, "public"),
		filepath.Join(siteDir, "logs"),
		filepath.Join(siteDir, "tmp"),
		filepath.Join(siteDir, "conf"),
		filepath.Join(siteDir, "conf", "nginx"),
		filepath.Join(siteDir, "conf", "php"),
	}
	for _, d := range subdirs {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return "", core.ExternalError("fs", fmt.Sprintf("cannot create site directory %q", d), "Check workspace permissions.", err)
		}
	}

	// Write managed marker (only if missing)
	if err := writeFileIfMissing(markerPath, []byte(fmt.Sprintf("slug=%s\nuid=%d\n", slug, siteUID)), 0o640); err != nil {
		return "", err
	}

	// Seed user override files ONLY if missing — never overwrite user customizations!
	nginxCustom := filepath.Join(siteDir, "conf", "nginx", "custom.conf")
	if err := writeFileIfMissing(nginxCustom, []byte("# User custom Nginx directives for "+slug+" (included inside server { ... }; never overwritten by WooDev).\n"), 0o644); err != nil {
		return "", err
	}
	phpCustom := filepath.Join(siteDir, "conf", "php", "custom.ini")
	if err := writeFileIfMissing(phpCustom, []byte("; User custom PHP INI overrides for "+slug+" (never overwritten by WooDev).\n"), 0o644); err != nil {
		return "", err
	}
	// Pre-create php-slow.log as host-owned 0644 so PHP-FPM master (root) appends to it without creating a 0600 root-only file (RT-14).
	if err := writeFileIfMissing(filepath.Join(siteDir, "logs", "php-slow.log"), nil, 0o644); err != nil {
		return "", err
	}

	// Apply ADR-004 POSIX ACLs + default ACLs
	if err := fsutil.ApplySiteACL(ctx, siteDir, os.Getuid(), siteUID, fsutil.NginxAlpineUID); err != nil {
		return "", err
	}
	return siteDir, nil
}

// FixPermissions idempotently repairs ADR-004 POSIX ACLs from both container (for PHP-owned files) and host sides (SPK-01 / FS-01).
// Never follows symlinks (-P / ! -type l) and never crosses filesystem boundaries (-xdev).
func FixPermissions(ctx context.Context, paths core.Paths, slug string, siteUID int, eng docker.Engine, phpContainerID string) error {
	if err := ValidateSlug(slug); err != nil {
		return err
	}
	siteDir, err := fsutil.SafeJoin(paths.SitesDir(), slug)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(siteDir, siteMarkerFile)); err != nil {
		return core.PreconditionError(
			fmt.Sprintf("refusing fix-permissions on unmanaged or missing directory %q", siteDir),
			"Verify the site exists and is managed by WooDev.",
			err,
		)
	}

	hostUID := os.Getuid()
	aclSpec := fmt.Sprintf("u:%d:rwX,u:%d:rwX,u:%d:rX,g::---,o::---,m::rwx", hostUID, siteUID, fsutil.NginxAlpineUID)
	containerSiteDir := "/srv/sites/" + slug

	// 1. Container side (runs as 0:0 inside PHP runtime container so files created by siteUID get ACL/mask repaired cleanly).
	if eng != nil && strings.TrimSpace(phpContainerID) != "" {
		res, execErr := eng.Exec(ctx, phpContainerID, docker.ExecConfig{
			User: "0:0",
			Cmd:  []string{"setfacl", "-R", "-P", "-m", aclSpec, "--", containerSiteDir},
		})
		if execErr == nil && res.ExitCode == 0 {
			_, _ = eng.Exec(ctx, phpContainerID, docker.ExecConfig{
				User: "0:0",
				Cmd:  []string{"setfacl", "-R", "-P", "-d", "-m", aclSpec, "--", containerSiteDir},
			})
			return nil
		}
		// Fallback if container lacks setfacl (e.g. stock php:8.3-fpm): ensure group/user bits are open without 777 or following symlinks.
		_, _ = eng.Exec(ctx, phpContainerID, docker.ExecConfig{
			User: "0:0",
			Cmd:  []string{"find", containerSiteDir, "-xdev", "!", "-type", "l", "-exec", "chmod", "u+rwX,g+rwX", "{}", "+"},
		})
	}

	// 2. Host side (handles host-owned files; if container wasn't available, returns any error).
	return fsutil.ApplySiteACL(ctx, siteDir, hostUID, siteUID, fsutil.NginxAlpineUID)
}

// UnlockAndRemoveSiteDir safely deletes sites/<slug> including files created by siteUID without following symlinks
// or crossing mount boundaries (SPK-01, FS-01, SITE-08).
func UnlockAndRemoveSiteDir(ctx context.Context, paths core.Paths, slug string, eng docker.Engine, phpContainerID string) error {
	if err := ValidateSlug(slug); err != nil {
		return err
	}
	siteDir, err := fsutil.SafeJoin(paths.SitesDir(), slug)
	if err != nil {
		return err
	}
	if _, err := os.Stat(siteDir); errors.Is(err, os.ErrNotExist) {
		return nil
	}

	// Container-assisted unlock of restrictive siteUID-owned directories before host-side SafeRemoveAll (SPK-01 finding #4).
	if eng != nil && strings.TrimSpace(phpContainerID) != "" {
		containerSiteDir := "/srv/sites/" + slug
		hostUID := os.Getuid()
		// Open permissions & ensure hostUID has rwx ACL on any PHP-created subdirs without following symlinks or crossing mounts.
		_, _ = eng.Exec(ctx, phpContainerID, docker.ExecConfig{
			User: "0:0",
			Cmd:  []string{"find", containerSiteDir, "-xdev", "!", "-type", "l", "-exec", "chmod", "u+rwX,g+rwX", "{}", "+"},
		})
		_, _ = eng.Exec(ctx, phpContainerID, docker.ExecConfig{
			User: "0:0",
			Cmd:  []string{"setfacl", "-R", "-P", "-m", fmt.Sprintf("u:%d:rwX,m::rwx", hostUID), "--", containerSiteDir},
		})
	}

	return fsutil.SafeRemoveAll(paths.SitesDir(), siteDir)
}

func writeFileIfMissing(path string, content []byte, mode os.FileMode) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return core.ExternalError("fs", fmt.Sprintf("cannot stat %q", path), "", err)
	}
	if err := fsutil.AtomicWrite(path, content, mode); err != nil {
		return core.ExternalError("fs", fmt.Sprintf("cannot write %q", path), "", err)
	}
	return nil
}

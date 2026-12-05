package fsutil

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/accnet/woodev/internal/core"
)

// NginxAlpineUID is the worker UID inside nginx:1.27-alpine (verified in SPK-02).
const NginxAlpineUID = 101

// ApplySiteACL applies ADR-004 POSIX ACLs + default ACLs to a site directory without following symlinks (-P).
// Mode 0700 + u:<hostUID>:rwX + u:<siteUID>:rwX + u:<nginxUID>:rX + g::--- + o::--- + m::rwx.
func ApplySiteACL(ctx context.Context, siteDir string, hostUID, siteUID, nginxUID int) error {
	absDir, err := filepath.Abs(siteDir)
	if err != nil {
		return core.ValidationError("path", fmt.Sprintf("invalid site dir %q", siteDir), "Provide an absolute site directory.", err)
	}
	if err := os.Chmod(absDir, 0o700); err != nil {
		return core.ExternalError("fs", fmt.Sprintf("failed to chmod 0700 %q", absDir), "Check directory ownership.", err)
	}

	spec := fmt.Sprintf("u:%d:rwX,u:%d:rwX,u:%d:rX,g::---,o::---,m::rwx", hostUID, siteUID, nginxUID)
	if err := runACL(ctx, "setfacl", "-R", "-P", "-m", spec, "--", absDir); err != nil {
		return err
	}
	if err := runACL(ctx, "setfacl", "-R", "-P", "-d", "-m", spec, "--", absDir); err != nil {
		return err
	}
	// Grant Nginx worker UID write access strictly inside sites/<slug>/logs so per-site nginx access/error logs work while public/ stays read-only for nginx.
	logsDir := filepath.Join(absDir, "logs")
	if st, err := os.Stat(logsDir); err == nil && st.IsDir() {
		logSpec := fmt.Sprintf("u:%d:rwX,u:%d:rwX,u:%d:rwX,g::---,o::---,m::rwx", hostUID, siteUID, nginxUID)
		_ = runACL(ctx, "setfacl", "-R", "-P", "-m", logSpec, "--", logsDir)
		_ = runACL(ctx, "setfacl", "-R", "-P", "-d", "-m", logSpec, "--", logsDir)
	}
	return nil
}

// GetACL returns the output of getfacl -p for path.
func GetACL(ctx context.Context, path string) (string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", core.ValidationError("path", fmt.Sprintf("invalid path %q", path), "Provide a valid path.", err)
	}
	cmd := exec.CommandContext(ctx, "getfacl", "-p", "--", absPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", core.ExternalError("getfacl", fmt.Sprintf("getfacl failed for %q: %s", absPath, strings.TrimSpace(stderr.String())), "Ensure the 'acl' package is installed and the filesystem supports POSIX ACLs.", err)
	}
	return stdout.String(), nil
}

// TestACLSupport verifies whether dir resides on a filesystem supporting POSIX default ACLs.
func TestACLSupport(ctx context.Context, dir string) error {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return core.ValidationError("workspace", fmt.Sprintf("invalid workspace %q", dir), "Provide a valid directory.", err)
	}
	probeDir, err := os.MkdirTemp(absDir, ".woodev-acl-probe-*")
	if err != nil {
		return core.ExternalError("fs", fmt.Sprintf("cannot create ACL probe in %q", absDir), "Check write permissions on workspace.", err)
	}
	defer func() { _ = SafeRemoveAll(absDir, probeDir) }()

	uid := os.Getuid()
	spec := fmt.Sprintf("u:%d:rwx,m::rwx", uid)
	if err := runACL(ctx, "setfacl", "-d", "-m", spec, "--", probeDir); err != nil {
		return core.PreconditionError(
			fmt.Sprintf("filesystem at %q does not support POSIX default ACLs", absDir),
			"Choose a workspace on a Linux ext4/xfs/btrfs filesystem (do not use /mnt/c drvfs).",
			err,
		)
	}
	out, err := GetACL(ctx, probeDir)
	if err != nil || !strings.Contains(out, "default:user:") {
		return core.PreconditionError(
			fmt.Sprintf("POSIX default ACL verification failed at %q", absDir),
			"Choose a workspace on a Linux filesystem with ACL enabled.",
			err,
		)
	}
	return nil
}

func runACL(ctx context.Context, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return core.ExternalError(bin, fmt.Sprintf("%s failed: %s", bin, strings.TrimSpace(stderr.String())), "Ensure 'acl' (setfacl/getfacl) is installed and the filesystem supports ACLs.", err)
	}
	return nil
}

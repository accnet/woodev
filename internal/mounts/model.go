package mounts

import (
	"fmt"
	"path"
	"strings"

	"github.com/accnet/woodev/internal/core"
)

// Kind categorizes how an external host repository is mapped into a site.
type Kind string

const (
	KindPlugin Kind = "plugin"
	KindTheme  Kind = "theme"
	KindCustom Kind = "custom"
)

// Mode controls container bind-mount permissions (ro default, rw requires explicit ACL confirmation).
type Mode string

const (
	ModeRO Mode = "ro"
	ModeRW Mode = "rw"
)

// SiteAttachment links a Mount to a specific site and relative path under sites/<slug>/public/.
type SiteAttachment struct {
	SiteID        string `json:"site_id"`
	SiteSlug      string `json:"site_slug"`
	MountID       string `json:"mount_id"`
	HostPath      string `json:"host_path"`
	ContainerDir  string `json:"container_dir"`
	Kind          Kind   `json:"kind"`
	Mode          Mode   `json:"mode"`
	TargetRel     string `json:"target_rel"`
	SymlinkExists bool   `json:"symlink_exists"`
	SourceMissing bool   `json:"source_missing"`
	ACLUndoCmd    string `json:"acl_undo_cmd,omitempty"`
}

// Mount models a shared external host directory mapped into containers at /srv/ext/<id> (MNT-01).
type Mount struct {
	ID            string           `json:"id"`
	HostPath      string           `json:"host_path"`
	ContainerDir  string           `json:"container_dir"`
	Kind          Kind             `json:"kind"`
	Mode          Mode             `json:"mode"`
	ACLApplied    bool             `json:"acl_applied"`
	SourceMissing bool             `json:"source_missing"`
	ACLUndoCmd    string           `json:"acl_undo_cmd,omitempty"`
	Sites         []SiteAttachment `json:"sites,omitempty"`
	CreatedAt     string           `json:"created_at"`
}

// AttachRequest configures attaching an external host repository to a website (MNT-01/MNT-02).
type AttachRequest struct {
	SiteSlug   string `json:"site_slug"`
	HostPath   string `json:"host_path"`
	Kind       Kind   `json:"kind"`
	TargetName string `json:"target_name,omitempty"` // plugin/theme folder name or custom relative path
	Mode       Mode   `json:"mode"`                  // ro | rw
	ConfirmACL bool   `json:"confirm_acl"`           // required true when Mode == rw
}

// Impact summarizes which shared services and sites will experience a brief restart during mounts.apply (MNT-02).
type Impact struct {
	ServicesRecreated []string `json:"services_recreated"`
	AffectedSites     []string `json:"affected_sites"`
	Note              string   `json:"note"`
}

// ValidateKind checks whether k is plugin, theme, or custom.
func ValidateKind(k Kind) error {
	switch k {
	case KindPlugin, KindTheme, KindCustom:
		return nil
	default:
		return core.ValidationError("kind", fmt.Sprintf("invalid mount kind %q", k), "Allowed values: plugin, theme, custom.", nil)
	}
}

// ValidateMode checks whether m is ro or rw.
func ValidateMode(m Mode) error {
	switch m {
	case ModeRO, ModeRW:
		return nil
	default:
		return core.ValidationError("mode", fmt.Sprintf("invalid mount mode %q", m), "Allowed values: ro, rw.", nil)
	}
}

// ContainerDirForID returns the canonical container mount point `/srv/ext/<mountID>`.
func ContainerDirForID(mountID string) string {
	return path.Join("/srv/ext", mountID)
}

// ACLUndoCommand returns the exact shell command for a user to remove WooDev POSIX ACLs from a host repo.
func ACLUndoCommand(hostPath string, uid int) string {
	if uid > 0 {
		return fmt.Sprintf("setfacl -R -x u:%d -x d:u:%d %q", uid, uid, hostPath)
	}
	return fmt.Sprintf("setfacl -R -b %q", hostPath)
}

// SanitizeTargetSegment ensures a plugin/theme directory name has no path separators or traversal.
func SanitizeTargetSegment(seg string) (string, error) {
	seg = strings.TrimSpace(seg)
	if seg == "" || seg == "." || seg == ".." || strings.ContainsAny(seg, `/\:*?"<>|`) || strings.HasPrefix(seg, ".") {
		return "", core.ValidationError("target_name", fmt.Sprintf("invalid mount target name %q", seg), "Use a simple folder name without slashes.", nil)
	}
	return seg, nil
}

package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
)

var (
	validSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
	safePassRe  = regexp.MustCompile(`^[A-Za-z0-9_\-]{16,128}$`)
)

// SiteACLEntry describes one site's isolated Valkey/Redis credentials & prefix (RDS-01 / ADR-010 / SPK-04).
type SiteACLEntry struct {
	Slug     string
	RedisDB  int
	Password string
}

// DBStats summarizes key count for a single site's Valkey DB and overall Valkey memory usage (RDS-02).
type DBStats struct {
	RedisDB        int    `json:"redis_db"`
	KeyCount       int64  `json:"key_count"`
	UsedMemoryText string `json:"used_memory_text"`
	Connected      bool   `json:"connected"`
}

// UsernameForSlug returns the deterministic Valkey ACL username for a site slug.
func UsernameForSlug(slug string) string {
	return "site_" + strings.ReplaceAll(strings.TrimSpace(slug), "-", "_")
}

// KeyPrefixForSlug returns the deterministic WP_REDIS_PREFIX for a site slug.
func KeyPrefixForSlug(slug string) string {
	return strings.TrimSpace(slug) + ":"
}

// RenderACLFile deterministically renders `/etc/valkey/users.acl` following SPK-04 & ADR-010:
// - `default` user is locked to `+@all` off (only `+ping` for Docker Compose healthcheck)
// - `woodev_admin` holds full privileges for live `ACL LOAD` and per-DB `FLUSHDB`
// - each site user is scoped to `~<slug>:*` with `+flushdb +info +client|setname -@dangerous -flushall`
func RenderACLFile(adminPass string, sites []SiteACLEntry) ([]byte, error) {
	if !safePassRe.MatchString(adminPass) {
		return nil, core.ValidationError("admin_pass", "invalid Valkey admin password format", "", nil)
	}
	sorted := make([]SiteACLEntry, len(sites))
	copy(sorted, sites)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Slug < sorted[j].Slug })

	var b strings.Builder
	b.WriteString("user default on nopass -@all +ping\n")
	fmt.Fprintf(&b, "user woodev_admin on >%s ~* &* +@all\n", adminPass)
	for _, s := range sorted {
		if !validSlugRe.MatchString(s.Slug) {
			return nil, core.ValidationError("slug", fmt.Sprintf("invalid site slug %q for Redis ACL", s.Slug), "", nil)
		}
		if !safePassRe.MatchString(s.Password) {
			return nil, core.ValidationError("redis_password", fmt.Sprintf("invalid Redis password for site %q", s.Slug), "", nil)
		}
		fmt.Fprintf(&b, "user %s on >%s ~%s* +@all -@dangerous +flushdb +info +client|setname -flushall\n",
			UsernameForSlug(s.Slug), s.Password, KeyPrefixForSlug(s.Slug))
	}
	return []byte(b.String()), nil
}

// Manager manages the shared Valkey/Redis container's per-site ACL file, live `ACL LOAD`, per-DB flush, and stats.
type Manager struct {
	Paths   core.Paths
	Project string
	Docker  docker.Engine
}

// NewManager creates a Valkey/Redis manager scoped to workspace paths and compose project.
func NewManager(paths core.Paths, project string, eng docker.Engine) *Manager {
	if strings.TrimSpace(project) == "" {
		project = "woodev"
	}
	return &Manager{
		Paths:   paths,
		Project: project,
		Docker:  eng,
	}
}

// EnsureAdminPassword reads (or creates with 0600 permissions) `state/secrets/valkey_admin_password`.
func (m *Manager) EnsureAdminPassword() (string, error) {
	secretPath := filepath.Join(m.Paths.StateDir(), "secrets", "valkey_admin_password")
	if raw, err := os.ReadFile(secretPath); err == nil {
		if pass := strings.TrimSpace(string(raw)); safePassRe.MatchString(pass) {
			return pass, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(secretPath), 0o700); err != nil {
		return "", core.ExternalError("fs", "cannot create secrets directory", "", err)
	}
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	pass := hex.EncodeToString(b[:])
	if err := fsutil.AtomicWrite(secretPath, []byte(pass+"\n"), 0o600); err != nil {
		return "", core.ExternalError("fs", "cannot write valkey_admin_password", "", err)
	}
	return pass, nil
}

// SyncACLs atomically writes `generated/valkey/users.acl` and applies it live via `ACL LOAD` (zero container restart!).
func (m *Manager) SyncACLs(ctx context.Context, sites []SiteACLEntry) error {
	adminPass, err := m.EnsureAdminPassword()
	if err != nil {
		return err
	}
	content, err := RenderACLFile(adminPass, sites)
	if err != nil {
		return err
	}
	aclPath := filepath.Join(m.Paths.ValkeyDir(), "users.acl")
	if err := os.MkdirAll(filepath.Dir(aclPath), 0o750); err != nil {
		return core.ExternalError("fs", "cannot create valkey config dir", "", err)
	}
	if err := fsutil.AtomicWrite(aclPath, content, 0o644); err != nil {
		return core.ExternalError("fs", "cannot write users.acl", "", err)
	}

	cid, err := m.findRunningValkey(ctx)
	if err != nil {
		// Container not running yet; file is persisted and will load automatically on container start.
		return nil
	}
	out, err := m.execAdminCommands(ctx, cid, adminPass, "ACL LOAD")
	if err != nil {
		return err
	}
	if !strings.Contains(out, "OK") {
		return core.ExternalError("valkey", "ACL LOAD did not return OK: "+strings.TrimSpace(out), "Inspect generated/valkey/users.acl.", nil)
	}
	return nil
}

// FlushSiteDB flushes strictly the single logical Redis DB index assigned to one site (NEVER FLUSHALL!).
func (m *Manager) FlushSiteDB(ctx context.Context, redisDB int) error {
	if redisDB < 1 || redisDB > 255 {
		return core.ValidationError("redis_db", fmt.Sprintf("invalid site redis_db %d (must be 1..255)", redisDB), "", nil)
	}
	adminPass, err := m.EnsureAdminPassword()
	if err != nil {
		return err
	}
	cid, err := m.findRunningValkey(ctx)
	if err != nil {
		return err
	}
	out, err := m.execAdminCommands(ctx, cid, adminPass, fmt.Sprintf("SELECT %d", redisDB), "FLUSHDB")
	if err != nil {
		return err
	}
	if !strings.Contains(out, "OK") {
		return core.ExternalError("valkey", "FLUSHDB failed: "+strings.TrimSpace(out), "", nil)
	}
	return nil
}

// SiteDBStats returns live key count for `redisDB` and human-readable memory usage of the Valkey service.
func (m *Manager) SiteDBStats(ctx context.Context, redisDB int) (DBStats, error) {
	stats := DBStats{RedisDB: redisDB, UsedMemoryText: "0B"}
	adminPass, err := m.EnsureAdminPassword()
	if err != nil {
		return stats, err
	}
	cid, err := m.findRunningValkey(ctx)
	if err != nil {
		return stats, err
	}
	out, err := m.execAdminCommands(ctx, cid, adminPass, "INFO memory", "INFO keyspace")
	if err != nil {
		return stats, err
	}
	stats.Connected = true
	dbPrefix := fmt.Sprintf("db%d:", redisDB)
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "used_memory_human:") {
			stats.UsedMemoryText = strings.TrimSpace(strings.TrimPrefix(line, "used_memory_human:"))
		}
		if strings.HasPrefix(line, dbPrefix) {
			// Format: db1:keys=42,expires=10,avg_ttl=...
			rest := strings.TrimPrefix(line, dbPrefix)
			for _, kv := range strings.Split(rest, ",") {
				if strings.HasPrefix(kv, "keys=") {
					n, _ := strconv.ParseInt(strings.TrimPrefix(kv, "keys="), 10, 64)
					stats.KeyCount = n
				}
			}
		}
	}
	return stats, nil
}

// execAdminCommands pipes `AUTH woodev_admin <pass>` followed by commands via stdin so no secret ever appears in argv.
func (m *Manager) execAdminCommands(ctx context.Context, cid, adminPass string, cmds ...string) (string, error) {
	var script strings.Builder
	fmt.Fprintf(&script, "AUTH woodev_admin %s\n", adminPass)
	for _, c := range cmds {
		script.WriteString(c)
		script.WriteByte('\n')
	}
	res, err := m.Docker.Exec(ctx, cid, docker.ExecConfig{
		Cmd:   []string{"valkey-cli", "--no-raw"},
		Stdin: strings.NewReader(script.String()),
	})
	if err != nil {
		return "", core.ExternalError("valkey", "failed executing valkey-cli", "Verify redis (Valkey) container is running.", err)
	}
	if res.ExitCode != 0 {
		return "", core.ExternalError("valkey", fmt.Sprintf("valkey-cli error (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Stderr)), "", nil)
	}
	if strings.Contains(res.Stdout, "WRONGPASS") || strings.Contains(res.Stdout, "NOPERM") || strings.Contains(res.Stdout, "(error)") {
		return res.Stdout, core.ExternalError("valkey", "valkey command error: "+strings.TrimSpace(res.Stdout), "", nil)
	}
	return res.Stdout, nil
}

func (m *Manager) findRunningValkey(ctx context.Context) (string, error) {
	if m.Docker == nil {
		return "", core.PreconditionError("docker engine unavailable", "", nil)
	}
	list, err := m.Docker.ListContainers(ctx, m.Project)
	if err != nil {
		return "", err
	}
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == "redis" {
			if c.State != "running" {
				return "", core.PreconditionError(fmt.Sprintf("redis container is not running (state=%s)", c.State), "Start the redis service first.", nil)
			}
			return c.ID, nil
		}
	}
	return "", core.PreconditionError(fmt.Sprintf("redis container not found in project %q", m.Project), "Ensure the shared stack is started.", nil)
}

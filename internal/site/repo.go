package site

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/store"
)

const (
	minSiteUID   = 20001
	maxSiteUID   = 59999
	minRedisDB   = 1
	maxRedisDB   = 255
)

// Repository manages SQLite persistence and atomic resource allocations for sites (SITE-01).
type Repository struct {
	store *store.Store
}

// NewRepository creates a site repository backed by SQLite store.
func NewRepository(st *store.Store) *Repository {
	return &Repository{store: st}
}

// AllocateAndInsert atomically validates uniqueness, allocates unique UID & RedisDB, generates credentials,
// and inserts the site record in lifecycle='provisioning' inside a single SQLite write transaction.
func (r *Repository) AllocateAndInsert(ctx context.Context, raw CreateRequest, defaultSuffix, defaultRuntime string) (*Site, map[SecretKind]string, error) {
	req, domain, err := NormalizeCreateRequest(raw, defaultSuffix, defaultRuntime)
	if err != nil {
		return nil, nil, err
	}

	siteID := "s_" + randomHex(8)
	dbName, dbUser := DeriveDBIdentifiers(req.Slug, siteID)
	if req.Kind == KindBlank && req.SkipDB {
		dbName = "none:" + siteID
		dbUser = "none:" + siteID
	}
	dbPass := randomHex(16)    // 32 hex chars
	wpPass := randomHex(12)    // 24 hex chars
	redisPass := randomHex(16) // 32 hex chars
	now := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := r.store.Writer().BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, core.ExternalError("sqlite", "cannot begin allocation transaction", "", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 1. Check slug & domain conflicts
	var existing int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE slug = ? OR domain = ?`, req.Slug, domain).Scan(&existing); err != nil {
		return nil, nil, core.ExternalError("sqlite", "failed to check site uniqueness", "", err)
	}
	if existing > 0 {
		return nil, nil, core.ConflictError(
			fmt.Sprintf("a site with slug %q or domain %q already exists", req.Slug, domain),
			"Choose a different site name or slug.",
			nil,
		)
	}

	// 2. Ensure target runtime exists
	var rtCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runtimes WHERE id = ?`, req.RuntimeID).Scan(&rtCount); err != nil {
		return nil, nil, core.ExternalError("sqlite", "failed to verify runtime", "", err)
	}
	if rtCount == 0 {
		return nil, nil, core.PreconditionError(
			fmt.Sprintf("PHP runtime %q is not installed", req.RuntimeID),
			"Install the runtime or select an available PHP version.",
			nil,
		)
	}

	// 3. Allocate lowest unused UID in [20001..59999]
	uid, err := allocateLowestInt(ctx, tx, "uid", minSiteUID, maxSiteUID)
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO allocations(kind, value, owner_type, owner_id, state, allocated_at) VALUES('uid', ?, 'site', ?, 'active', ?)`,
		uid, siteID, now,
	); err != nil {
		return nil, nil, core.ExternalError("sqlite", "failed to persist UID allocation", "", err)
	}

	// 4. Allocate lowest unused Redis DB index in [1..255]
	redisDB, err := allocateLowestInt(ctx, tx, "redis_db", minRedisDB, maxRedisDB)
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO allocations(kind, value, owner_type, owner_id, state, allocated_at) VALUES('redis_db', ?, 'site', ?, 'active', ?)`,
		redisDB, siteID, now,
	); err != nil {
		return nil, nil, core.ExternalError("sqlite", "failed to persist Redis DB allocation", "", err)
	}

	// 5. Insert site row in lifecycle='provisioning'
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO sites(
			id, slug, name, domain, kind, runtime_id, uid, db_name, db_user, redis_db,
			enabled, https_enabled, xdebug_enabled, redis_enabled, wp_version, wp_env_type,
			lifecycle, last_error, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 0, 0, 0, ?, 'local', ?, '', ?, ?)`,
		siteID, req.Slug, req.Name, domain, string(req.Kind), req.RuntimeID,
		uid, dbName, dbUser, redisDB, req.WPVersion, string(LifecycleProvisioning), now, now,
	); err != nil {
		return nil, nil, core.ExternalError("sqlite", "failed to insert site record", "", err)
	}

	// 6. Store site secrets in site_secrets
	secrets := map[SecretKind]string{
		SecretDBPassword:      dbPass,
		SecretWPAdminUser:     req.AdminUser,
		SecretWPAdminPassword: wpPass,
		SecretRedisPassword:   redisPass,
	}
	for k, v := range secrets {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO site_secrets(site_id, kind, value, updated_at) VALUES(?, ?, ?, ?)`,
			siteID, string(k), v, now,
		); err != nil {
			return nil, nil, core.ExternalError("sqlite", "failed to store site secret", "", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, core.ExternalError("sqlite", "failed to commit site allocation", "", err)
	}

	s := &Site{
		ID:        siteID,
		Slug:      req.Slug,
		Name:      req.Name,
		Domain:    domain,
		Kind:      req.Kind,
		RuntimeID: req.RuntimeID,
		UID:       uid,
		DBName:    dbName,
		DBUser:    dbUser,
		RedisDB:   redisDB,
		Enabled:   true,
		WPVersion: req.WPVersion,
		WPEnvType: "local",
		Lifecycle: LifecycleProvisioning,
		CreatedAt: now,
		UpdatedAt: now,
	}
	return s, secrets, nil
}

// ReleaseAndDelete removes the site row (cascading secrets) and releases its UID/RedisDB allocations.
func (r *Repository) ReleaseAndDelete(ctx context.Context, siteID string) error {
	tx, err := r.store.Writer().BeginTx(ctx, nil)
	if err != nil {
		return core.ExternalError("sqlite", "cannot begin delete transaction", "", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM allocations WHERE owner_type = 'site' AND owner_id = ?`, siteID); err != nil {
		return core.ExternalError("sqlite", "failed to release site allocations", "", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sites WHERE id = ?`, siteID); err != nil {
		return core.ExternalError("sqlite", "failed to delete site record", "", err)
	}
	return tx.Commit()
}

// GetBySlug loads a single Site by slug.
func (r *Repository) GetBySlug(ctx context.Context, slug string) (*Site, error) {
	row := r.store.Reader().QueryRowContext(ctx,
		`SELECT id, slug, name, domain, kind, runtime_id, uid, db_name, db_user, redis_db,
		        enabled, https_enabled, xdebug_enabled, redis_enabled, wp_version, wp_env_type,
		        lifecycle, last_error, created_at, updated_at
		 FROM sites WHERE slug = ?`, slug,
	)
	s, err := scanSite(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, core.NotFoundError(fmt.Sprintf("site %q not found", slug), "Check site slug.", err)
	}
	if err != nil {
		return nil, core.ExternalError("sqlite", "failed to load site", "", err)
	}
	return s, nil
}

// List queries sites matching filter and sort criteria.
func (r *Repository) List(ctx context.Context, f ListFilter) ([]Site, error) {
	var where []string
	var args []any

	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		where = append(where, `(LOWER(name) LIKE ? OR LOWER(slug) LIKE ? OR LOWER(domain) LIKE ?)`)
		args = append(args, like, like, like)
	}
	if st := strings.TrimSpace(f.Status); st != "" && st != "all" {
		where = append(where, `lifecycle = ?`)
		args = append(args, st)
	}
	if rt := strings.TrimSpace(f.RuntimeID); rt != "" && rt != "all" {
		where = append(where, `runtime_id = ?`)
		args = append(args, rt)
	}

	query := `SELECT id, slug, name, domain, kind, runtime_id, uid, db_name, db_user, redis_db,
	                 enabled, https_enabled, xdebug_enabled, redis_enabled, wp_version, wp_env_type,
	                 lifecycle, last_error, created_at, updated_at
	          FROM sites`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}

	orderCol := "created_at"
	switch f.SortBy {
	case "name":
		orderCol = "LOWER(name)"
	case "domain":
		orderCol = "domain"
	case "runtime_id":
		orderCol = "runtime_id"
	case "lifecycle":
		orderCol = "lifecycle"
	}
	dir := "DESC"
	if strings.EqualFold(f.SortDir, "asc") {
		dir = "ASC"
	}
	query += fmt.Sprintf(" ORDER BY %s %s", orderCol, dir)

	rows, err := r.store.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, core.ExternalError("sqlite", "failed to list sites", "", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Site, 0)
	for rows.Next() {
		s, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, nil
}

// UpdateLifecycle updates a site's lifecycle state and last_error message.
func (r *Repository) UpdateLifecycle(ctx context.Context, siteID string, lc Lifecycle, lastErr string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	enabled := 1
	if lc == LifecycleDisabled {
		enabled = 0
	}
	_, err := r.store.Writer().ExecContext(ctx,
		`UPDATE sites SET lifecycle = ?, enabled = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		string(lc), enabled, lastErr, now, siteID,
	)
	if err != nil {
		return core.ExternalError("sqlite", "failed to update site lifecycle", "", err)
	}
	return nil
}

// UpdateWPEnvType persists the site's WP_ENVIRONMENT_TYPE in SQLite (WP-02).
func (r *Repository) UpdateWPEnvType(ctx context.Context, siteID, envType string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := r.store.Writer().ExecContext(ctx,
		`UPDATE sites SET wp_env_type = ?, updated_at = ? WHERE id = ?`,
		envType, now, siteID,
	)
	if err != nil {
		return core.ExternalError("sqlite", "failed to update wp_env_type", "", err)
	}
	return nil
}

// GetSecret retrieves a single secret from site_secrets.
func (r *Repository) GetSecret(ctx context.Context, siteID string, kind SecretKind) (string, error) {
	var val string
	err := r.store.Reader().QueryRowContext(ctx,
		`SELECT value FROM site_secrets WHERE site_id = ? AND kind = ?`,
		siteID, string(kind),
	).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", core.NotFoundError(fmt.Sprintf("secret %q not found", kind), "", err)
	}
	if err != nil {
		return "", core.ExternalError("sqlite", "failed to load site secret", "", err)
	}
	return val, nil
}

// SetSecret upserts a secret in site_secrets.
func (r *Repository) SetSecret(ctx context.Context, siteID string, kind SecretKind, val string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := r.store.Writer().ExecContext(ctx,
		`INSERT INTO site_secrets(site_id, kind, value, updated_at) VALUES(?, ?, ?, ?)
		 ON CONFLICT(site_id, kind) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		siteID, string(kind), val, now,
	)
	return err
}

func allocateLowestInt(ctx context.Context, tx *sql.Tx, kind string, minVal, maxVal int) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT value FROM allocations WHERE kind = ? ORDER BY value ASC`, kind)
	if err != nil {
		return 0, core.ExternalError("sqlite", "failed to scan allocations", "", err)
	}
	defer func() { _ = rows.Close() }()

	used := make(map[int]bool)
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return 0, err
		}
		used[v] = true
	}
	for v := minVal; v <= maxVal; v++ {
		if !used[v] {
			return v, nil
		}
	}
	return 0, core.PreconditionError(fmt.Sprintf("exhausted %s allocation pool (%d..%d)", kind, minVal, maxVal), "Delete unused sites to free allocations.", nil)
}

type scannable interface {
	Scan(dest ...any) error
}

func scanSite(r scannable) (*Site, error) {
	var s Site
	var kind, lc string
	var en, https, xdb, red int
	err := r.Scan(
		&s.ID, &s.Slug, &s.Name, &s.Domain, &kind, &s.RuntimeID, &s.UID, &s.DBName, &s.DBUser, &s.RedisDB,
		&en, &https, &xdb, &red, &s.WPVersion, &s.WPEnvType, &lc, &s.LastError, &s.CreatedAt, &s.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	s.Kind = Kind(kind)
	s.Lifecycle = Lifecycle(lc)
	s.Enabled = en != 0
	s.HTTPSEnabled = https != 0
	s.XdebugEnabled = xdb != 0
	s.RedisEnabled = red != 0
	return &s, nil
}

func randomHex(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// CheckRuntimeReady verifies that targetRuntimeID exists in `runtimes` and has status='ready'.
func (r *Repository) CheckRuntimeReady(ctx context.Context, runtimeID string) error {
	var status string
	err := r.store.Reader().QueryRowContext(ctx, `SELECT status FROM runtimes WHERE id = ?`, runtimeID).Scan(&status)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return core.PreconditionError(
				fmt.Sprintf("PHP runtime %q is not installed", runtimeID),
				"Install it first via `woodev php install` or the Runtimes page.",
				err,
			)
		}
		return core.ExternalError("sqlite", "failed to inspect runtime", "", err)
	}
	if status != "ready" {
		return core.PreconditionError(
			fmt.Sprintf("PHP runtime %q is %q (must be ready)", runtimeID, status),
			"Wait for runtime installation to finish.",
			nil,
		)
	}
	return nil
}

// UpdateRuntimeID atomically updates a site's active PHP runtime_id in SQLite (RT-11).
func (r *Repository) UpdateRuntimeID(ctx context.Context, siteID, runtimeID string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := r.store.Writer().ExecContext(ctx,
		`UPDATE sites SET runtime_id = ?, updated_at = ? WHERE id = ?`,
		runtimeID, now, siteID,
	)
	if err != nil {
		return core.ExternalError("sqlite", "failed to update site runtime_id", "", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return core.NotFoundError("site not found", "", nil)
	}
	return nil
}

// GetPHPSettingsJSON loads raw `sites.php_settings_json` for siteID.
func (r *Repository) GetPHPSettingsJSON(ctx context.Context, siteID string) (string, error) {
	var raw string
	err := r.store.Reader().QueryRowContext(ctx, `SELECT php_settings_json FROM sites WHERE id = ?`, siteID).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", core.NotFoundError("site not found", "", err)
		}
		return "", core.ExternalError("sqlite", "failed to read site php_settings_json", "", err)
	}
	return raw, nil
}

// UpdatePHPSettingsJSON persists `sites.php_settings_json` for siteID (RT-12).
func (r *Repository) UpdatePHPSettingsJSON(ctx context.Context, siteID, rawJSON string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := r.store.Writer().ExecContext(ctx,
		`UPDATE sites SET php_settings_json = ?, updated_at = ? WHERE id = ?`,
		rawJSON, now, siteID,
	)
	if err != nil {
		return core.ExternalError("sqlite", "failed to update site php_settings_json", "", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return core.NotFoundError("site not found", "", nil)
	}
	return nil
}

// GetRuntimeConfigJSON loads `runtimes.config_json` for runtimeID so site pools inherit runtime PM defaults.
func (r *Repository) GetRuntimeConfigJSON(ctx context.Context, runtimeID string) string {
	var raw string
	if err := r.store.Reader().QueryRowContext(ctx, `SELECT config_json FROM runtimes WHERE id = ?`, runtimeID).Scan(&raw); err != nil {
		return "{}"
	}
	return raw
}

// SetRedisEnabled persists `sites.redis_enabled` (RDS-02).
func (r *Repository) SetRedisEnabled(ctx context.Context, siteID string, enabled bool) error {
	val := 0
	if enabled {
		val = 1
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := r.store.Writer().ExecContext(ctx,
		`UPDATE sites SET redis_enabled = ?, updated_at = ? WHERE id = ?`,
		val, now, siteID,
	)
	if err != nil {
		return core.ExternalError("sqlite", "failed to update sites.redis_enabled", "", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return core.NotFoundError("site not found", "", nil)
	}
	return nil
}

// UpdateKind updates `sites.kind` (e.g. after restoring a WP/Woo backup into a blank site).
func (r *Repository) UpdateKind(ctx context.Context, siteID string, kind Kind) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := r.store.Writer().ExecContext(ctx, `UPDATE sites SET kind = ?, updated_at = ? WHERE id = ?`, string(kind), now, siteID)
	return err
}

// SetHTTPSEnabled persists `sites.https_enabled` (TLS-02).
func (r *Repository) SetHTTPSEnabled(ctx context.Context, siteID string, enabled bool) error {
	val := 0
	if enabled {
		val = 1
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := r.store.Writer().ExecContext(ctx, `UPDATE sites SET https_enabled = ?, updated_at = ? WHERE id = ?`, val, now, siteID)
	return err
}

// SetXdebugEnabled persists `sites.xdebug_enabled` (XDB-01).
func (r *Repository) SetXdebugEnabled(ctx context.Context, siteID string, enabled bool) error {
	val := 0
	if enabled {
		val = 1
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := r.store.Writer().ExecContext(ctx, `UPDATE sites SET xdebug_enabled = ?, updated_at = ? WHERE id = ?`, val, now, siteID)
	return err
}

// UpdateMetadata updates display name, domain (checking uniqueness), and wp_env_type for a site (SITE-21).
func (r *Repository) UpdateMetadata(ctx context.Context, siteID, name, domain, wpEnvType string) error {
	if domain != "" {
		var conflict int
		if err := r.store.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE domain = ? AND id != ?`, domain, siteID).Scan(&conflict); err != nil {
			return err
		}
		if conflict > 0 {
			return core.ConflictError(fmt.Sprintf("domain %q is already assigned to another website", domain), "Choose a unique domain.", nil)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := r.store.Writer().ExecContext(ctx,
		`UPDATE sites SET name = ?, domain = ?, wp_env_type = ?, updated_at = ? WHERE id = ?`,
		name, domain, wpEnvType, now, siteID,
	)
	return err
}

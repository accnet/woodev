# WooDev — Site Model, Allocations & Service Contract (`SITE-01`)

> Nguồn: [Data Model](../architecture/data-model.md) · [ADR-004](../architecture/decisions.md) · [ADR-009](../architecture/decisions.md) · [ADR-010](../architecture/decisions.md) · [Lifecycle Contract](./lifecycle.md)
> Cập nhật lần cuối: 2026-12-05

Tài liệu chuẩn hóa aggregate `site.Site`, quy tắc validation, thuật toán cấp phát tài nguyên trong transaction SQLite (`UID`, `RedisDB`, `DBName`, `DBUser`, `site_secrets`), và interface `site.Service` dùng chung cho `internal/web`, `internal/api`, và CLI.

---

## 1. Aggregate & Enums (`internal/site`)

```go
type Kind string // "wp" | "woo" | "blank"

type Lifecycle string // "provisioning" | "ready" | "disabled" | "failed" | "deleting"

type Site struct {
    ID            string    `json:"id"`
    Slug          string    `json:"slug"`
    Name          string    `json:"name"`
    Domain        string    `json:"domain"`       // host only, e.g. "my-shop.localhost" (port appended for URLs)
    Kind          Kind      `json:"kind"`
    RuntimeID     string    `json:"runtime_id"`   // e.g. "php-8.3"
    UID           int       `json:"uid"`          // unique in [20001..59999]
    DBName        string    `json:"db_name"`      // deterministic "wp_<slug_safe>"
    DBUser        string    `json:"db_user"`      // deterministic "u_<slug_safe>"
    RedisDB       int       `json:"redis_db"`     // unique in [1..255]
    Enabled       bool      `json:"enabled"`
    HTTPSEnabled  bool      `json:"https_enabled"`
    XdebugEnabled bool      `json:"xdebug_enabled"`
    RedisEnabled  bool      `json:"redis_enabled"`
    WPVersion     string    `json:"wp_version"`
    WPEnvType     string    `json:"wp_env_type"`
    Lifecycle     Lifecycle `json:"lifecycle"`
    LastError     string    `json:"last_error,omitempty"`
    CreatedAt     string    `json:"created_at"`
    UpdatedAt     string    `json:"updated_at"`
}
```

## 2. Quy tắc Validation

- **Slug:** khớp `^[a-z0-9][a-z0-9-]{1,40}$`, không kết thúc bằng `-`, không nằm trong danh sách reserved (`localhost`, `woodev`, `nginx`, `mariadb`, `mysql`, `redis`, `valkey`, `mailpit`, `adminer`, `php`, `www`, `default`, `admin`, `root`, `api`, `assets`, `sites`, `services`, `runtimes`, `backups`, `settings`, `onboarding`, `system`, `internal`).
- **Domain:** `<slug>.localhost` (mặc định ADR-009) hoặc `<slug>.test` (tùy chọn); không chấp nhận `localhost` trần, không trùng site khác.
- **Allocations (Atomic SQLite Transaction):**
  - `UID`: cấp số nhỏ nhất chưa dùng trong `[20001..59999]`, ghi bảng `allocations(kind='uid')`.
  - `RedisDB`: cấp số nhỏ nhất chưa dùng trong `[1..255]`, ghi bảng `allocations(kind='redis_db')`.
  - `DBName` / `DBUser`: sinh deterministic từ slug (`-` → `_`, tiền tố `wp_` / `u_`, rút gọn kèm hậu tố ngắn từ ID nếu dài hơn giới hạn).
  - **Secrets (`site_secrets`):** `db_password` (32 hex chars), `wp_admin_password`, `wp_admin_user`, `redis_password` — không bao giờ trả trực tiếp trong `List`/`Get` mặc định; chỉ expose qua `RevealSecret` có audit.

## 3. Service Interface (`site.Service`)

```go
type Service interface {
    Create(ctx context.Context, req CreateRequest, actor string) (jobs.JobID, string, error)
    Get(ctx context.Context, slug string) (*Site, error)
    List(ctx context.Context, filter ListFilter) ([]Site, error)
    Enable(ctx context.Context, slug, actor string) (jobs.JobID, error)
    Disable(ctx context.Context, slug, actor string) (jobs.JobID, error)
    Delete(ctx context.Context, slug string, exportDB bool, actor string) (jobs.JobID, error)
    RevealSecret(ctx context.Context, slug string, kind SecretKind) (string, error)
}
```

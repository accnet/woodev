# WooDev — JSON API v1 Contract

> Nguồn: [ADR-006](../architecture/decisions.md) · [Data Model](../architecture/data-model.md) · [Tasks](../planning/tasks.md) (`FND-12`, `CLI-01`, `SITE-01`)
> Cập nhật lần cuối: 2026-12-05

JSON API `/api/v1` phục vụ qua **Unix domain socket** (`$XDG_RUNTIME_DIR/woodev.sock`, fallback `~/WooDev/state/woodev.sock`, quyền `0600`) cho CLI (`woodev`) và các client cục bộ tương lai (MCP Server). Mọi handler `internal/api` dùng chung application services với `internal/web`.

---

## 1. Quy ước chung

- **Transport:** HTTP/1.1 over Unix domain socket (`http://unix/api/v1/...`).
- **Headers:**
  - `Content-Type: application/json`
  - `X-WooDev-CLI-Version: <semver>` (server trả `X-WooDev-Daemon-Version: <semver>` để kiểm tra tương thích)
- **Async Operations:** Mọi thao tác thay đổi hạ tầng trả `202 Accepted` kèm `{"job_id": "j_...", "status": "queued"}`. Client có thể theo dõi tiến độ qua `GET /api/v1/jobs/{id}` hoặc stream SSE `GET /api/v1/events?topics=jobs&job_id={id}`.
- **Typed Error Envelope (`FND-02`):**

```json
{
  "error": {
    "code": "validation_error",
    "message": "Invalid site slug",
    "field": "slug",
    "hint": "Use lowercase letters, numbers, and hyphens (2-41 chars)."
  }
}
```

| Go Typed Error | `error.code` | HTTP Status | CLI Exit Code |
|---|---|---|---|
| `ErrValidation` | `validation_error` | `422` | `2` |
| `ErrNotFound` | `not_found` | `404` | `3` |
| `ErrConflict` | `conflict` | `409` | `4` |
| `ErrPrecondition` | `precondition_failed` | `412` | `5` |
| `ErrExternal{Tool}` | `external_error` | `502` / `503` | `6` |
| Internal / unexpected | `internal_error` | `500` | `1` |

---

## 2. Endpoints (MVP v0.1 + v1.0)

### 2.1 System & Onboarding
- `GET /api/v1/version` → `{version, commit, api_version: "v1", pid, panel_url}`
- `GET /api/v1/status` → `{initialized, docker_reachable, stack_health, services[], sites_summary{total, ready, disabled, degraded, error}, active_jobs}`
- `GET /api/v1/doctor` → `PreflightReport{platform, checks[]}`
- `POST /api/v1/init` → `{workspace_path, http_port, https_port, domain_suffix, default_php, auto_start}` → `202 {job_id}`

### 2.2 Stack & Services
- `GET /api/v1/services` → `{services[]}`
- `GET /api/v1/services/{name}/impact?action=restart|stop` → `{service, action, affected_sites[], estimated_downtime_sec}`
- `POST /api/v1/stack/{start|stop|restart}` → `202 {job_id}`
- `POST /api/v1/services/{name}/{start|stop|restart}` → `202 {job_id}`

### 2.3 Websites
- `GET /api/v1/sites?q=&status=&runtime=&sort=&dir=` → `{sites[]}`
- `POST /api/v1/sites` → `{name, slug?, domain_suffix?, kind("wp"|"woo"|"blank"), runtime_id?, wp_version?, admin_user?, admin_email?, wp_debug?}` → `202 {job_id, slug}`
- `GET /api/v1/sites/{slug}` → `SiteDetail` (secrets mặc định bị ẩn; reveal qua endpoint riêng)
- `POST /api/v1/sites/{slug}/secrets/reveal` → `{kind}` → `{value}` (audit vào `activity`)
- `POST /api/v1/sites/{slug}/enable` → `202 {job_id}`
- `POST /api/v1/sites/{slug}/disable` → `202 {job_id}`
- `POST /api/v1/sites/{slug}/fix-permissions` → `202 {job_id}`
- `PATCH /api/v1/sites/{slug}/wp-config` → `{wp_debug?, wp_debug_log?, wp_debug_display?, wp_env_type?}` → `200 {updated}`
- `DELETE /api/v1/sites/{slug}` → `{confirm_slug, export_db}` → `202 {job_id}`

### 2.4 Jobs, Logs & Events
- `GET /api/v1/jobs?limit=50&status=` → `{jobs[]}`
- `GET /api/v1/jobs/{id}` → `JobDetail{id, type, target, status, progress_pct, steps[], error}`
- `POST /api/v1/jobs/{id}/{cancel|retry|resume|rollback}` → `200` / `202 {job_id}`
- `GET /api/v1/logs/sources` → `{sources[]}`
- `GET /api/v1/logs/stream?source=&level=&q=&tail=200&follow=true` → `text/event-stream` (`LogLine`)
- `GET /api/v1/events?topics=jobs,sites,services` → `text/event-stream`

### 2.5 v1.0 Extensions (`P5`–`P8`)
- `GET/POST/DELETE /api/v1/runtimes` · `POST /api/v1/sites/{slug}/php` (switch PHP version)
- `POST /api/v1/sites/{slug}/db/{export|import|reset}` · `POST /api/v1/adminer/{start|stop}`
- `POST /api/v1/sites/{slug}/redis/{enable|disable|flush}`
- `GET/POST/DELETE /api/v1/backups` · `POST /api/v1/backups/{id}/{verify|restore}` · `POST /api/v1/sites/{slug}/clone`
- `GET/POST/DELETE /api/v1/mounts` · `POST /api/v1/sites/{slug}/https/{enable|disable}` · `POST /api/v1/sites/{slug}/xdebug/{enable|disable}`

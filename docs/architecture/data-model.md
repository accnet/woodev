# WooDev — Data Model & SQLite Schema (v1)

> Nguồn: [ADR-002](decisions.md) · [ADR-007](decisions.md) · [ADR-017](decisions.md) · [Tasks](../planning/tasks.md) (`FND-04`, `SITE-01`, `BKP-01`, `MNT-01`)
> Cập nhật lần cuối: 2026-12-05

SQLite (`modernc.org/sqlite`, WAL mode, `busy_timeout=5000`, `foreign_keys=ON`, 1 writer connection, file mode `0600`) là single source of truth cho toàn bộ desired state, allocations, jobs và activity.

---

## 1. Entity-Relationship Diagram (ERD)

```mermaid
erDiagram
  settings {
    TEXT key PK
    TEXT value
    TEXT updated_at
  }

  runtimes {
    TEXT id PK
    TEXT php_version
    TEXT profile
    TEXT image_tag
    TEXT dockerfile_hash
    INTEGER is_default
    TEXT config_json
    TEXT status
    TEXT created_at
    TEXT updated_at
  }

  sites {
    TEXT id PK
    TEXT slug UK
    TEXT name
    TEXT domain UK
    TEXT kind
    TEXT runtime_id FK
    INTEGER uid UK
    TEXT db_name UK
    TEXT db_user UK
    INTEGER redis_db UK
    INTEGER enabled
    INTEGER https_enabled
    INTEGER xdebug_enabled
    INTEGER redis_enabled
    TEXT wp_version
    TEXT wp_env_type
    TEXT lifecycle
    TEXT last_error
    TEXT created_at
    TEXT updated_at
  }

  site_secrets {
    TEXT site_id PK
    TEXT kind PK
    TEXT value
    TEXT updated_at
  }

  allocations {
    TEXT kind PK
    INTEGER value PK
    TEXT owner_type
    TEXT owner_id
    TEXT state
    TEXT allocated_at
  }

  mounts {
    TEXT id PK
    TEXT host_path
    TEXT kind
    TEXT mode
    INTEGER acl_applied
    TEXT created_at
  }

  site_mounts {
    TEXT site_id PK
    TEXT mount_id PK
    TEXT target_rel
  }

  jobs {
    TEXT id PK
    TEXT type
    TEXT target_type
    TEXT target_id
    TEXT status
    TEXT locks_json
    TEXT params_json
    INTEGER progress_pct
    TEXT error_code
    TEXT error_message
    TEXT created_at
    TEXT started_at
    TEXT finished_at
  }

  job_steps {
    TEXT job_id PK
    INTEGER seq PK
    TEXT name
    INTEGER weight
    INTEGER resumable
    TEXT status
    TEXT output
    TEXT error_message
    TEXT started_at
    TEXT finished_at
  }

  activity {
    INTEGER id PK
    TEXT job_id FK
    TEXT actor
    TEXT action
    TEXT target_type
    TEXT target_id
    TEXT level
    TEXT summary
    TEXT created_at
  }

  backups {
    TEXT id PK
    TEXT site_id FK
    TEXT site_slug
    TEXT kind
    TEXT file_path
    INTEGER size_bytes
    TEXT sha256
    TEXT manifest_json
    INTEGER verified
    TEXT created_at
  }

  runtimes ||--o{ sites : "serves"
  sites ||--o{ site_secrets : "owns"
  sites ||--o{ site_mounts : "attaches"
  mounts ||--o{ site_mounts : "mounted_into"
  sites ||--o{ backups : "archived_in"
  jobs ||--o{ job_steps : "executes"
  jobs ||--o{ activity : "records"
```

---

## 2. Chi tiết bảng & Quy tắc toàn vẹn

### 2.1 `schema_migrations`
Quản lý bởi migration runner nội bộ (`FND-04`): `(version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`. Trước mỗi lần nâng version, runner tự copy `woodev.db` (WAL checkpoint trước) sang `state/woodev.db.bak-<timestamp>`.

### 2.2 `settings`
Key-value phẳng cho cấu hình hệ thống (`initialized`, `workspace_path`, `backups_path`, `http_port`, `https_port`, `panel_port`, `mailpit_port`, `domain_suffix`, `default_runtime_id`, `auto_start`, `default_ide`, `appearance`, `lan_access`, `ownership_mode`, `retention_count`).

### 2.3 `runtimes`
- `id`: ví dụ `php-8.3`, `php-8.3-debug`, `php-8.1`.
- `profile`: `standard` | `debug`.
- `dockerfile_hash`: SHA-256 của Dockerfile embed → chỉ rebuild khi khác hash (`RT-01`).
- `config_json`: cấu hình cấp runtime (`extensions`, `opcache_memory_mb`, `pm_defaults`).
- Ràng buộc xóa: `ON DELETE RESTRICT` trên `sites.runtime_id` — không bao giờ xóa runtime khi còn site phụ thuộc.

### 2.4 `sites` & `site_secrets`
- `slug`: regex `^[a-z0-9][a-z0-9-]{1,40}$`, duy nhất.
- `domain`: `<slug>.<suffix>` (mặc định `.localhost`, cho phép `.test`), cấm `localhost` trần và tên reserved (`woodev.localhost`, `mailpit.localhost`).
- `kind`: `wp` | `woo` | `blank`.
- `lifecycle`: `provisioning` | `ready` | `disabled` | `failed` | `deleting`.
- `site_secrets` (`ON DELETE CASCADE` theo `sites.id`): tách biệt khỏi bảng `sites` để API list/UI không bao giờ vô tình serialize mật khẩu (`kind`: `wp_admin_password`, `db_password`, `redis_password`). File DB có quyền `0600`.

### 2.5 `allocations`
Cấp phát nguyên tử trong transaction SQLite (`SITE-01`):
- `kind='uid'`: dải `20000`–`29999`. `state`: `active` | `released` | `quarantined` (không tái sử dụng UID nếu thư mục cũ chưa xóa sạch).
- `kind='redis_db'`: dải `1`–`255` (DB `0` để trống mặc định).
- `kind='port'`: theo dõi port đã gán cho các dịch vụ (HTTP, HTTPS, Mailpit, Adminer, MariaDB publish opt-in).
- Khóa chính `(kind, value)` đảm bảo duy nhất tuyệt đối dưới tạo đồng thời nhiều site.

### 2.6 `mounts` & `site_mounts` *(Schema sẵn sàng cho P8 `MNT-01`)*
- Lưu khai báo external plugin/theme/custom repo mounts (`host_path`, `kind`, `mode` = `ro|rw`, `acl_applied`).
- `site_mounts` liên kết nhiều-nhiều (`target_rel` vd `wp-content/plugins/my-plugin`, `UNIQUE(site_id, target_rel)` để chặn path conflict trong cùng site).

### 2.7 `jobs`, `job_steps` & `activity`
- `jobs.status`: `queued` | `running` | `succeeded` | `failed` | `failed_rollback` | `cancelled` | `interrupted` | `rolled_back`.
- `jobs.locks_json`: danh sách khóa đã khai báo theo thứ tự chuẩn (`["stack:r", "runtime:php-8.3:r", "site:my-shop:w"]`).
- `job_steps.output`: cắt giới hạn (vd 64 KiB/step) để không phình SQLite khi stream build log dài.
- `activity`: nhật ký kiểm toán sự kiện người dùng và hệ thống (`actor`: `web` | `cli` | `daemon`).

### 2.8 `backups` *(Schema sẵn sàng cho P7 `BKP-01`)*
- `site_id` dùng `ON DELETE SET NULL` (giữ nguyên bản ghi backup và file SQL export kể cả sau khi xóa website!).
- `manifest_json`: lưu nguyên văn `manifest.json` (gồm `external_mounts` tham chiếu, không đóng gói repo ngoài).

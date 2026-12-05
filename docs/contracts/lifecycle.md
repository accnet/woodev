# WooDev — Lifecycle, Job Engine & State Machine Contract

> Nguồn: [ADR-007](../architecture/decisions.md) · [User Flows](../product/user-flows.md) · [Tasks](../planning/tasks.md) (`FND-06`, `FND-07`, `SITE-02`, `SITE-03`, `BKP-01`)
> Cập nhật lần cuối: 2026-12-05

Tài liệu định nghĩa các state machine dùng chung giữa backend (`internal/jobs`, `internal/site`, `internal/stack`) và UI (`internal/web`), quy tắc khóa (locking), danh sách step + Undo của mọi thao tác cốt lõi và định dạng backup manifest.

---

## 1. Site Lifecycle State Machine (`SITE-02`)

```mermaid
stateDiagram-v2
  [*] --> provisioning : site.create
  provisioning --> ready : all steps pass + HTTP probe ok
  provisioning --> failed : step fails & rollback incomplete
  provisioning --> [*] : step fails & rollback clean
  ready --> disabled : site.disable
  disabled --> ready : site.enable
  ready --> deleting : site.delete
  disabled --> deleting : site.delete
  failed --> deleting : site.delete
  deleting --> [*] : delete succeeded
  deleting --> failed : delete failed (retryable)
```

**Phân tách trạng thái hiển thị (`FR-02.6`):**
- `Lifecycle` (`site.Lifecycle` trong `internal/site/model.go`): trạng thái mong muốn/vòng đời trong SQLite (`provisioning`, `ready`, `disabled`, `failed`, `deleting`). Hợp lệ hóa chuyển trạng thái qua `site.CanTransition(from, to)`.
- `SiteHealth` (`site.Health` trong `internal/site/lifecycle.go`): kết quả quan sát riêng của site (`ok`, `pool_missing`, `http_error`, `disabled`, `unknown`).
- `DependencyWarning` (`site.ComputeStatusView` trong `internal/site/lifecycle.go`): tổng hợp từ trạng thái shared services (ví dụ `degraded: database service stopped`, `web server (nginx) stopped`, `PHP runtime (php-8.3) stopped`) — tuyệt đối không ghi đè `Lifecycle` thành `failed` khi chỉ do MariaDB đang dừng. UI và orchestration dùng chung `site.Lifecycle`, `site.Health`, `site.StatusView` và các hằng `site.Step*`.

---

## 2. Job Engine State Machine & Locking (`FND-06`, `FND-07`)

```mermaid
stateDiagram-v2
  [*] --> queued : Submit()
  queued --> running : acquired locks
  queued --> cancelled : Cancel()
  running --> succeeded : all steps Do() ok
  running --> rolled_back : step fails/cancelled & all Undo() ok
  running --> failed_rollback : step fails & at least 1 Undo() fails
  running --> interrupted : daemon crashed / restarted
  interrupted --> running : Resume() (all remaining steps Resumable)
  interrupted --> rolled_back : Rollback() (reverse Undo())
```

### Thứ tự khóa bắt buộc (Deadlock-Free Lock Hierarchy)
Mọi job phải khai báo toàn bộ khóa cần thiết trước khi chạy; Lock Manager sắp xếp và acquire theo đúng thứ tự:
1. `stack` (`R` hoặc `W`)
2. `runtime:<runtime_id>` (sắp xếp theo tên tăng dần, `R` hoặc `W`)
3. `site:<slug>` (sắp xếp theo tên tăng dần, `R` hoặc `W`)

- Không nâng cấp khóa (`R → W`) giữa chừng.
- `stack:W` (vd `stack.stop`, `stack.recreate`) chặn mọi job site/runtime.
- 2 job `site.create` khác slug cùng dùng `stack:R` + `runtime:R` (chỉ nâng đoạn apply pool nội bộ qua mutex của runtime adapter hoặc tuần tự hóa bước apply pool) + `site:<slug>:W` → cho phép 3+ site tạo đồng thời không xung đột.

---

## 3. Step & Undo Matrix cho các Operations cốt lõi

### 3.1 `site.create` (`SITE-03`, `WP-01`, `WP-02`)
Locks: `stack:R`, `site:<slug>:W` (bước apply pool/vhost dùng lock ngắn nội bộ theo runtime/nginx).

| # | Step | Resumable | Do (Idempotent) | Undo (Compensation) |
|---|---|---|---|---|
| 1 | `validate_and_allocate` | Yes | Validate slug/domain, kiểm tra stack healthy; transaction SQLite tạo `sites(lifecycle=provisioning)` + cấp phát `uid`, `db_name`, `db_user`, `redis_db`, `site_secrets`. | Xóa bản ghi `sites` + giải phóng `allocations`. |
| 2 | `create_filesystem` | Yes | Tạo `sites/<slug>/{public,logs,tmp,conf/{nginx,php}}`, áp POSIX ACL (`host:rwX`, `siteUID:rwX`, `nginx 101:rX`, `o::---`), ghi `custom.conf`/`custom.ini` rỗng nếu chưa có. | Container unlock (`-xdev ! -type l`) + `fsutil.SafeRemoveAll(sites/<slug>)`. |
| 3 | `provision_database` | Yes | Tạo DB `wp_<slug>` (`utf8mb4`), user `u_<slug>`, grant chỉ DB đó. | `DROP DATABASE IF EXISTS` + `DROP USER IF EXISTS` (chỉ khi thuộc registry). |
| 4 | `apply_fpm_pool` | Yes | Sync user vào container PHP → render staging pool → `php-fpm -t` → swap → `USR2` → probe `/__woodev_ping`. | Gỡ pool `<slug>.conf` → `php-fpm -t` → swap → `USR2`. |
| 5 | `apply_nginx_vhost` | Yes | Render vhost staging → `nginx -t` → swap → `nginx -s reload` → cập nhật dynamic network alias (giữ `--alias nginx`). | Gỡ vhost `<slug>.conf` → `nginx -t` → reload → gỡ domain khỏi network alias. |
| 6 | `install_wordpress` | Yes | Giải nén core từ `cache/wp/` (tải nếu chưa có), `wp config create` (`FS_CHMOD_DIR=0775`, `FS_CHMOD_FILE=0664`, `WP_ENVIRONMENT_TYPE=local`), cài `woodev-loopback.php` (nếu `.localhost`), `wp core install`, cài WooCommerce (nếu `kind=woo`), áp `WP_DEBUG*` — chạy dưới `User: "<uid>:<uid>"`. | Không cần riêng (dọn bởi Undo của bước 2 & 3). |
| 7 | `verify_health` | Yes | HTTP GET tới domain site (kiểm tra status 200/302) → cập nhật `lifecycle=ready` + ghi `site.yaml`. | Đặt `lifecycle=failed`. |

### 3.2 `site.disable` & `site.enable` (`SITE-07`)
- **`site.disable`** (`site:<slug>:W`): (1) Đổi vhost sang trang "site disabled" + reload Nginx (Undo: khôi phục vhost live) → (2) Gỡ FPM pool + reload `USR2` (Undo: áp lại pool) → (3) Cập nhật `enabled=0, lifecycle=disabled`.
- **`site.enable`** (`site:<slug>:W`): (1) Áp lại FPM pool + `USR2` + probe → (2) Áp lại vhost live + reload + alias → (3) HTTP probe → `enabled=1, lifecycle=ready`.

### 3.3 `site.delete` (`SITE-08`)
Locks: `stack:R`, `site:<slug>:W`. Không hỗ trợ Undo sau bước drop DB/xóa file (mọi bước đều idempotent để **Retry** được nếu lỗi giữa chừng).
1. `mark_deleting` (`lifecycle=deleting`)
2. `optional_export_db` (nếu `export_db=true`, stream gzip SQL vào `backups/`)
3. `remove_nginx_vhost_and_alias`
4. `remove_fpm_pool`
5. `drop_database_and_user` (xác minh thuộc registry)
6. `unlink_external_mount_symlinks` (chỉ xóa symlink, không đụng target)
7. `unlock_and_safe_remove_dir` (container helper `find /srv/sites/<slug> -xdev ! -type l` mở ACL mask → host `fsutil.SafeRemoveAll`)
8. `delete_registry_and_release_allocations`

### 3.4 `site.switch_php` (`RT-11`, v1.0)
Locks: `stack:R`, `runtime:<old>:W`, `runtime:<new>:W`, `site:<slug>:W`.
1. `apply_pool_on_new_runtime` (Undo: gỡ pool ở runtime mới)
2. `switch_nginx_upstream` (Undo: trả upstream về runtime cũ + reload)
3. `probe_http_on_new_runtime` (nếu fail → tự động chạy Undo bước 2 & 1, giữ nguyên runtime cũ 0 mất dữ liệu)
4. `remove_pool_on_old_runtime`
5. `update_site_runtime_in_db`

### 3.5 `stack.*` & `mounts.apply` (`STK-02`, `MNT-02`)
- `stack.start|stop|restart` (`stack:W`): render `compose.yaml` → `docker compose config` → `docker compose up -d --wait` (hoặc `stop`/`restart`) → verify healthchecks.
- `mounts.apply` (`stack:W`): validate paths → render `compose.yaml` (batch) → selective `up -d --wait` → tạo/gỡ symlinks trong site → health probe → rollback `compose.yaml` cũ nếu fail.

---

## 4. Backup Archive & Manifest Contract (`BKP-01`, v1.0)

- **Định dạng tệp:** `<backups_dir>/<slug>-<kind>-<YYYYMMDD-HHMMSS>.tar.gz` (ghi vào `.tmp` rồi atomic rename sau khi verify).
- **Cấu trúc bên trong archive:**
  - `manifest.json`
  - `db.sql.gz` (nếu `kind` = `db` | `full`)
  - `files/` (bản sao `sites/<slug>/public`, **loại trừ** mọi external mounts, chỉ lưu tham chiếu trong `manifest.json`).
- **Schema `manifest.json`:**
```json
{
  "schema_version": 1,
  "woodev_version": "1.0.0",
  "backup_id": "bkp_...",
  "created_at": "2026-12-05T10:00:00Z",
  "site": { "slug": "my-shop", "domain": "my-shop.localhost", "kind": "woo", "php_version": "8.3", "wp_version": "6.7" },
  "backup_kind": "full",
  "checksums": { "db.sql.gz": "sha256:...", "files": "sha256:..." },
  "excluded_external_mounts": [
    { "host_path": "/home/accnet/src/my-plugin", "target_rel": "wp-content/plugins/my-plugin", "mode": "rw" }
  ]
}
```

# Evidence — SPK-04 (Redis/Valkey Per-Site Isolation — ADR-010, R14)

- **Task:** SPK-04 · Redis isolation (ADR-010)
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 AlmaLinux 9.8, Docker 29.9.1, Compose v5.6.0, image `valkey/valkey:8-alpine` (`valkey 8.1.12`, wire-compatible `redis 7.2.4`), project `woodev-test-gemini-spk04`.

## Lệnh đã chạy

```bash
./spikes/SPK-04/run.sh
```

## Kết quả kiểm thử

| Kịch bản | Kết quả | Output thực tế |
|---|---|---|
| Chọn image (R14) | **Chốt `valkey/valkey:8-alpine`** | BSD-3-Clause (loại bỏ hoàn toàn rủi ro bản quyền RSALv2/SSPLv1/AGPL), image chỉ 16.85 MB, RAM thực tế **5.22 MiB**, `databases 256`. |
| User `default` bị tắt | **PASS** | Anonymous `PING` → `NOAUTH Authentication required.` |
| Đọc/ghi độc lập `site_1` (DB 1, `~site1:*`) & `site_2` (DB 2, `~site2:*`) | **PASS** | `SET`/`GET` hoạt động độc lập. |
| Đọc chéo key prefix (dù `site_1` thử `SELECT 2`) | **PASS** | `NOPERM No permissions to access a key`. |
| Chặn lệnh nguy hiểm với user site | **PASS** | `FLUSHALL`, `CONFIG GET`, `SHUTDOWN`, `DEBUG` đều bị từ chối (`NOPERM` / `ERR`). |
| `site_1` chạy `FLUSHDB` trên DB 1 (WP Admin Flush Cache) | **PASS** | DB 1 rỗng (`''`); DB 2 (`site_2`) giữ nguyên `'http://site2.localhost:8080'`. |
| Thêm user `site_3` động bằng `ACL LOAD` không restart container | **PASS** | `ACL LOAD` trả `OK`, Container ID không đổi, `site_3` dùng được ngay, dữ liệu `site_2` còn nguyên. |

## Điều chỉnh quan trọng cho ADR-010

- **Sửa rule ACL so với nháp ban đầu:** Không thể chặn `-select` vì `phpredis` và plugin WordPress `redis-cache` gửi lệnh `SELECT <WP_REDIS_DATABASE>` ngay sau khi `AUTH`.
- **Rule ACL chốt:**
  ```text
  user default off
  user woodev_admin on ><admin_pass> ~* &* +@all
  user site_<id> on ><site_pass> ~<slug>:* +@all -@dangerous +flushdb +info +client|setname -flushall
  ```
- **Cấu hình WordPress Redis Object Cache (`wp-config.php`):**
  ```php
  define('WP_REDIS_HOST', 'redis'); // service name (chạy Valkey)
  define('WP_REDIS_PORT', 6379);
  define('WP_REDIS_DATABASE', <db_index>);
  define('WP_REDIS_PREFIX', '<slug>:');
  define('WP_REDIS_PASSWORD', ['site_<id>', '<site_pass>']);
  ```
  (Cơ chế mảng `['username', 'password']` được `phpredis` và plugin `rhubarbgroup/redis-cache` hỗ trợ chuẩn cho Redis/Valkey ACL).

## Chưa kiểm chứng

- Chưa cài plugin `redis-cache` trên bản WordPress sống để test nút Flush từ WP Admin (sẽ kiểm chứng tự động ở **RDS-02** và **RDS-03**).

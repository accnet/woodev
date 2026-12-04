# Evidence — SPK-03 (Xdebug Per-Pool vs `-debug` Profile — ADR-011)

- **Task:** SPK-03 · Xdebug per-pool vs debug profile (ADR-011)
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 AlmaLinux 9.8, Docker 29.9.1, image `woodev-test-gemini/php:8.3-spk08` (`PHP 8.3.37`), `mariadb:11.4`, `nginx:1.27-alpine`, WordPress latest thật, project `woodev-test-gemini-spk03`.

## Lệnh đã chạy

```bash
./spikes/SPK-03/run.sh
```

## Kết quả kiểm thử

### 1. Khả năng bật `xdebug.mode` per-pool

| Cấu hình container/pool | `extension_loaded('xdebug')` | `ini_get('xdebug.mode')` | `xdebug_info('mode')` thực tế |
|---|---|---|---|
| `php_plain` (không nạp `xdebug.so`) | `false` | `false` | `[]` |
| `php_xoff` (`ini: xdebug.mode=off` + pool `php_admin_value[xdebug.mode]=debug` + `env[XDEBUG_MODE]=debug`) | `true` | `"debug"` | **`[]` (KHÔNG BẬT ĐƯỢC)** |
| `php_xdbg` (`ini: xdebug.mode=debug,develop`, `start_with_request=trigger`) | `true` | `"debug,develop"` | `["debug","develop"]` |

**Kết luận kỹ thuật:** Xdebug 3 đọc `xdebug.mode` một lần duy nhất ở pha `MINIT` khi PHP-FPM master khởi động. Ghi đè bằng `php_admin_value` hay `env[XDEBUG_MODE]` theo từng pool **không có tác dụng** (`xdebug_info('mode')` vẫn rỗng). Do đó không thể bật Xdebug chọn lọc theo pool trong cùng 1 container FPM.

### 2. Benchmark trang chủ WordPress thật (120 requests, concurrency=4, sau 10 warmup)

| Cấu hình | Throughput | Avg latency | P95 latency | Ghi chú |
|---|---|---|---|---|
| 1. Không nạp Xdebug (`pm.max_children=5` mặc định) | **68.7 req/s** | 57.6 ms | 77.1 ms | Baseline runtime chuẩn |
| 2. Nạp Xdebug + `mode=off` (`pm.max_children=8`) | **94.6 req/s** | 41.8 ms | 45.2 ms | Khi `mode=off` overhead rất thấp, nhưng không bật được theo pool |
| 3. Nạp Xdebug + `mode=debug,develop` (`start_with_request=trigger`, `pm.max_children=5`) | **30.1 req/s** | 131.8 ms | 195.1 ms | **Giảm -56.2%** (chậm hơn ~2.3× so với baseline cùng `max_children=5`, dù không có request nào kích hoạt session debug) |

## Quyết định ADR-011

- **Trạng thái:** **Accepted** — Giữ container runtime mặc định **không nạp Xdebug** (`xdebug.ini.disabled`) để đạt hiệu năng tối đa; chạy container profile `-debug` riêng (từ cùng image PHP, bật `99-xdebug.ini` với `xdebug.mode=debug,develop`). Bật debug cho site = di chuyển FPM pool sang container `-debug` + đổi upstream Nginx.

## Chưa kiểm chứng

- Kết nối DBGp thực tế từ IDE tới cổng 9003 (`client_host` WSL2) sẽ được kiểm chứng trong integration test của **XDB-01** (P8).

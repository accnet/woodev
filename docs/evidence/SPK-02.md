# Evidence — SPK-02 (Multi-pool PHP-FPM trong 1 container — ADR-005)

- **Task:** SPK-02 · Multi-pool PHP-FPM trong một container (ADR-005)
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 AlmaLinux 9.8, Docker 29.9.1, Compose v5.6.0, `php:8.3-fpm` + `nginx:1.27-alpine`, project `woodev-test-gemini-spk02`.

## Lệnh đã chạy

```bash
./spikes/SPK-02/run.sh
```

## Kết quả đo được

| Kịch bản | Kết quả | Bằng chứng / Số liệu |
|---|---|---|
| Unix socket vs TCP với Nginx container | **PASS (chọn Unix socket)** | `listen = /run/woodev-fpm/<slug>.sock`, `listen.owner = 101`, `listen.group = 101`, `listen.mode = 0660` (`srw-rw---- 1 101 101`) trong volume dùng chung `fpm_sockets` — không cần cấp phát port TCP theo site, không cần `0666`. |
| Pool `user` numeric vs tên | **PASS cả hai** | `user = site1` (tạo runtime) chạy `uid=20001`; `user = 20002` (numeric trực tiếp không cần `/etc/passwd`) chạy `uid=20002` và pass `php-fpm -t`. |
| `open_basedir` & OPcache `validate_permission=1` | **PASS** | `site1` seed `/tmp/site1_only.php` (`0600`) vào OPcache (`cached=yes`); `site2` include file đó bị `DENIED`; `site1` đọc `/srv/sites/site2/public/secret.php` bị `BLOCKED`. |
| Config lỗi cú pháp (`php-fpm -t` trên staging) | **PASS** | `php-fpm -t -y /etc/woodev-fpm/staging-fpm.conf` fail trước khi swap; live config nguyên vẹn; `site1` trả `pong` không downtime. |
| Config đúng cú pháp nhưng probe fail → rollback | **PASS** | Swap → `USR2` → probe nhận `broken_pong ≠ pong` → tự khôi phục `backup/` → `live/` → `USR2` → `site1` trở lại `pong`. |
| Graceful reload (`USR2`) khi đang có request chạy | **PASS** | Request `slow.php` (2 giây) chạy trước khi gửi `USR2` hoàn tất nguyên vẹn (`SLOW_COMPLETED_OK`), 0 request bị rớt. Phát hiện thực tế: `php:8.3-fpm` không có binary `kill` độc lập trong `$PATH`, phải gửi tín hiệu `USR2` qua Docker Engine API `ContainerKill(ctx, id, "USR2")` (sạch hơn exec). |
| Bộ nhớ `pm=ondemand` idle với 10 pool | **PASS** | Active (2 worker đang nóng): **11.75 MiB** (`docker stats`). Sau `idle_timeout` với **10 pool ondemand**: **10.45 MiB** (`docker stats`), chỉ còn đúng **1 tiến trình** `php-fpm` master (PID 1, `VmRSS: 27,404 kB`), 0 worker chạy không tải. |
| Lưu ý ACL cho Nginx đọc file tĩnh | **Phát hiện quan trọng** | `nginx:1.27-alpine` worker chạy dưới UID `101`; khi thư mục site đặt `o::---` theo ADR-004, `FS-01` cần bổ sung thêm `u:101:rX` (và `d:u:101:rX`) vào ACL để Nginx phục vụ file tĩnh mà vẫn cách ly hoàn toàn giữa các site UID 20000+. |

## Quyết định ADR-005

- **Trạng thái:** **Accepted** (chốt Unix socket `0660` owner `101:101` trong volume `fpm_sockets`, `pm=ondemand`, pipeline `staging → php-fpm -t → backup+swap → Docker kill USR2 → /__woodev_ping probe → rollback`, OPcache `validate_permission=1`).

## Chưa kiểm chứng

- Chưa đo với WordPress đầy đủ + 10 site đồng thời tải trang (được đo ở **SPK-11**).

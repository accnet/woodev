# Evidence — SPK-08 (Local PHP Image Build & Engine API Stream — ADR-015)

- **Task:** SPK-08 · Build PHP images local (ADR-015)
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 AlmaLinux 9.8, Docker Engine 29.9.1, Go 1.27.4, base `php:8.3-fpm` (`PHP 8.3.37`).

## Lệnh đã chạy

```bash
./spikes/SPK-08/run.sh
```

Build gửi trực tiếp tar context tới Docker Engine API `/build` qua `/var/run/docker.sock` (`build_stream.go`) và stream từng JSON event.

## Kết quả đo được

| Hạng mục | Số liệu thực tế |
|---|---|
| Cold build (tải `mlocati/php-extension-installer:2`, `composer:2`, `wp-cli.phar`, cài 12 extensions) | **3m 43.083s** (4,147 stream events) |
| Warm build (layer cache hit) | **127 ms** (46 stream events) |
| Kích thước image cuối (`woodev-test-gemini/php:8.3-spk08`) | **1.09 GB** |
| Base image chốt | **Debian (`php:<ver>-fpm`)** (chọn thay vì Alpine vì glibc `iconv('UTF-8','ASCII//TRANSLIT','Cà phê Việt Nam')` → `Ca phe Viet Nam` hoạt động chuẩn; Alpine musl lỗi `iconv//TRANSLIT` và thiếu nhiều delegate của `imagick`; Debian tích hợp sẵn `update-ca-certificates`, `acl`, `mariadb-client`) |
| Bộ extensions chốt (loaded mặc định) | `bcmath`, `exif`, `gd`, `imagick`, `intl`, `mysqli`, `Zend OPcache`, `pdo_mysql`, `redis`, `soap`, `zip` (kèm core `curl`, `mbstring`, `openssl`, `sodium`, `iconv`, `posix`, `pdo_sqlite`) |
| Xdebug trong image chung | `xdebug.so` đã biên dịch sẵn (`/usr/local/lib/php/extensions/.../xdebug.so`) nhưng file `.ini` đổi thành `xdebug.ini.disabled` — mặc định **không nạp** ở runtime thường (`DISABLED_PASS`), chỉ bật ở profile `-debug` |
| Công cụ kèm theo | `WP-CLI 3.0.1`, `Composer 2.11.3`, `msmtp 1.8.28`, `setfacl 2.3.2`, `mariadb-client` |

## Quyết định ADR-015

- **Trạng thái:** **Accepted** — Dùng Dockerfile embed dựa trên `php:<ver>-fpm` (Debian) + `mlocati/php-extension-installer:2`, tag `woodev/php:<ver>-<hash>`, stream tiến độ build qua Engine API vào Job Engine + SSE.

## Chưa kiểm chứng

- Chưa build thử phiên bản PHP thứ hai (`php:8.1-fpm` / `php:8.4-fpm`) — sẽ kiểm chứng trong `RT-10` (P5).

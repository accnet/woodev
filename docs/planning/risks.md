# Risk Register

Xác suất/Ảnh hưởng: L/M/H. Cập nhật sau mỗi spike và mỗi phase.

| ID | Rủi ro | XS | AH | Mitigation | Task kiểm chứng | Trạng thái |
|---|---|---|---|---|---|---|
| R1 | Permission conflict giữa UID site (PHP) và UID host (IDE/git); ACL bị tool (`unzip`/`cp -a`/`rsync`/`chmod 644`/`mkdir 0755`) làm hẹp mask; host không `setfacl` được file của UID site | H | H | Đã xác nhận trong SPK-01: ADR-004 Accepted + `FS_CHMOD_DIR=0775`/`FS_CHMOD_FILE=0664`, `fix-permissions` chạy 2 phía (host + container gói `acl`, `-P`), `site.delete` mở mask bằng container helper trước `SafeRemoveAll`; chặn `/mnt/*` (`9p`) | SPK-01 (Done), FS-01 | Mitigated (design) |
| R2 | Pool/ini lỗi làm sập FPM master → mọi site trên runtime down; OPcache dùng chung | M | H | Đã xác nhận trong SPK-02: `php-fpm -t` trên staging chặn pool lỗi trước swap, reload `USR2` qua Engine API giữ nguyên request in-flight, probe fail tự rollback, OPcache `validate_permission=1` ngăn đọc chéo | SPK-02 (Done), RT-03 | Mitigated (design) |
| R3 | WSL2: localhost forwarding khác nhau giữa NAT/mirrored; `.test` cần sửa hosts Windows; `*.localhost` resolve `::1` trước trên AlmaLinux | M | M | SPK-05 xong: `.localhost` mặc định + dual-stack publish `127.0.0.1` & `[::1]`, hosts helper PowerShell cho `.test`, dynamic network alias nginx (giữ `--alias nginx`), nginx listen cùng port publish; chờ user xác nhận browser Windows (Needs human) | SPK-05 (Done), DNS-01 | Mitigated (design) |
| R4 | Port 80/443/3306 bị chiếm (**đã xảy ra** trên máy dev: nginx + MariaDB host) | H | M | Preflight + đề xuất port trống; không publish DB mặc định; đổi port = migration | ONB-02, HRD-04 | Confirmed |
| R5 | Thêm bind mount buộc recreate container dùng chung → gián đoạn mọi site trên runtime | H | M | Đã đo ở SPK-07: workspace mount một lần (0 recreate khi thêm/xóa site); mount ngoài selective recreate ~1.6s (nginx HTTP downtime ~405 ms), gom batch + impact analysis | SPK-07 (Done), MNT-02 | Mitigated (design) |
| R6 | Build PHP image lâu/thất bại (mạng, mirror) làm onboarding chậm | M | M | SPK-08 đo được cold build 3m43s, warm build 127ms qua Engine API stream; dùng `mlocati/php-extension-installer:2`, progress SSE, cache layer, retry, cho phép dùng image đã có | SPK-08 (Done), RT-01 | Mitigated (design) |
| R7 | Mất dữ liệu: xóa site xóa nhầm repo ngoài/symlink; restore ghi đè | L | H | `SafeRemoveAll` (no-follow, cùng `st_dev`, trong root), safety backup trước restore, xác nhận gõ tên | FND-03, SITE-08, BKP-03 | Open |
| R8 | Panel có quyền Docker (≈ root) bị tấn công qua DNS rebinding/CSRF/WS từ trang web độc hại | M | H | ADR-013: 127.0.0.1, Host allowlist, Origin, CSRF, session token | FND-09 | Open |
| R9 | Daemon chết giữa lifecycle op để lại trạng thái nửa vời | M | H | Job steps idempotent + Undo, recovery khi khởi động | FND-06/07, SITE-03 | Open |
| R10 | Khác biệt version Docker/Compose (máy dev: Engine 29.9, Compose v5.6) làm thay đổi hành vi CLI | M | M | Parse `--format json`, min version check, integration test trên version thật + 1 version cũ | FND-08, STK-02 | Open |
| R11 | Distro khác nhau (AlmaLinux vs Ubuntu), SELinux enforcing trên RHEL native chặn bind mount | M | M | Detect distro/SELinux; thêm `:z` khi cần; không dùng lệnh package manager | FND-13, ONB-01 | Open |
| R12 | Scope creep (17 kịch bản + 13 feature) làm MVP trễ | H | M | MVP cắt rõ trong plan §5; feature ngoài MVP vào phase sau | — | Open |
| R13 | Thao tác cần quyền admin (Windows hosts, trust CA) gây ma sát | H | L | Sinh lệnh/script, không tự leo quyền; `.localhost` zero-config | DNS-01, TLS-03 | Open |
| R14 | License Redis (bản mới AGPL/tri-license) — cân nhắc Valkey | L | L | Đã chốt dùng `valkey/valkey:8-alpine` (BSD-3-Clause) trong SPK-04 | SPK-04 (Done) | Closed |
| R15 | Tải WordPress/WooCommerce cần Internet | M | L | Cache zip theo version; báo lỗi rõ khi offline | WP-01 | Open |
| R16 | Tiền đề "tiết kiệm tài nguyên" không đúng như kỳ vọng | L | M | Benchmark sớm, công bố số liệu | SPK-11, HRD-07 | Open |
| R17 | SSE/WS qua proxy Windows↔WSL bị buffer/ngắt | L | M | Heartbeat SSE, reconnect tự động, test từ browser Windows | FND-11, SPK-05 | Open |
| R18 | Xdebug load trong FPM dùng chung làm chậm mọi site | M | M | Đã chứng minh trong SPK-03 (-56.2% req/s WP homepage & không đổi được per-pool) → ADR-011 Accepted dùng profile `-debug` riêng | SPK-03 (Done), XDB-01 | Mitigated (design) |
| R19 | `.localhost` mặc định: `libcurl 8.14.1` trong PHP container **đã xác nhận** ép `*.localhost` về 127.0.0.1 (0ms connection refused) → WP loopback/WP-Cron/Site Health thất bại nếu không fix | H | M | Đã chứng minh trong SPK-05: chọn mu-plugin `woodev-loopback.php` (`CURLOPT_CONNECT_TO` → `nginx:<port>`, giữ `--alias nginx`); cho phép đổi site sang `.test` | SPK-05 (Done), DNS-01 | Mitigated (design) |

# WooDev — Product Requirements (FR & NFR)

> Nguồn yêu cầu gốc: [/plan.md](../../plan.md) · Master plan: [plan.md](../planning/plan.md) · ADR: [decisions.md](../architecture/decisions.md)
> Cập nhật lần cuối: 2026-12-05

Tài liệu này chuẩn hóa toàn bộ Functional Requirements (`FR-*`) và Non-Functional Requirements (`NFR-*`) với mã định danh duy nhất để đối chiếu từ Thiết kế (`docs/design/`), Contracts (`docs/contracts/`), Tasks (`docs/planning/tasks.md`), và Acceptance Tests (`docs/testing/acceptance-tests.md`).

**Ký hiệu phiên bản mục tiêu:** `MVP` (v0.1) · `v1.0` · `v1.x` (P10+)

---

## 1. Functional Requirements (FR)

### F01 — Application Bootstrap & Onboarding

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-01.1 | MVP | Phát hiện OS, Linux distro, WSL2 (version & networking mode), systemd, SELinux mode, Docker Engine, Docker Compose version và quyền truy cập Docker socket. | FND-13, ONB-01 |
| FR-01.2 | MVP | Chạy bộ Preflight checks có ID, mức độ (`blocker` / `warn` / `info`) và hướng dẫn khắc phục cụ thể; chặn khởi tạo khi có `blocker`. | ONB-01 |
| FR-01.3 | MVP | Kiểm tra xung đột port trước khi khởi tạo (HTTP mặc định `8080`, HTTPS mặc định `8443`, panel `7070`, Mailpit, Adminer) và tự đề xuất port trống kế tiếp khi port bị chiếm (ví dụ nginx host chiếm 80, MariaDB host chiếm 3306); xác minh lại ngay trước khi `up`. | ONB-02 |
| FR-01.4 | MVP | Khởi tạo cấu trúc workspace (`~/WooDev/{sites,backups,state,generated,cache}`) idempotent, kiểm tra FS hỗ trợ POSIX ACL và từ chối đường dẫn trên `/mnt/*` (drvfs) với giải thích rõ ràng. | ONB-03 |
| FR-01.5 | MVP | Cung cấp First-run setup wizard (Web UI) và `woodev init` (CLI interactive & non-interactive) để cấu hình workspace, ports, domain suffix (`.localhost` mặc định, `.test` tùy chọn), PHP mặc định và chạy job khởi tạo Shared LEMP Stack. | ONB-04, ONB-05 |
| FR-01.6 | MVP | Tự động kiểm tra sức khỏe hệ thống (`woodev doctor`) và khôi phục trạng thái (recovery job dang dở, đối chiếu artifact hash, khởi động stack theo cấu hình auto-start) khi daemon hoặc máy tính khởi động lại; hỗ trợ systemd user unit (`woodev.service`). | ONB-01, ONB-06, FND-07 |

### F02 — Website Management

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-02.1 | MVP | Hiển thị danh sách website dạng bảng (`Websites` là trang mặc định) kèm tìm kiếm theo tên/domain, lọc theo trạng thái/PHP runtime và sắp xếp theo cột. | SITE-05 |
| FR-02.2 | MVP | Tạo website WordPress và WordPress + WooCommerce (chọn WP version, PHP runtime, domain, admin user/email, `WP_DEBUG`), có chế độ form cơ bản và mở rộng Advanced. | SITE-01, SITE-03, SITE-04, WP-01, WP-02 |
| FR-02.3 | MVP | Bật / tắt website (`Enable` / `Disable`): khi tắt, gỡ PHP-FPM pool để giải phóng tài nguyên và đổi vhost sang trang thông báo "site disabled" mà không làm mất dữ liệu. | SITE-07 |
| FR-02.4 | MVP | Xóa website an toàn: yêu cầu xác nhận bằng cách gõ lại slug website, cung cấp tùy chọn export DB trước khi xóa, xóa sạch DB/user/pool/vhost/thư mục site trong workspace nhưng tuyệt đối không động tới repository bên ngoài workspace. | SITE-08 |
| FR-02.5 | MVP | Truy cập nhanh từ danh sách và chi tiết website: Open website, Open WP Admin, Open source directory (host file manager / `explorer.exe` qua `\\wsl.localhost\`), Open in IDE (mặc định `code`, cấu hình được). | SITE-05, SITE-06, SITE-09 |
| FR-02.6 | MVP | Hiển thị trạng thái website tách biệt rõ ràng giữa **Site Status** (lifecycle/pool/HTTP probe) và **Shared Service Status** (ví dụ báo `degraded: database service stopped` khi MariaDB dừng thay vì báo lỗi giả của site). | SITE-02, SITE-10 |
| FR-02.7 | v1.0 | Hỗ trợ chỉnh sửa thông tin website (tên hiển thị, domain kèm backup + search-replace, `WP_ENVIRONMENT_TYPE`), nhân bản website (`Clone`), và tạo môi trường PHP trống (`Blank`). | SITE-20, SITE-21, SITE-22 |
| FR-02.8 | v1.x | Hỗ trợ import website WordPress hiện có từ thư mục + file SQL hoặc gói backup phổ biến. | EPIC-A |

### F03 — Shared LEMP Management

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-03.1 | MVP | Sinh file `generated/compose/compose.yaml` mang tính quyết định (deterministic) kèm header cảnh báo và hash từ desired state trong SQLite; kiểm tra hợp lệ bằng `docker compose config`. | STK-01 |
| FR-03.2 | MVP | Khởi động / dừng / khởi động lại toàn bộ stack hoặc từng service riêng lẻ dưới keyed lock; đảm bảo idempotent và không làm mất dữ liệu volume khi stop/recreate. | STK-02 |
| FR-03.3 | MVP | Theo dõi Docker events và healthcheck theo thời gian thực để cập nhật observed state (`desired`, `observed`, `health`, `since`, `lastError`) lên UI trong ≤3 giây; tự kết nối lại khi Docker daemon restart. | STK-03 |
| FR-03.4 | MVP | Mọi container, network, volume do WooDev tạo đều gắn nhãn `dev.woodev.managed=true` và project riêng; tuyệt đối không liệt kê, thay đổi hoặc xóa tài nguyên Docker không thuộc WooDev (như `saas-*`, `fulfillment-core-*`). | FND-08, STK-01 |
| FR-03.5 | MVP | Hiển thị Impact Analysis (danh sách website bị gián đoạn) và yêu cầu xác nhận trước khi restart hoặc thay đổi shared service. | STK-04 |
| FR-03.6 | v1.0 | Phát hiện configuration drift giữa desired state và artifact/container thực tế kèm nút Repair; phát hiện crash loop và cung cấp hướng dẫn/action khôi phục; giám sát CPU/RAM từng service. | HRD-01, HRD-02, HRD-03 |
| FR-03.7 | v1.x | Cấu hình resource limits cho service và giao diện quản lý images/networks/volumes thuộc WooDev. | EPIC-D, EPIC-E |

### F04 — PHP Runtime Management

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-04.1 | MVP | Build local PHP runtime image mặc định từ Dockerfile embed (có đủ extension WP/Woo, WP-CLI, Composer, msmtp), stream tiến độ build, gắn tag theo hash và chỉ rebuild khi hash đổi. | RT-01 |
| FR-04.2 | MVP | Mỗi website chạy trên một PHP-FPM pool riêng (`pm=ondemand`) với Linux user & UID/GID riêng (cấp phát từ dải 20000–29999 trong container), tách biệt `open_basedir`, `upload_tmp_dir`, `sys_temp_dir` và log riêng. | RT-02, SITE-01 |
| FR-04.3 | MVP | Áp dụng cấu hình pool theo pipeline an toàn: render staging → sync user → `php-fpm -t` → atomic swap → graceful reload (`USR2`) → health probe → tự động rollback nếu lỗi để không làm sập các website khác cùng runtime. | RT-03 |
| FR-04.4 | v1.0 | Cài đặt/gỡ nhiều phiên bản PHP (chỉ gỡ khi không còn website sử dụng), chọn phiên bản mặc định, và chuyển đổi PHP version cho từng website mà không làm mất dữ liệu (kèm rollback nếu probe fail). | RT-10, RT-11 |
| FR-04.5 | v1.0 | Phân biệt rõ cấu hình cấp **Runtime** (extensions, OPcache, pm defaults — kèm impact analysis các site bị ảnh hưởng) và cấu hình cấp **Website/Pool** (`memory_limit`, upload limit, `max_execution_time`, `pm`, `max_children`, slowlog). | RT-12, RT-13, RT-14 |
| FR-04.6 | v1.0 | Hỗ trợ bật/tắt Xdebug per-site thông qua runtime profile `-debug` (hoặc cơ chế theo kết quả SPK-03) mà không gây giảm hiệu năng cho các website không bật debug. | XDB-01 |
| FR-04.7 | v1.x | Hỗ trợ tạo và quản lý custom runtime profiles. | EPIC-I |

### F05 — Nginx & Domain Management

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-05.1 | MVP | Sinh Nginx virtual host riêng cho từng website (WP `try_files` rewrite, upstream đúng PHP runtime, `client_max_body_size`, access/error logs riêng, chặn `.git`/`wp-config.php`/hidden files, include `conf/nginx/custom.conf` của user không bị ghi đè). | WEB-01 |
| FR-05.2 | MVP | Áp dụng cấu hình Nginx qua pipeline: staging → `nginx -t` → atomic swap thư mục → `nginx -s reload` → HTTP probe → tự động rollback nếu lỗi (kể cả khi lỗi nằm trong `custom.conf` của người dùng). | WEB-02 |
| FR-05.3 | MVP | Hỗ trợ hậu tố tên miền mặc định `.localhost` (zero-config trên trình duyệt, kèm cơ chế đảm bảo WP loopback/WP-Cron/Site Health hoạt động theo SPK-05) và tùy chọn `.test` kèm hosts helper sinh block có marker `# woodev begin/end` cho Linux/Windows (không tự leo quyền). | DNS-01, SITE-01 |
| FR-05.4 | MVP | Nginx container lắng nghe cùng số port với port publish trên host (mặc định `8080`/`8443`, bind `127.0.0.1`) và có network alias cho các domain site để request nội bộ khớp URL. | STK-01, DNS-01 |
| FR-05.5 | v1.0 | Tích hợp Local CA viết bằng Go (`crypto/x509`), cấp phát & gia hạn chứng chỉ per-site, bật/tắt HTTPS cho từng website (kèm cập nhật URL), và cung cấp công cụ/hướng dẫn trust CA cho Linux/Windows/Firefox. | TLS-01, TLS-02, TLS-03 |
| FR-05.6 | v1.0 | Hỗ trợ tùy chọn mở truy cập LAN (`0.0.0.0`) có cảnh báo rõ ràng (Web Panel vẫn chỉ bind `127.0.0.1`); hỗ trợ đổi HTTP/HTTPS port sau khi đã có site bằng migration job (backup + `wp search-replace`). | NET-01, HRD-04 |

### F06 — Database Management

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-06.1 | MVP | Cung cấp 1 MariaDB container dùng chung (volume persistent), tự động tạo database (`wp_<slug>`), user riêng (`u_<slug>`) và mật khẩu ngẫu nhiên an toàn (32 ký tự `crypto/rand`) chỉ có quyền trên DB của website đó; không publish port MariaDB ra host mặc định. | STK-01, DB-01 |
| FR-06.2 | MVP | Hiển thị thông tin kết nối database (host nội bộ, port, tên DB, user, nút hiện/sao chép mật khẩu) trong tab Overview/Database của website. | SITE-06 |
| FR-06.3 | v1.0 | Hỗ trợ Export SQL (stream gzip trực tiếp không copy file vào container, có progress & cancel) và Import SQL (tự động backup trước khi import, phục hồi nguyên trạng và báo dòng lỗi nếu file dump hỏng, tùy chọn search-replace domain). | DB-10, DB-11, DB-14 |
| FR-06.4 | v1.0 | Hỗ trợ Reset database (backup trước + xác nhận gõ tên), hiển thị dung lượng DB, bật/tắt publish MariaDB trên `127.0.0.1:<port>` (có impact analysis), và tích hợp Adminer chạy on-demand (bind `127.0.0.1`, tự dừng khi idle, không truyền mật khẩu qua URL). | DB-12, DB-13, DB-14 |
| FR-06.5 | v1.x | Quản lý phiên bản và cấu hình MariaDB (kèm backup bắt buộc khi nâng cấp major). | EPIC-F |

### F07 — Source Code & Mount Management

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-07.1 | MVP | Bind mount toàn bộ thư mục `workspace/sites` một lần vào `/srv/sites` trên Nginx và các PHP-FPM container để việc thêm/xóa website không yêu cầu recreate container. | STK-01, FS-01 |
| FR-07.2 | MVP | Áp dụng mô hình quyền truy cập theo ADR-004 (UID site trong container + POSIX default ACL cho host UID & site UID) để IDE/git/AI agent trên host và PHP trong container cùng đọc/ghi mà không dùng `chmod 777` và không cần `sudo`; cung cấp lệnh `fix-permissions` idempotent. | FS-01 |
| FR-07.3 | v1.0 | Hỗ trợ mount repository plugin/theme/custom bên ngoài workspace vào một hoặc nhiều website (chế độ `ro` hoặc `rw`), kiểm tra xung đột đường dẫn và cấm các đường dẫn nguy hiểm (`/`, `$HOME`, `/mnt/c`, docroot site khác). | MNT-01, MNT-03 |
| FR-07.4 | v1.0 | Xử lý trung thực giới hạn Docker bind mount: hiển thị impact analysis và thực hiện recreate container theo batch khi thêm/sửa mount ngoài; gỡ mount chỉ xóa symlink trong site; phát hiện và báo lỗi rõ ràng khi thư mục nguồn trên host bị mất. | MNT-02 |
| FR-07.5 | v1.x | Hỗ trợ quản lý Git repositories và Git worktrees cho external mounts. | EPIC-G |

### F08 — WordPress Developer Tools

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-08.1 | MVP | Cài đặt WordPress bằng WP-CLI (chạy dưới UID của site), cache core zip theo phiên bản trong `cache/wp/` để tăng tốc và hỗ trợ offline khi đã có cache; cho phép chọn phiên bản WP và tùy chọn cài + kích hoạt WooCommerce (bỏ qua onboarding wizard). | WP-01, WP-02 |
| FR-08.2 | MVP | Quản lý các hằng số `WP_DEBUG`, `WP_DEBUG_LOG` (trỏ vào `sites/<slug>/logs/debug.log`), `WP_DEBUG_DISPLAY`, `WP_ENVIRONMENT_TYPE` thông qua `wp config set` (không sửa `wp-config.php` bằng regex). | WP-02 |
| FR-08.3 | MVP | Tích hợp Mailpit dùng chung, cấu hình `sendmail_path` (msmtp) trong PHP container gửi mail tới Mailpit, cung cấp liên kết mở Mailpit UI từ Services và Site Overview. | MAIL-01 |
| FR-08.4 | v1.0 | Cung cấp công cụ WordPress recovery có khả năng hoàn tác (tắt toàn bộ plugin, chuyển theme mặc định, reset mật khẩu admin), clear cache (object + transient + rewrite), hỗ trợ Composer trong terminal/CLI và snippet `launch.json` cho Xdebug. | WP-10, XDB-01 |
| FR-08.5 | v1.x | Hỗ trợ Node.js tooling container khi cần thiết cho build theme/plugin. | EPIC-H |

### F09 — Redis & Cache Management

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-09.1 | v1.0 | Cung cấp 1 shared Redis/Valkey service (chốt image sau SPK-04), cấp phát DB index và ACL user/password riêng cho từng website, nạp ACL động bằng `ACL LOAD` không cần restart container. | RDS-01 |
| FR-09.2 | v1.0 | Cho phép bật/tắt Object Cache cho từng website (tự cài/gỡ plugin Redis Object Cache + hằng số cấu hình), xem memory/key stats theo DB, và xóa cache của một website (`FLUSHDB`) đảm bảo tuyệt đối không làm mất cache của các website khác. | RDS-02, RDS-03 |

### F10 — Terminal, Logs & Activity

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-10.1 | MVP | Cung cấp log viewer thời gian thực (tail, follow/pause, search, filter level/text, highlight lỗi, tải xuống) dùng chung cho site logs (Nginx access/error, PHP pool error, WP `debug.log`) và Docker service logs; xử lý an toàn log rotation/truncate. | LOG-01, LOG-02 |
| FR-10.2 | MVP | Cung cấp interactive web terminal (`xterm.js` qua WebSocket ↔ `docker exec` TTY) theo từng website, bắt buộc chạy dưới UID của site với `WorkingDir=/srv/sites/<slug>/public`, hỗ trợ nhiều tab, nút mở nhanh WP-CLI, resize và tự động dọn tiến trình exec khi đóng tab. | TERM-01, TERM-02 |
| FR-10.3 | MVP | Cung cấp Activity history và Job detail (danh sách bước, phần trăm tiến độ realtime qua SSE, log đầu ra từng bước, thông tin lỗi) cùng hành động Cancel / Retry / Resume / Rollback khi hợp lệ; đặt trong Global Bottom Drawer (Terminal / Logs / Activity) không chặn thao tác trên trang chính. | FND-11, LOG-03 |

### F11 — Backup, Snapshot & Restore

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-11.1 | v1.0 | Định nghĩa gói backup kèm `manifest.json` (version, site metadata, WP/PHP version, loại backup, checksum từng thành phần, danh sách loại trừ); repository mount ngoài không được đóng gói vào backup mà chỉ ghi tham chiếu trong manifest. | BKP-01 |
| FR-11.2 | v1.0 | Tạo backup DB-only, files-only hoặc full (ghi tạm + atomic rename + verify checksum); áp dụng chính sách retention và chỉ cho phép xóa các file backup có manifest hợp lệ trong thư mục `backups/`. | BKP-02, BKP-04, BKP-05 |
| FR-11.3 | v1.0 | Restore backup vào site hiện có (bắt buộc tạo safety backup trước và yêu cầu xác nhận ghi đè) hoặc thành site mới (tự search-replace nếu khác domain + `fix-permissions`). | BKP-03, BKP-05 |
| FR-11.4 | v1.x | Hỗ trợ Snapshot nhanh và Export/Import toàn bộ environment (`site.yaml` + backup). | EPIC-B, EPIC-C |

### F12 — System Settings

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-12.1 | MVP | Quản lý các thiết lập hệ thống cốt lõi: HTTP/HTTPS/service ports, đường dẫn workspace & backup, domain suffix mặc định, PHP runtime mặc định, auto-start stack, giao diện Light/Dark/System, và nút sao chép thông tin chẩn đoán (diagnostics). | SET-01 |
| FR-12.2 | v1.0 | Cấu hình Default IDE, Default website configuration, xuất gói diagnostics bundle (zip log + env info đã lọc bỏ toàn bộ secrets). | SET-02 |
| FR-12.3 | v1.x | Cấu hình CPU/RAM budgets và chọn Docker context khác. | EPIC-D, EPIC-L |

### F13 — CLI & Extensibility

| ID | Phiên bản | Yêu cầu | Task liên quan |
|---|---|---|---|
| FR-13.1 | MVP | Kiến trúc single-daemon (`woodev serve` dùng `flock`) + CLI client gọi `/api/v1` qua Unix socket (`0600`) dùng chung application services với Web UI; CLI tự khởi động daemon khi cần (ngoại trừ `init`/`doctor`). | FND-12 |
| FR-13.2 | MVP | Hỗ trợ nhóm lệnh CLI MVP: `woodev version`, `woodev doctor`, `woodev init`, `woodev start`, `woodev stop`, `woodev status`, `woodev open`, `woodev site list|create|enable|disable|delete`, `woodev wp <slug> -- <args>`, `woodev logs <slug|service> [-f]` (hỗ trợ output bảng và `--json`). | FND-12, ONB-05, CLI-01 |
| FR-13.3 | v1.0 | Mở rộng lệnh CLI: `woodev php list|install|remove|set`, `woodev php <slug> -- <args>`, `woodev backup create|list|restore|verify`, `woodev stack`. | CLI-02, BKP-05 |
| FR-13.4 | v1.x | Chuẩn bị API contract sạch (`/api/v1`) cho MCP Server và automated test runner trong tương lai mà không overengineering ở V1. | EPIC-J, EPIC-K |

---

## 2. Non-Functional Requirements (NFR)

### NFR-01 — Kiến trúc & Đóng gói
- **NFR-01.1:** Phân phối dưới dạng **một binary Go duy nhất** (`woodev`) cho `linux/amd64` và `linux/arm64`, nhúng toàn bộ frontend assets (`go:embed`); không yêu cầu Node.js, PHP hay mkcert trên máy host để chạy sản phẩm.
- **NFR-01.2:** Modular monolith tuân thủ ranh giới package (`internal/web` và `internal/api` không import `internal/docker`), kiểm tra tự động bằng lint/import-graph test.
- **NFR-01.3:** SQLite (`modernc.org/sqlite`, WAL mode, file mode `0600`) là single source of truth; mọi file cấu hình (compose, vhost, FPM pool, ini) đều là generated artifacts có header và hash; tự động backup DB trước khi chạy schema migration.

### NFR-02 — Bảo mật & An toàn dữ liệu
- **NFR-02.1:** Web Panel mặc định chỉ bind `127.0.0.1:7070`, áp dụng bắt buộc Host allowlist (chống DNS rebinding), Origin/Referer validation cho mọi non-GET & WebSocket, CSRF protection (`SameSite=Strict`), session cookie `HttpOnly` và bootstrap token một lần qua `/auth?token=`.
- **NFR-02.2:** Tuyệt đối không dùng shell string interpolation với dữ liệu người dùng (`exec.Command(name, args...)`, Docker exec với `[]string`).
- **NFR-02.3:** Tuyệt đối không cung cấp host shell qua Web Panel; không mount `/var/run/docker.sock` vào bất kỳ container website nào; không expose PHP-FPM, MariaDB, Redis mặc định.
- **NFR-02.4:** Tuyệt đối không dùng `chmod 777`; không tự ý chạy `sudo` hay leo thang đặc quyền Windows/Linux; không chạy `docker system/volume/image prune`.
- **NFR-02.5:** Mọi thao tác xóa phải đi qua `fsutil.SafeRemoveAll` (xác minh đường dẫn sau resolve nằm trong root cho phép, không follow symlink, không vượt qua mount boundary `st_dev`); mọi thao tác phá hủy trên UI đều bắt buộc xác nhận tường minh (gõ slug với hành động nguy hiểm cao).
- **NFR-02.6:** Tài liệu và UI ghi rõ Shared LEMP là môi trường local development tin cậy, **không phải** multi-tenant security sandbox.

### NFR-03 — Độ tin cậy & Khả năng phục hồi
- **NFR-03.1:** Mọi thao tác thay đổi trạng thái đi qua Job Engine với step idempotent, compensation (`Undo` theo thứ tự ngược khi lỗi), và keyed locking theo thứ tự cố định `stack → runtime:<id> → site:<id>` (không deadlock).
- **NFR-03.2:** Khi panel bị tắt đột ngột giữa job hoặc máy tính khởi động lại, daemon phải phát hiện job `interrupted` và tự resume (nếu an toàn) hoặc rollback sạch sẽ, không để lại DB/pool/vhost/thư mục mồ côi.
- **NFR-03.3:** Mọi thay đổi cấu hình Nginx/PHP-FPM phải validate trên staging trước khi atomic swap; lỗi cấu hình trên một site không được làm gián đoạn lâu dài hoặc đánh sập các site khác.
- **NFR-03.4:** Hỗ trợ tạo đồng thời nhiều website (tối thiểu 3 site song song) mà không xung đột UID, DB name, Redis DB index hay file cấu hình.

### NFR-04 — Hiệu năng & Tài nguyên
- **NFR-04.1:** Sử dụng kiến trúc Shared LEMP kết hợp PHP-FPM `pm=ondemand` để tiết kiệm RAM đáng kể khi vận hành 5–10+ website so với mô hình mỗi site 1 stack container riêng (kiểm chứng định lượng tại SPK-11 và HRD-07).
- **NFR-04.2:** Không khóa giao diện người dùng trong các tác vụ chạy lâu (build image, tạo site, backup, import DB); tiến độ cập nhật realtime qua SSE và cho phép hủy an toàn.
- **NFR-04.3:** Thời gian cài đặt từ binary đơn trên máy sạch (Ubuntu WSL2 / AlmaLinux WSL2) dưới 10 phút không tính thời gian tải Docker images.

### NFR-05 — Trải nghiệm người dùng & Khả năng tiếp cận (UI/UX & A11y)
- **NFR-05.1:** Phong cách developer tool tối giản, mật độ thông tin hợp lý, ưu tiên data table/list view, hạn chế lạm dụng card/shadow/gradient/bo góc lớn.
- **NFR-05.2:** Đầy đủ 5 trạng thái (`loading`, `empty`, `error`, `disabled`, `success`) trên mọi màn hình; không dùng dữ liệu giả/placeholder trong production (tab chưa triển khai ở v0.1 ghi rõ trạng thái khả dụng ở v1.0).
- **NFR-05.3:** Hỗ trợ Light / Dark / System theme, responsive từ màn hình hẹp tới desktop rộng, keyboard navigation và focus indicator rõ ràng (đạt kiểm tra axe cơ bản).

### NFR-06 — Tương thích nền tảng
- **NFR-06.1:** Hỗ trợ chính thức Linux (`x86_64`, `arm64`: Ubuntu LTS, Debian, Fedora/AlmaLinux/RHEL-family) và Windows WSL2 (Ubuntu, AlmaLinux) với Docker Engine ≥ 24 và Docker Compose v2+ (bao gồm v5.6+).
- **NFR-06.2:** Vận hành song song an toàn với các dịch vụ đã cài sẵn trên host (như host nginx cổng 80, host MariaDB cổng 3306) và các container không thuộc WooDev.

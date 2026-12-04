# WooDev — Security Architecture & STRIDE Threat Model

> Nguồn: [/plan.md](../../plan.md) §7 · [ADR-004, ADR-006, ADR-013, ADR-014, ADR-016](decisions.md) · [Risks](../planning/risks.md)
> Cập nhật lần cuối: 2026-12-05

## 1. Giới hạn tin cậy (Trust Model & Non-Goals)

- **Môi trường mục tiêu:** Máy phát triển cá nhân đáng tin cậy (single-user local workstation / WSL2).
- **Tuyên bố rõ ràng:** Kiến trúc Shared LEMP (nhiều PHP-FPM pool trong cùng container, chia sẻ MariaDB/Valkey) **không phải là multi-tenant security sandbox**. Mục tiêu của cách ly UID/DB/Valkey ACL là giảm thiểu lỗi vận hành, tránh ghi đè nhầm giữa các dự án, và chống tấn công từ trình duyệt/mạng cục bộ — không chống lại mã PHP độc hại cố tình khai thác lỗ hổng kernel/container escape.
- **Đặc quyền Docker socket:** User chạy `woodev` thuộc nhóm `docker`, đồng nghĩa với quyền tương đương root trên host qua `/var/run/docker.sock`. Do đó **bảo vệ bề mặt HTTP/WebSocket của Web Panel và ranh giới xóa file là yêu cầu an toàn sống còn (P0/P1), không phải hardening làm sau**.

---

## 2. Trust Boundaries

1. **B1 — Browser (untrusted web tabs) → Web Panel (`127.0.0.1:7070`):** Trang web độc hại người dùng mở ở tab khác có thể gửi request cross-origin, DNS rebinding hoặc mở WebSocket tới `localhost:7070`.
2. **B2 — Local Host Process → Daemon Unix Socket (`woodev.sock`):** Các tiến trình khác trên máy Linux multi-user.
3. **B3 — Daemon → Docker Engine (`/var/run/docker.sock`):** Tuyệt đối không để container hoặc input người dùng chèn cờ/lệnh vào Docker/Compose hoặc xóa tài nguyên ngoài WooDev.
4. **B4 — Website Containers (PHP-FPM / Nginx) → Host Filesystem:** Bind mount `workspace/sites` và external repo mounts.
5. **B5 — Secrets at Rest & Diagnostics:** Mật khẩu DB, WP admin, Valkey ACL, khóa riêng Local CA (`ca.key`), log & diagnostics bundle.

---

## 3. Phân tích Threat Model (STRIDE) & Mitigation Map

| ID | Boundary | STRIDE | Kịch bản tấn công / Rủi ro | Mức độ | Biện pháp giảm thiểu (Mitigation) | Task triển khai |
|---|---|---|---|---|---|---|
| **T-01** | B1 (Browser→Panel) | Spoofing / Elevation | **DNS Rebinding:** Trang web `evil.com` trỏ DNS về `127.0.0.1:7070` để vượt Same-Origin Policy và điều khiển Docker/terminal. | **Critical** | Bắt buộc middleware **Host allowlist** (chỉ chấp nhận `127.0.0.1:<port>`, `localhost:<port>`, `[::1]:<port>`); trả `421`/`403` với mọi `Host` khác. | `FND-09` |
| **T-02** | B1 (Browser→Panel) | Tampering / Elevation | **CSRF & Cross-Site WebSocket Hijacking (CSWSH):** Trang web bên ngoài gửi `POST /sites` hoặc mở `WS /terminal/site/<slug>` để thực thi lệnh trong container. | **Critical** | Kiểm tra `Origin`/`Referer` chặt chẽ cho mọi non-GET và WebSocket; double-submit CSRF token (`X-CSRF-Token`); session cookie `HttpOnly` + `SameSite=Strict`; bootstrap token ngẫu nhiên một lần qua `/auth?token=`. | `FND-09`, `TERM-01` |
| **T-03** | B1/B3 | Elevation of Privilege | **Host Shell / Container Root Escalation qua Terminal:** Người dùng/lỗi code mở terminal chạy dưới `root` hoặc `gid=0(root)` (đã phát hiện trong `SPK-09`!) hoặc mở shell host. | **Critical** | Không có bất kỳ endpoint nào mở host shell. Terminal WS chỉ gọi Docker exec vào container PHP với `User: "<siteuid>:<siteuid>"` (bắt buộc kèm GID ≥ 20000, từ chối `0`), `WorkingDir=/srv/sites/<slug>/public`. | `TERM-01`, `WP-01` |
| **T-04** | B3 (Daemon→Docker) | Tampering / Elevation | **Command Injection qua dữ liệu người dùng** (tên site, domain, đường dẫn IDE/folder, tham số WP-CLI). | **High** | Cấm tuyệt đối shell interpolation (`sh -c`). Mọi lệnh host dùng `execx.Run(ctx, name, args...)`; Docker exec truyền mảng `[]string`; validation chặt regex cho `slug`, `domain`, `version`. | `FND-03`, `SITE-01`, `SITE-09` |
| **T-05** | B3 (Daemon→Docker) | Tampering / DoS | **Xóa/sửa nhầm container/volume không thuộc WooDev** (như `saas-*`, `fulfillment-core-*` đang chạy trên máy dev) hoặc chạy `docker prune`. | **High** | Mọi truy vấn/dọn dẹp Docker lọc bắt buộc theo `label=dev.woodev.managed=true` + compose project; cấm hoàn toàn `docker system/volume/image prune` trong mã nguồn; không mount `docker.sock` vào bất kỳ container nào. | `FND-08`, `STK-01` |
| **T-06** | B4 (Containers→Host FS) | Tampering / Data Loss | **Path Traversal / Symlink Escape khi xóa site hoặc ghi config:** Symlink trong `wp-content/plugins/` trỏ tới repo git ngoài workspace hoặc `$HOME`. | **Critical** | Mọi thao tác đường dẫn qua `fsutil.SafeJoin` (chặn `..`, symlink thoát root); mọi thao tác xóa qua `fsutil.SafeRemoveAll` (không follow symlink, kiểm tra `st_dev` không vượt mount point); container unlock trước khi xóa dùng `find -xdev ! -type l`; không `chmod 777`. | `FND-03`, `FS-01`, `SITE-08`, `MNT-01` |
| **T-07** | B4 (Site↔Site) | Info Disclosure / Tampering | **Website A đọc/ghi nhầm source, OPcache, DB hoặc Valkey cache của Website B.** | **Medium** | Site dir `0700` + POSIX ACL `o::---` (chỉ host + siteUID + nginx `101:rX`); PHP pool `user=<uid>:<uid>` + `open_basedir` + OPcache `validate_permission=1`; MariaDB user chỉ grant đúng `wp_<slug>`; Valkey user DB riêng + `~<slug>:*` + chặn `FLUSHALL`/`CONFIG`/`SHUTDOWN`. | `FS-01`, `RT-02`, `DB-01`, `RDS-01` |
| **T-08** | B2 (Host→CLI Socket) | Spoofing / Elevation | **Tiến trình user khác gọi `/api/v1` qua Unix socket.** | **Medium** | Socket đặt trong `$XDG_RUNTIME_DIR/woodev.sock` (hoặc `state/woodev.sock`) với quyền thư mục `0700` và file socket `0600`. | `FND-12` |
| **T-09** | B5 (Secrets & CA) | Information Disclosure | **Lộ mật khẩu DB/WP/Valkey hoặc khóa riêng Local CA (`ca.key`)** qua quyền file lỏng, HTML render sẵn, log hoặc diagnostics bundle. | **High** | `woodev.db`, `secrets.json`, `ca.key` bắt buộc mode `0600` trong thư mục `0700`; mật khẩu không nhúng plaintext trong HTML list (chỉ reveal theo yêu cầu); logger & diagnostics bundle có bộ lọc redact toàn bộ secrets; Adminer không truyền mật khẩu qua URL. | `FND-02`, `FND-04`, `SITE-06`, `DB-13`, `TLS-01`, `SET-02` |
| **T-10** | B1/B3 (Network) | Info Disclosure | **Expose dịch vụ nội bộ (MariaDB, Valkey, PHP-FPM) hoặc Panel ra mạng LAN không chủ ý.** | **High** | Panel luôn bind `127.0.0.1`; Nginx mặc định publish `127.0.0.1` + `[::1]` (LAN `0.0.0.0` là opt-in có cảnh báo ở `NET-01`); MariaDB/Valkey/PHP-FPM không publish mặc định; Mailpit/Adminer chỉ bind `127.0.0.1`. | `STK-01`, `FND-09`, `DB-12`, `NET-01` |
| **T-11** | Host OS | Elevation of Privilege | **Leo thang đặc quyền ngầm (`sudo`, UAC Windows)** khi sửa hosts hoặc cài CA. | **Medium** | WooDev tuyệt đối không tự gọi `sudo` hay chạy PowerShell elevated ngầm; chỉ sinh lệnh/script tường minh cho người dùng tự xem và chạy. | `DNS-01`, `TLS-03` |
| **T-12** | All | Repudiation | **Không truy vết được nguyên nhân thay đổi cấu hình / lỗi thao tác.** | **Low** | Structured logging (`slog` JSON) có `op`, `site`, `job_id`; bảng `activity` và `job_steps` ghi lại toàn bộ thay đổi trạng thái và kết quả rollback. | `FND-02`, `FND-06`, `LOG-03` |

---

## 4. Checklist Kiểm Soát Bảo Mật Bắt Buộc Trước Release (`REL-02`, `REL-10`)

- [ ] Unit test DNS-rebinding (`Host: evil.com`), missing/bad `Origin`, missing CSRF token, và unauthorized WS upgrade đều bị từ chối (`FND-09`, `TERM-01`).
- [ ] Integration test xóa site có chứa symlink + external bind mount trỏ ra ngoài workspace xác nhận target bên ngoài nguyên vẹn 100% (`SITE-08`, `MNT-02`).
- [ ] Integration test xác nhận terminal WS chạy đúng `uid=<siteuid> gid=<siteuid>` (không `gid=0`), không có host shell (`TERM-01`).
- [ ] Kiểm tra quyền file `0600` cho `woodev.db`, `woodev.sock`, `secrets.json`, `ca.key`.
- [ ] Kiểm tra static scan (`golangci-lint`, grep cấm `chmod 777`, `os.RemoveAll` ngoài `fsutil`, `docker.*prune`, `sh -c` với biến user).

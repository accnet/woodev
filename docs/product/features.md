# WooDev — Feature Inventory

> Nguồn: [/plan.md](../../plan.md) §4 · [Master Plan](../planning/plan.md) §5 · [Tasks](../planning/tasks.md)
> Cập nhật lần cuối: 2026-12-05

Bảng tổng hợp toàn bộ tính năng theo 13 nhóm nghiệp vụ (`F01`–`F13`), phân bổ theo mốc phát hành (`v0.1 MVP`, `v1.0`, `v1.x`) và ánh xạ trực tiếp tới Task IDs.

**Quy ước trạng thái mốc:**
- **v0.1 (MVP):** "Daily driver tối thiểu" — cài 1 lần, tạo/quản lý site WP & Woo trên 1 PHP runtime, sửa code trên host không lỗi permission, logs/terminal/WP-CLI, xóa an toàn, sống sót sau reboot.
- **v1.0:** Bộ công cụ phát triển đầy đủ — multi-PHP, DB import/export/Adminer, Redis isolation, backup/restore/clone, external mounts, HTTPS local, Xdebug, hardening & full 17 mandatory scenarios.
- **v1.x (P10+):** Mở rộng nâng cao sau khi lõi v1.0 ổn định.

---

## F01 — Application Bootstrap & Onboarding

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Platform & environment detection (OS/WSL/SELinux/Docker/Compose/ACL/ports) | v0.1 | FND-13 | Không giả định Ubuntu; nhận diện AlmaLinux/RHEL & WSL2 |
| Preflight checks & `woodev doctor` | v0.1 | ONB-01 | Phân cấp blocker/warn/info kèm hướng dẫn |
| Port conflict detection & fallback allocation (mặc định 8080/8443) | v0.1 | ONB-02 | Chạy song song host nginx (80) & MariaDB (3306) |
| Workspace initialization & ACL self-test (chặn `/mnt/*`) | v0.1 | ONB-03 | Idempotent, không ghi đè dữ liệu sẵn có |
| First-run setup wizard (Web UI) | v0.1 | ONB-04 | Hỗ trợ refresh giữa job khởi tạo stack |
| CLI bootstrap (`woodev init`, `start`, `stop`, `status`) | v0.1 | ONB-05 | Dùng chung application service với UI |
| Startup reconcile, crash recovery & systemd user autostart | v0.1 | FND-07, ONB-06 | Sống sót sau `wsl --shutdown` / reboot |

## F02 — Website Management

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Websites data table (search, filter status/PHP, sort, realtime SSE) | v0.1 | SITE-05 | Trang mặc định của ứng dụng |
| Create WordPress & WordPress + WooCommerce site (simple + advanced) | v0.1 | SITE-01..04, WP-01, WP-02 | Async job với rollback đầy đủ |
| Site details — Overview (URLs, credentials, DB info, paths, debug toggles) | v0.1 | SITE-06 | Tab chưa có ở v0.1 hiển thị trạng thái "v1.0" thật |
| Enable / Disable website | v0.1 | SITE-07 | Gỡ pool + vhost disabled, giữ nguyên dữ liệu |
| Delete website an toàn (gõ slug, tùy chọn export DB) | v0.1 | SITE-08 | `SafeRemoveAll`, không đụng repo ngoài |
| Open website, Open WP Admin, Open folder, Open in IDE | v0.1 | SITE-09 | Hỗ trợ Linux (`xdg-open`) & WSL (`explorer.exe`) |
| Site status vs Shared service health separation | v0.1 | SITE-02, SITE-10 | Phân biệt lỗi site và lỗi service dùng chung |
| Clone website | v1.0 | SITE-20 | Backup nội bộ → restore sang site mới + search-replace |
| Edit website (tên, domain, `WP_ENVIRONMENT_TYPE`) | v1.0 | SITE-21 | Đổi domain có backup tự động trước |
| Create blank PHP environment | v1.0 | SITE-22 | Docroot + pool + vhost generic, DB tùy chọn |
| Import existing website (thư mục + SQL / gói backup phổ biến) | v1.x | EPIC-A | Tách task chi tiết ở P10+ |

## F03 — Shared LEMP Management

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Deterministic Docker Compose generation & validation | v0.1 | STK-01 | Labels `dev.woodev.managed=true`, pinned tags |
| Stack & per-service start/stop/restart jobs | v0.1 | STK-02 | Selective recreate, giữ nguyên volumes |
| Observed state watcher (Docker events + healthcheck) | v0.1 | STK-03 | Tự reconnect khi Docker daemon restart |
| Services page với Impact Analysis trước khi thao tác | v0.1 | STK-04 | Liệt kê site bị ảnh hưởng |
| Configuration drift detection & Repair | v1.0 | HRD-01 | So hash artifact vs desired state |
| Service crash-loop detection & guided recovery | v1.0 | HRD-02 | Rollback config gần nhất + xem log cuối |
| CPU/RAM monitoring per service | v1.0 | HRD-03 | Engine stats stream lấy mẫu thưa |
| Service resource limits & CPU/RAM budgets | v1.x | EPIC-D | Cấu hình giới hạn tài nguyên |
| WooDev images, networks & volumes management UI | v1.x | EPIC-E | Chỉ hiển thị/quản lý resource có label WooDev |

## F04 — PHP Runtime Management

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Default PHP runtime image (Dockerfile embed, local build stream) | v0.1 | RT-01 | Kèm extensions WP/Woo, WP-CLI, Composer, msmtp |
| Per-site PHP-FPM pool (`pm=ondemand`, UID/GID riêng, `open_basedir`, ini cơ bản) | v0.1 | RT-02 | `memory_limit`, upload limit, `max_execution_time` |
| Safe pool apply pipeline (`php-fpm -t` → swap → `USR2` → probe → rollback) | v0.1 | RT-03 | Cô lập lỗi config khỏi các site khác |
| Multi-PHP runtime install / remove | v1.0 | RT-10 | Chỉ gỡ runtime khi không còn site sử dụng |
| Switch PHP version per website | v1.0 | RT-11 | Zero data loss, rollback nếu probe fail |
| Runtime-level (extensions, OPcache, pm defaults) vs Site-level PHP settings | v1.0 | RT-12, RT-13 | Runtimes page + Site PHP tab + impact analysis |
| Pool slowlog & per-pool error log | v1.0 | RT-14 | Tích hợp vào log viewer |
| Xdebug per-site (`-debug` profile theo ADR-011/SPK-03) | v1.0 | XDB-01 | Kèm hướng dẫn path mapping & `launch.json` |
| Custom runtime profiles | v1.x | EPIC-I | Cho phép tùy biến tập extension/profile riêng |

## F05 — Nginx & Domain Management

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Per-site Nginx vhost generator (WP rewrite, logs, hardening, `custom.conf`) | v0.1 | WEB-01 | Không ghi đè file override của user |
| Safe Nginx apply pipeline (`nginx -t` → swap → reload → probe → rollback) | v0.1 | WEB-02 | Báo rõ dòng lỗi kể cả trong `custom.conf` |
| Domain `.localhost` mặc định (zero-config + loopback fix) & `.test` + hosts helper | v0.1 | DNS-01 | Sinh lệnh Linux/PowerShell, không tự `sudo` |
| HTTP/HTTPS port config (mặc định 8080/8443, bind `127.0.0.1`) | v0.1 | ONB-02, STK-01 | Nginx listen đúng cổng publish |
| Local CA (Go `crypto/x509`), per-site cert issuance & HTTPS toggle | v1.0 | TLS-01, TLS-02 | Tự động cập nhật URL & `FORCE_SSL_ADMIN` |
| Trust store helpers (Linux / Windows WSL / hướng dẫn Firefox) | v1.0 | TLS-03 | Hiển thị trạng thái trust |
| LAN access / bind `0.0.0.0` (opt-in có cảnh báo) | v1.0 | NET-01 | Panel vẫn chỉ bind `127.0.0.1` |
| Port change migration sau khi đã có site | v1.0 | HRD-04 | Backup DB mọi site + `wp search-replace` |

## F06 — Database Management

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Shared MariaDB + per-site DB, user & credentials ngẫu nhiên | v0.1 | DB-01 | Không publish port mặc định |
| Database connection info trên Site Overview | v0.1 | SITE-06 | Reveal/copy mật khẩu an toàn |
| Stream Export SQL (gzip, progress, cancel) | v1.0 | DB-10 | Không copy file dump vào container |
| Safe Import SQL (auto-backup, atomic swap/rollback khi file hỏng, search-replace) | v1.0 | DB-11 | Báo rõ dòng lỗi SQL |
| Reset DB, DB size, toggle publish MariaDB `127.0.0.1:<port>` | v1.0 | DB-12 | Reset bắt buộc backup trước + xác nhận gõ tên |
| Adminer on-demand | v1.0 | DB-13 | Bind `127.0.0.1`, tự tắt khi idle, không pass qua URL |
| Site Database tab UI | v1.0 | DB-14 | Gom toàn bộ thao tác DB |
| MariaDB version & server settings management | v1.x | EPIC-F | Kèm backup bắt buộc khi nâng cấp |

## F07 — Source Code & Mount Management

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Shared workspace bind mount (`/srv/sites`) | v0.1 | STK-01, FS-01 | Thêm/xóa site không recreate container |
| Per-site directory layout, ADR-004 POSIX ACL & `fix-permissions` | v0.1 | FS-01 | Không `chmod 777`, không `sudo` |
| Open source folder & Open in IDE | v0.1 | SITE-09 | Args tách biệt, có fallback copy path |
| External plugin/theme/custom mounts (`ro`/`rw`, nhiều site, path validation) | v1.0 | MNT-01, MNT-03 | Cấm path nguy hiểm, xác nhận ACL khi `rw` |
| Apply external mounts (batch recreate + impact analysis + missing-mount detection) | v1.0 | MNT-02 | Gỡ mount chỉ xóa symlink, không đụng repo |
| Git repositories & Git worktrees integration | v1.x | EPIC-G | Quản lý worktree gắn vào site |

## F08 — WordPress Developer Tools

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| WP-CLI WordPress install (chọn version, local zip cache) | v0.1 | WP-01 | Chạy dưới UID site |
| WooCommerce install & activate (skip wizard) | v0.1 | WP-02 | Tùy chọn lúc tạo site |
| `WP_DEBUG`, `WP_DEBUG_LOG`, `WP_DEBUG_DISPLAY`, `WP_ENVIRONMENT_TYPE` | v0.1 | WP-02 | Qua `wp config set` |
| Mailpit shared service + msmtp integration | v0.1 | MAIL-01 | Mở Mailpit UI từ Services & Site Overview |
| WP recovery tools (disable plugins, switch default theme, reset admin pass, clear cache) | v1.0 | WP-10 | Mọi thao tác đều có hoàn tác hoặc backup |
| Composer trong container & CLI | v0.1 / v1.0 | RT-01, WP-10 | Có sẵn trong image từ v0.1, tích hợp tool v1.0 |
| Node.js tooling container | v1.x | EPIC-H | Chạy build assets khi cần |

## F09 — Redis & Cache Management

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Shared Redis/Valkey service với DB index & ACL user riêng mỗi site | v1.0 | RDS-01 | Áp dụng động bằng `ACL LOAD` |
| Object Cache toggle, per-site `FLUSHDB`, memory & key stats | v1.0 | RDS-02 | Cô lập hoàn toàn thao tác clear cache |
| Cache isolation automated verification | v1.0 | RDS-03 | Verify từ panel, WP admin & WP-CLI |

## F10 — Terminal, Logs & Activity

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Log sources registry & streaming (Nginx, PHP pool, WP debug, Docker service) | v0.1 | LOG-01 | Tail, follow, rotate-safe, filter phía server |
| Reusable LogViewer UI (Site Logs tab, Services, Bottom Drawer) | v0.1 | LOG-02 | Search, filter, highlight error, download |
| Site interactive terminal (WS + xterm.js, UID site, WP-CLI quick launch) | v0.1 | TERM-01, TERM-02 | Không host shell, không chạy root |
| Realtime Job Progress, Activity history, Error detail & Retry/Resume/Rollback | v0.1 | FND-11, LOG-03 | Global Bottom Drawer + SSE |

## F11 — Backup, Snapshot & Restore

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Backup archive format & `manifest.json` với checksum verification | v1.0 | BKP-01 | Loại trừ external mounts, lưu tham chiếu |
| DB-only / Files-only / Full backup jobs (atomic write + verify) | v1.0 | BKP-02 | Không để lại bản backup hỏng khi crash |
| Safe Restore (vào site hiện có có safety backup hoặc vào site mới) | v1.0 | BKP-03 | Search-replace + `fix-permissions` |
| Backup retention, storage metrics & Backups page UI | v1.0 | BKP-04, BKP-05 | Chỉ xóa file có manifest hợp lệ |
| Fast Snapshots & Export/Import environment | v1.x | EPIC-B, EPIC-C | Phục vụ chia sẻ & quay lui nhanh |

## F12 — System Settings

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Core settings (ports, paths, domain suffix, default PHP, auto-start, theme, diagnostics copy) | v0.1 | SET-01 | Impact analysis nếu thay đổi cần restart |
| Default IDE, default site config, diagnostics bundle (zip lọc secrets) | v1.0 | SET-02 | Phục vụ báo lỗi & hỗ trợ |
| CPU/RAM budgets & Docker context switching | v1.x | EPIC-D, EPIC-L | Mở rộng cho remote/rootless Docker |

## F13 — CLI & Extensibility

| Tính năng | Mốc | Task IDs | Ghi chú |
|---|---|---|---|
| Single daemon (`woodev serve`), Unix socket API `/api/v1`, CLI skeleton | v0.1 | FND-12 | Auto-start daemon, kiểm tra tương thích version |
| CLI MVP (`init`, `start`, `stop`, `status`, `doctor`, `open`, `site`, `wp`, `logs`) | v0.1 | ONB-05, CLI-01 | Output dạng bảng & `--json` |
| CLI v1.0 (`php`, `backup`, `stack`) | v1.0 | CLI-02, BKP-05 | Đồng nhất hành vi với Web UI |
| MCP Server & Automated WordPress/Playwright test runner | v1.x | EPIC-J, EPIC-K | Xây dựng trên `/api/v1` hiện có |

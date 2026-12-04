# WooDev — Master Plan

> Trạng thái: **Draft v0.1** (2026-12-05) · Nguồn yêu cầu: [/plan.md](../../plan.md)
> Tài liệu liên quan: [tasks.md](tasks.md) · [risks.md](risks.md) · [progress.md](progress.md) · [decisions.md](../architecture/decisions.md)

Tài liệu này là nguồn điều phối phát triển. Mọi thay đổi scope, kiến trúc, thứ tự triển khai phải cập nhật tại đây và trong `decisions.md`.

---

## 1. Hiện trạng & phát hiện từ môi trường

Repository trống (chỉ có `plan.md`), chưa phải Git repo, chưa có AGENTS.md/CLAUDE.md.

Môi trường dev thực tế (đã kiểm tra 2026-12-05):

| Hạng mục | Giá trị | Hệ quả cho thiết kế |
|---|---|---|
| OS | WSL2 kernel 6.18, **AlmaLinux 9.8** (không phải Ubuntu), systemd bật | Không giả định Ubuntu/apt; detect distro; SELinux phải được detect (trên RHEL native cần `:z` cho bind mount) |
| Docker | Engine 29.9.1 native trong WSL (không phải Docker Desktop), cgroup v2, overlayfs, user thuộc group `docker` | Dùng Engine API trực tiếp; không phụ thuộc Docker Desktop |
| Compose | v5.6.0 | Compose CLI là dependency bắt buộc; pin min version và test với version thật |
| Go | **Chưa cài** | Blocker cho implementation → task FND-00 |
| Node | v22 | Chỉ dùng cho Playwright (dev/test). Không dùng cho runtime/build CSS (Tailwind standalone CLI) |
| PHP, mkcert | Không có trên host | Đúng ý đồ: mọi PHP chạy trong container; CA tự viết bằng Go |
| **Port 80, 3306** | **Đang bị chiếm** bởi nginx + MariaDB + php-fpm native trên host | Port conflict không phải edge case mà là case mặc định trên máy dev chính → onboarding phải xử lý ngay từ đầu |
| Workspace FS | ext4 (`/home`) 1 TB trống | Workspace bắt buộc nằm trên Linux FS, cấm `/mnt/c` (chậm, không ACL, không inotify) |
| Containers khác | `saas-*`, `fulfillment-core-*` | WooDev tuyệt đối chỉ chạm resources có label `dev.woodev.managed=true` |

## 2. Phản biện kiến trúc đã chốt

Kiến trúc Shared LEMP hợp lý cho mục tiêu tiết kiệm tài nguyên, nhưng có **6 điểm xung đột thực sự** cần giải quyết trước khi code. Chi tiết và phương án trong `decisions.md`; kiểm chứng bằng spike trong `tasks.md` (Phase 0).

1. **UID/GID riêng mỗi site ↔ sửa code trực tiếp trên host** (xung đột lớn nhất).
   PHP chạy dưới UID site (vd 20001) tạo file uploads/plugins → host user (1000) không sửa được; ngược lại file host tạo thì PHP không ghi được. `chmod 777` bị cấm.
   → Đề xuất (ADR-004): UID site chỉ tồn tại trong container (không cần tạo user trên host, không cần sudo) + **POSIX default ACL** trên thư mục site cấp `rwx` cho cả host UID và site UID. Fallback mode `shared-uid` (mọi pool chạy dưới host UID) nếu ACL không khả dụng. Phải spike (SPK-01) với IDE save, `git checkout`, `composer install`, WP plugin install, xóa site.

2. **Bind mount repo bên ngoài cần recreate container dùng chung.**
   Docker không thêm mount vào container đang chạy. Mount repo plugin vào site A ⇒ recreate PHP container của runtime đó (ảnh hưởng mọi site trên runtime) và nginx (static assets).
   → Thiết kế: toàn bộ `workspace/sites` mount 1 lần (thêm site không cần recreate); mount ngoài là thay đổi "stack-level" có impact analysis, gom batch, recreate tuần tự, health check, rollback.

3. **Blast radius của PHP-FPM dùng chung.** Pool config lỗi → master FPM không khởi động → mọi site trên runtime chết. OPcache SHM dùng chung giữa các pool.
   → Validate bằng `php-fpm -t` trên bản nháp trước khi apply; reload graceful (`USR2`); rollback file cũ khi health fail; OPcache bật `validate_permission`, sizing theo số site.

4. **Domain trên WSL2.** `.test` buộc sửa `C:\Windows\System32\drivers\etc\hosts` (quyền admin). Ngoài ra WordPress trong container phải gọi được domain của chính nó (loopback request, WP-Cron, Site Health) tới nginx container — với `.localhost`, libcurl có thể ép về 127.0.0.1 của container PHP.
   → **Đã chốt với người dùng (2026-12-05): `.localhost` mặc định** (zero-config), `.test` tùy chọn có hosts helper. nginx listen cùng port với port publish; network alias cho domain; xử lý curl-loopback bằng mu-plugin `CURLOPT_CONNECT_TO` hoặc forwarder (ADR-009, SPK-05).

5. **Port 80/443 không phải lúc nào cũng trống** (máy dev hiện tại đã chiếm 80). Port nằm trong `siteurl` của WordPress ⇒ đổi port sau này = migration (`wp search-replace`) cho mọi site.
   → **Đã chốt: 8080/8443 mặc định**, onboarding vẫn kiểm tra và gợi ý port trống; đổi port là lifecycle op có backup + search-replace.

6. **Redis isolation.** Redis ACL không giới hạn được DB index; `FLUSHDB`/`FLUSHALL` từ plugin có thể xóa cache site khác.
   → Mỗi site 1 DB index riêng (clear cache = `FLUSHDB` trên DB đó) + ACL user riêng chặn `FLUSHALL`, `CONFIG`, `SHUTDOWN`, `DEBUG`… (SPK-04 kiểm chứng với plugin Redis Object Cache).

Các điểm bổ sung (không đổi kiến trúc nhưng ảnh hưởng thiết kế):

- **CLI và Web UI cùng nghiệp vụ** ⇒ chỉ một tiến trình (`woodev` daemon) sở hữu state, job và lock; CLI là client qua Unix socket (ADR-006). Tránh 2 tiến trình cùng chạy job trên một SQLite.
- **Xdebug** nạp trong FPM dùng chung làm chậm mọi site. Phương án: runtime profile `php8.x-debug` (container riêng), site bật debug = chuyển upstream sang container debug (SPK-03).
- **Panel có quyền Docker = quyền root host.** Panel localhost vẫn bị tấn công qua DNS rebinding/CSRF từ trình duyệt ⇒ Host allowlist + Origin check + CSRF + session token là bắt buộc từ task đầu tiên, không phải "hardening sau".
- **File đơn lẻ bind mount + atomic rename** = container thấy inode cũ. Chỉ mount thư mục, không mount file đơn lẻ.
- **Tiền đề "tiết kiệm tài nguyên"** cần số liệu: benchmark RAM của stack với 10 site idle (SPK-11) trước khi tối ưu thêm.

## 3. Product scope

**In scope V1:** quản lý nhiều site WordPress/WooCommerce local trên shared LEMP Docker, sửa code trên host, debug, logs, terminal site, backup/restore/clone, nhiều PHP version, HTTPS local, Web UI + CLI.

**Non-goals V1:** multi-tenant isolation an toàn, remote/production hosting, deploy lên server, quản lý Docker ngoài WooDev, macOS/Windows native (không WSL), GUI desktop app, sync với hosting provider, MCP server (chỉ chuẩn bị boundary).

**Nền tảng hỗ trợ:** Linux x86_64/arm64 (Ubuntu LTS, Debian, Fedora/RHEL-family), WSL2 (Ubuntu, AlmaLinux). Docker Engine ≥ 24, Compose v2+ (ghi nhận đã chạy được với v5.6).

## 4. Architecture overview

```
 Browser (Windows/Linux) ──HTTP 127.0.0.1:7070──┐       woodev CLI ──Unix socket──┐
                                                ▼                                 ▼
 ┌──────────────────────── woodev daemon (Go, host user, single instance) ─────────────────────┐
 │ web (HTMX/templ/SSE/WS) · api (JSON for CLI)                                                │
 │ ── application services ──────────────────────────────────────────────────────────────────  │
 │ site · runtime · stack · webserver · database · cache · wordpress · mounts · backup · logs  │
 │ ── core ── jobs (engine+locks) · events (pub/sub) · store (SQLite) · reconcile             │
 │ ── adapters ── docker (Engine API + compose CLI) · fsutil (safe path/ACL/atomic) · tls · dns │
 └──────────────────────────────────────────────┬──────────────────────────────────────────────┘
                                                │ Docker Engine API (/var/run/docker.sock)
   ┌────────────────────── compose project "woodev" · network woodev_net ─────────────────────┐
   │ nginx (1)  ──fastcgi──► php-8.3 (pools: site-a, site-b) · php-8.1 (pool: site-c)          │
   │            ──fastcgi──► php-8.3-debug (pool site khi bật Xdebug)                          │
   │ mariadb (volume) · redis (volume) · mailpit · adminer (on demand)                         │
   └────────────────────────────────────────────────────────────────────────────────────────────┘
 Host FS: ~/WooDev/{sites/<slug>/{public,logs,tmp}, backups, state/woodev.db, generated/{compose,nginx,php}}
```

Nguyên tắc:

- **Desired state** lưu trong SQLite (single source of truth). Mọi file cấu hình (compose.yaml, vhost, pool, php.ini) là **artifact sinh ra**, có header "generated, do not edit" và hash để phát hiện drift.
- **Reconcile loop**: so desired ↔ observed (Docker inspect/events, file hashes, health) → hiển thị drift, sửa khi user cho phép hoặc khi khởi động.
- **Mọi thay đổi có tác dụng phụ đi qua Job Engine**: step idempotent + compensation, lưu tiến độ vào SQLite, resume/rollback sau crash.
- **Không shell interpolation**: `exec.Command(name, args...)`, Docker exec với `[]string` cmd.

### 4.1 Module boundaries (Go packages)

| Package | Trách nhiệm | Được phụ thuộc vào |
|---|---|---|
| `cmd/woodev` | entrypoint, CLI commands | `app`, `api/client` |
| `internal/app` | composition root, start/shutdown, single-instance lock | tất cả service |
| `internal/store` | SQLite, migrations, repositories | — |
| `internal/jobs` | job engine, step runner, keyed locks, recovery | `store`, `events` |
| `internal/events` | in-process pub/sub (SSE, activity) | — |
| `internal/docker` | Engine API client, compose runner, exec/attach, labels | `execx` |
| `internal/platform` | detect OS/WSL/distro/SELinux, Docker/Compose, ports, ACL support | `docker`, `execx` |
| `internal/stack` | shared services spec, compose generation, health, lifecycle | `docker`, `jobs`, `store` |
| `internal/runtime` | PHP runtimes/profiles, image build, FPM pools, php.ini | `docker`, `stack` |
| `internal/webserver` | nginx vhost render, validate, reload, rollback | `docker`, `fsutil` |
| `internal/site` | aggregate Site, lifecycle ops (create/enable/disable/delete/clone) | runtime, webserver, database, cache, wordpress, mounts |
| `internal/database` | MariaDB provisioning, import/export, size | `docker` |
| `internal/cache` | Redis DB index/ACL allocation, flush, stats | `docker` |
| `internal/wordpress` | WP-CLI wrapper, install, wp-config constants | `docker` |
| `internal/mounts` | mount declarations, path validation, ACL permissions | `fsutil` |
| `internal/backup` | backup/restore/manifest/retention | database, `fsutil` |
| `internal/logs` | log sources, tail, filter, stream | `docker`, `fsutil` |
| `internal/terminal` | WebSocket ↔ docker exec TTY | `docker` |
| `internal/tls`, `internal/dns` | local CA, certs; hosts helper, domain rules | `fsutil` |
| `internal/settings` | system settings | `store` |
| `internal/web` | HTTP server, middleware, handlers, templ views, components, assets | application services |
| `internal/api` | JSON API (CLI) + client | application services |
| `internal/fsutil`, `internal/execx` | safe path, atomic write, safe delete, ACL; exec không shell | — |

Quy tắc: handler (web/api) **không** gọi `docker` trực tiếp; chỉ gọi application services. Services không import `web`. Kiểm tra bằng lint rule (`depguard` hoặc test import graph).

### 4.2 Tech choices (chi tiết trong ADR)

Go (latest stable, pin trong `go.mod`) · `templ` cho typed components · HTMX (vendored) · Tailwind CSS v4 standalone CLI (không Node runtime) · Lucide SVG sprite subset · `modernc.org/sqlite` (pure Go, không cgo) · migration runner nội bộ · Docker Engine API qua official Go client · Compose CLI cho `up/down` · `log/slog` · `cobra` cho CLI · xterm.js (vendored) + `coder/websocket` · `go:embed` cho assets.

## 5. Feature inventory & phân bổ phiên bản

Ký hiệu: **M** = MVP (v0.1) · **1** = v1.0 · **L** = sau v1.0 (v1.x)

| ID | Feature | M | 1 | L |
|---|---|---|---|---|
| F01 | Bootstrap & onboarding: detect Docker/Compose, deps, port conflicts, workspace, first-run, health, restore khi restart | ● | | |
| F02 | Website: list/search/filter/sort, create WP, create WP+Woo, enable/disable, delete, open site/admin/folder/IDE, status & errors | ● | | |
| F02 | Website: edit, clone, blank PHP env | | ● | |
| F02 | Website: import existing site | | | ● |
| F03 | Stack: compose gen, start/stop/restart, per-service, health, logs, ownership labels | ● | | |
| F03 | Stack: recovery, drift detection, CPU/RAM monitor | | ● | |
| F03 | Stack: resource limits, images/volumes management UI | | | ● |
| F04 | PHP: 1 runtime mặc định, pool per-site, UID per-site, basic ini (memory/upload/time) | ● | | |
| F04 | PHP: nhiều version, đổi version per site, extensions, pm settings, OPcache, Xdebug, pool logs, impact analysis | | ● | |
| F04 | PHP: custom runtime profiles | | | ● |
| F05 | Nginx vhost, domain `.localhost` (mặc định) / `.test` + hosts helper, rewrite WP, validate+rollback, logs, port config | ● | | |
| F05 | Local HTTPS + CA, LAN access/bind address | | ● | |
| F06 | DB/user per site, credentials, connection info | ● | | |
| F06 | Import/export, reset, clone, size, Adminer, backup trước thao tác nguy hiểm | | ● | |
| F06 | MariaDB version/settings management | | | ● |
| F07 | Bind mount docroot, workspace, permissions, open folder/IDE | ● | | |
| F07 | Mount repo plugin/theme (ro/rw, nhiều site), path conflict | | ● | |
| F07 | Git worktrees | | | ● |
| F08 | WP-CLI install WP (+version), WooCommerce, WP_DEBUG/LOG/ENV, WP-CLI commands, Mailpit | ● | | |
| F08 | Composer, Redis Object Cache, clear cache, recovery tools, Xdebug | | ● | |
| F08 | Node tooling trong container | | | ● |
| F09 | Redis per-site DB + ACL, bật/tắt object cache, flush, memory | | ● | |
| F10 | Site terminal (site UID), WP-CLI, logs (PHP/WP/nginx/service) realtime + filter, activity, job progress, error detail, retry | ● | | |
| F11 | DB backup, source backup, full backup, restore, manifest+verify, retention | | ● | |
| F11 | Snapshot, export/import environment | | | ● |
| F12 | Ports, workspace/backup path, default PHP, domain suffix, auto-start, IDE, appearance, diagnostics | ● (subset) | ● | |
| F12 | CPU/RAM budgets, Docker context | | | ● |
| F13 | CLI: init, start, status, site list/create/enable/disable/delete, wp, logs | ● | | |
| F13 | CLI: php, backup, stack | | ● | |
| F13 | MCP server, automated test runner | | | ● |

**MVP (v0.1) = "Daily driver tối thiểu":** cài 1 lần, tạo site WP/Woo trên 1 PHP runtime, mở site/admin, sửa code trên host không lỗi permission, xem logs, terminal/WP-CLI, xóa site an toàn, sống sót sau restart máy.

## 6. Implementation phases

| Phase | Mục tiêu | Exit criteria |
|---|---|---|
| **P0 — Discovery & Spikes** | Kiểm chứng 11 giả định rủi ro cao; hoàn thiện docs nền | Mọi ADR "Proposed" có evidence → Accepted/Revised; risks cập nhật |
| **P1 — Foundation** | Skeleton, build, store, jobs, events, web shell + security, design system, docker adapter, CLI skeleton | `woodev serve` chạy, UI shell + một job demo hiển thị progress qua SSE; CI xanh |
| **P2 — Onboarding & Stack** | F01, F03 core, F12 subset | Từ máy sạch: `woodev init` → stack healthy; port conflict được phát hiện & giải quyết |
| **P3 — Site lifecycle** | F02/F04/F05/F06/F07/F08 lát cắt MVP | Tạo/enable/disable/xóa site WP+Woo end-to-end từ UI và CLI, có rollback |
| **P4 — Observability** | F10 | Logs realtime, terminal site, activity, retry job |
| **→ Release v0.1 (MVP)** | | Release criteria §10 |
| **P5 — Runtimes** | F04 full | Nhiều PHP version, đổi version không mất dữ liệu |
| **P6 — Data & Services** | F06 tools, F09, Mailpit/Adminer | Import/export, Redis isolation pass |
| **P7 — Backup/Restore/Clone** | F11, F02 clone | Restore round-trip pass |
| **P8 — Dev power tools** | F07 mounts, F05 HTTPS, Xdebug, Composer | Mount repo nhiều site; HTTPS trust trên Windows+Linux |
| **P9 — Hardening & v1.0** | Recovery, drift, monitoring, failure injection, UX review | Toàn bộ kịch bản bắt buộc §12 của yêu cầu pass |
| **→ Release v1.0** | | |
| **P10+ — v1.x** | Import site, snapshot, env export, resource limits, MCP, test runner | Kế hoạch chi tiết khi bắt đầu phase |

Mỗi feature trong phase đi theo vertical slice: spec → contract → implement → unit → integration → UI/E2E → review → docs.

## 7. Dependencies giữa features

```mermaid
graph LR
  P0[P0 Spikes] --> FND[P1 Foundation]
  FND --> ONB[F01 Onboarding]
  FND --> STK[F03 Stack]
  ONB --> STK
  STK --> RT[F04 Runtime + Pool]
  STK --> DB[F06 DB provision]
  STK --> WEB[F05 Nginx vhost]
  FND --> MNT0[F07 docroot + ACL]
  RT --> SITE[F02 Site create]
  DB --> SITE
  WEB --> SITE
  MNT0 --> SITE
  SITE --> WP[F08 WP install]
  WP --> LOG[F10 Logs/Terminal]
  LOG --> MVP((v0.1))
  MVP --> RTM[F04 multi-PHP]
  MVP --> DBT[F06 tools]
  MVP --> RDS[F09 Redis]
  DBT --> BKP[F11 Backup/Restore]
  BKP --> CLN[F02 Clone]
  RTM --> XDB[Xdebug profile]
  MVP --> MNT[F07 external mounts]
  MVP --> TLS[F05 HTTPS]
  CLN & XDB & MNT & TLS & RDS --> V1((v1.0))
```

**Critical path:** SPK-01/02/05/07 → FND (store, jobs, docker, web shell) → STK compose + lifecycle → RT pool render/apply → SITE create orchestration → WP install → E2E MVP.

Task-level graph và các lane song song: xem `tasks.md` §2.

## 8. Technical risks (tóm tắt)

Top 5 (đầy đủ trong [risks.md](risks.md)): R1 permissions ACL/UID · R3 WSL2 DNS/hosts/localhost forwarding · R2 shared FPM blast radius · R8 panel bị tấn công DNS rebinding/CSRF với quyền Docker · R7 mất dữ liệu khi delete/restore.

## 9. Migration strategy

- **SQLite schema:** migration đánh số tăng dần, embed vào binary, chạy trong transaction khi khởi động; backup `woodev.db` trước mỗi lần migrate; không có down-migration, chỉ forward + backup. Test: migrate từ mọi schema version đã release (fixture DB).
- **Generated artifacts:** có `schema_version` trong header; khi nâng cấp binary, reconcile sẽ re-render và chỉ apply khi khác hash, theo cùng pipeline validate/rollback.
- **Stack images/services:** đổi image tag là job có impact analysis; volume dữ liệu (MariaDB/Redis) không bao giờ bị xóa khi nâng cấp; MariaDB major upgrade cần backup bắt buộc + `mariadb-upgrade`.
- **Site metadata:** mỗi site có `site.yaml` manifest (sinh ra) trong thư mục site để có thể khôi phục registry nếu DB hỏng (`woodev doctor --rebuild-index`).
- **Backward compat CLI/API:** API versioned (`/api/v1`), CLI kiểm tra version daemon.

## 10. Testing strategy (tóm tắt — chi tiết ở docs/testing/test-strategy.md, task DOC-04)

| Tầng | Công cụ | Phạm vi | Khi chạy |
|---|---|---|---|
| Unit | `go test` | render config (golden files), validation, state machines, locks, path safety | mỗi commit |
| Config validation | container `nginx -t`, `php-fpm -t` | mọi template với ma trận input | mỗi commit (Docker) |
| Integration | `go test -tags=integration`, Docker thật, project name ngẫu nhiên | stack lifecycle, pool, DB, Redis, ACL, backup | PR + nightly |
| Failure injection | kill daemon giữa step, `docker kill`, file config hỏng, port chiếm | lifecycle recovery | nightly |
| Concurrency | tạo N site song song, `-race` | locks | PR |
| E2E | Playwright (Node 22) | user flows + screenshots | PR (smoke) + nightly (full) |
| Benchmark | script đo RAM/CPU idle với 1/5/10 site | tiền đề tài nguyên | mỗi release |
| Manual | checklist WSL2 Windows browser, reboot máy | hosts/HTTPS/autostart | mỗi release |

Integration test luôn dùng compose project `woodev-test-<rand>`, port ngẫu nhiên, workspace tạm; cleanup chỉ theo label của chính test run.

## 11. Release criteria

**v0.1 (MVP):**
- Tất cả task P0–P4 Done theo DoD (yêu cầu gốc §13).
- Kịch bản pass có bằng chứng (log test/screenshot): tạo nhiều site; tạo 3 site đồng thời; restart shared service; port bị chiếm; Docker dừng đột ngột; panel tắt giữa provisioning; nginx/FPM config lỗi; permission (sửa file từ host sau khi WP cài plugin); xóa site không mất dữ liệu ngoài workspace; recreate container không mất dữ liệu; reboot WSL.
- Không có lỗi Critical/High mở; threat model review xong.
- Cài đặt từ binary đơn trên máy sạch (Ubuntu WSL2 + AlmaLinux WSL2) < 10 phút không tính tải image.

**v1.0:** thêm toàn bộ kịch bản bắt buộc còn lại (đổi PHP version, import DB lỗi, source mount mất, clear cache cô lập, restore backup), Playwright full suite xanh, benchmark tài nguyên công bố, docs người dùng.

## 12. Quy trình làm việc

- Git: `git init` + nhánh `main`; mỗi task/feature một nhánh `feat/<task-id>-<slug>`; commit theo logical change; không force push.
- Contract-first: task có nhãn **[contract]** phải merge trước các task phụ thuộc chạy song song.
- Song song hóa: tối đa theo lane trong `tasks.md` §2; hai lane không sửa cùng package nếu chưa có contract.
- Cập nhật `progress.md` sau mỗi task; cập nhật `risks.md`/`decisions.md` khi spike cho kết quả.

## 13. Câu hỏi cần người dùng quyết định

Các quyết định đã chốt ngày 2026-12-05 (port 8080/8443, `.localhost` mặc định, dừng-và-hỏi nếu ACL thất bại, agent tự merge + review cuối phase) ghi tại [progress.md](progress.md) → "Quyết định của người dùng". Câu hỏi mới ghi vào Open questions trong cùng file.

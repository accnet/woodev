# Progress

## Trạng thái hiện tại (2026-12-05)

- Phase: **v1.0.0 RELEASED — Toàn bộ P0–P9 hoàn thành 100%!**
- Đã xong: toàn bộ P0 (16/16), P1 (13/13), P2 (11/11), P3 (21/21), P4 (8/8), P5 (6/6), P6 (9/9), P7 (8/8), P8 (9/9), P9 (8/8) — **109/109 tasks Done**.
- Tiếp theo: Các mục manual trong **Needs human** (Windows browser `.localhost`/CA trust, cài `make`/`gcc` cho `-race`, kiểm tra reboot WSL2 autostart) hoặc bắt đầu các epic `v1.x` (P10+).

## Môi trường dev đã khảo sát

| Hạng mục | Kết quả |
|---|---|
| Kernel | 6.18.58.1-microsoft-standard-WSL2, x86_64, 12 CPU, 13 GiB RAM |
| Distro | AlmaLinux 9.8, systemd bật (`/etc/wsl.conf`) |
| Docker | Engine 29.9.1 native, cgroup v2, overlayfs, user trong group `docker` |
| Compose | v5.6.0 |
| Go | **Go 1.27.4** (`~/.local/go`, symlink `~/.local/bin/go`) + templ v0.3.1118, tailwindcss v4.3.5, golangci-lint v2.15.0 |
| Node | v22.23.3 (cho Playwright) |
| Port bận | 80 (nginx host), 3306 (MariaDB host); php-fpm host cũng đang chạy |
| Containers khác | `saas-*` (đang chạy), `fulfillment-core-*` (dừng) — không được động tới |
| Workspace | `/home` ext4, 863 GB trống |

## Quyết định của người dùng

| Ngày | Chủ đề | Quyết định | Ảnh hưởng |
|---|---|---|---|
| 2026-12-05 | Web port | **8080 / 8443** mặc định; WooDev chạy song song nginx/MariaDB trên host, không đụng tới chúng | ADR-016 Accepted; ONB-02 |
| 2026-12-05 | Domain suffix | **`.localhost` mặc định**; `.test` là tùy chọn (có hosts helper). Thay đổi so với yêu cầu gốc §F05 (`.test`) — đã được người dùng chấp thuận | ADR-009 Revised; SPK-05, DNS-01, ONB-04, SITE-01, SPK-06; R3, R19 |
| 2026-12-05 | Ownership fallback | Nếu SPK-01 thất bại: **dừng và hỏi người dùng**, không tự chuyển `shared-uid` | ADR-004; SPK-01 |
| 2026-12-05 | Merge policy | Agent **tự merge `--ff-only`** vào `main` khi đạt DoD; review chéo cuối mỗi phase | AGENTS.md §4 |

## Open questions

_(Không có câu hỏi mở. Agent thêm câu hỏi mới vào đây kèm đề xuất mặc định.)_

## Needs human

Việc agent không được tự làm (sudo, Windows admin, reboot, xác nhận bằng browser Windows). Người dùng làm xong thì đánh dấu Done.

| Ngày | Task | Việc cần làm | Script/hướng dẫn | Trạng thái |
|---|---|---|---|---|
| 2026-12-05 | SPK-05 | Mở `http://shop.localhost:<port>` từ Chrome/Edge/Firefox trên Windows (NAT/mirrored) và chạy thử script PowerShell elevated nếu dùng tùy chọn `.test` | `spikes/SPK-05/windows-hosts-helper.ps1` | Pending |
| 2026-12-05 | SPK-06 | Cài Local CA vào trust store Windows (`certutil.exe -user -addstore Root`) và kiểm tra biểu tượng khóa xanh trên Chrome/Edge với `https://demo.localhost:8443` | `spikes/SPK-06/trust-helpers.md` | Pending |
| 2026-12-05 | FND-01 | Cài `make` và `gcc` trên AlmaLinux host (`sudo dnf install -y make gcc`) để chạy `make` và `go test -race` trực tiếp trên host (tạm thời dùng `scripts/ci-local.sh`) | `sudo dnf install -y make gcc` | Pending |
| 2026-12-05 | ONB-06 | Chạy `woodev autostart install`, `wsl --shutdown` từ Windows PowerShell rồi kiểm tra `systemctl --user status woodev.service` và `woodev status` tự khởi động lại | `docs/evidence/ONB-06.md` | Pending |

## Handoffs

| Ngày | Từ → Đến | Task | Yêu cầu | Trạng thái |
|---|---|---|---|---|

## Nhật ký

| Ngày | Task | Kết quả | Bằng chứng |
|---|---|---|---|
| 2026-12-05 | Planning | Tạo plan.md, tasks.md, risks.md, decisions.md, progress.md | docs/ |
| 2026-12-05 | Planning | Người dùng chốt 4 quyết định (port, domain, ownership fallback, merge); cập nhật AGENTS.md, plan.md, decisions.md (ADR-004/009/016), tasks.md (SPK-01/05/06, ONB-02/04, SITE-01, DNS-01), risks.md (R3, thêm R19) | Mục "Quyết định của người dùng" |
| 2026-12-05 | ENV-01 | Done (gemini): git init main + .gitignore + scripts/dev-setup.sh (Go 1.27.4, templ v0.3.1118, tailwindcss v4.3.5, golangci-lint v2.15.0, Playwright 1.65.2) | docs/evidence/ENV-01.md |
| 2026-12-05 | DOC-01 | Done (gemini): requirements.md (FR/NFR), features.md, user-flows.md (6 flows + ≥2 failure paths/flow) | docs/evidence/DOC-01.md |
| 2026-12-05 | DOC-03 | Done (gemini): design-system.md, wireframes.md, ui-contracts.md (5 states/screen, HTMX/SSE) | docs/evidence/DOC-03.md |
| 2026-12-05 | SPK-01 | Done (gemini): ADR-004 Accepted trên AlmaLinux 9.8 WSL2 ext4; chốt FS_CHMOD_DIR=0775, gói acl trong RT-01, fix-permissions 2 phía & container unlock trước SafeRemoveAll | docs/evidence/SPK-01.md |
| 2026-12-05 | SPK-02 | Done (gemini): ADR-005 Accepted — Unix socket 0660 (101:101), numeric UID OK, OPcache validate_permission chặn đọc chéo, USR2 Engine API 0 dropped reqs, 10 pool ondemand idle 10.45 MiB | docs/evidence/SPK-02.md |
| 2026-12-05 | SPK-05 | Done (gemini): ADR-009 Accepted — xác nhận R19 (libcurl 8.14.1), chốt mu-plugin CURLOPT_CONNECT_TO, dual-stack 127.0.0.1+[::1], dynamic alias giữ --alias nginx; thêm Needs human cho Windows browser | docs/evidence/SPK-05.md |
| 2026-12-05 | SPK-07 | Done (gemini): ADR-003 & ADR-008 Accepted — selective recreate php83 1.59s, nginx 1.67s (HTTP downtime 405ms), không recreate service khác, MariaDB volume & label isolation PASS | docs/evidence/SPK-07.md |
| 2026-12-05 | SPK-04 | Done (gemini): ADR-010 Accepted & R14 Closed — chốt valkey/valkey:8-alpine (5.22 MiB), ACL giữ +select + key prefix ~<slug>:*, FLUSHDB cô lập, ACL LOAD động 0 restart | docs/evidence/SPK-04.md |
| 2026-12-05 | SPK-06 | Done (gemini): ADR-014 Accepted — Go ECDSA P-256 CA + cert 397d, PHP container strict TLSv1.3 loopback PASS (.localhost & .test), certutil.exe khả dụng từ WSL2; thêm Needs human kiểm tra browser Windows | docs/evidence/SPK-06.md |
| 2026-12-05 | SPK-08 | Done (gemini): ADR-015 Accepted — Debian php:8.3-fpm + mlocati, Engine API /build stream cold 3m43s, warm 127ms, size 1.09GB, đủ 12 ext + WP-CLI/Composer/msmtp/acl | docs/evidence/SPK-08.md |
| 2026-12-05 | SPK-03 | Done (gemini): ADR-011 Accepted — Xdebug 3 không đổi được per-pool (MINIT), debug+develop giảm -56.2% req/s WP homepage (30.1 vs 68.7 req/s) → chốt profile -debug riêng | docs/evidence/SPK-03.md |
| 2026-12-05 | SPK-09 | Done (gemini): Engine API TTY exec PASS (prompt sạch không cần /etc/passwd, resize 40x120, Ctrl-C 201ms, wp plugin list OK, 0 leak); phát hiện phải truyền User "<uid>:<uid>" tránh gid=0 | docs/evidence/SPK-09.md |
| 2026-12-05 | SPK-10 | Done (gemini): Stream 1.0 GiB MariaDB utf8mb4 qua exec (0 file copy): import 63.3 MiB/s (16.19s), export+gzip 113.4 MiB/s (9.03s), broken SQL cô lập 100%, atomic RENAME TABLE swap PASS | docs/evidence/SPK-10.md |
| 2026-12-05 | SPK-11 | Done (gemini): Shared LEMP 1/5/10 WP sites = 178.7 / 358.6 / 508.5 MiB (5 containers) vs 10 isolated stacks = 1,054.1 MiB (30 containers) — tiết kiệm >51.8% RAM, 6× container | docs/evidence/SPK-11.md |
| 2026-12-05 | DOC-02 | Done (gemini): architecture.md, data-model.md (11 bảng ERD), security.md (12 STRIDE threats map tới task); toàn bộ 17/17 ADR chuyển sang Accepted | docs/evidence/DOC-02.md |
| 2026-12-05 | DOC-04 | Done (gemini): contracts/api.md, htmx.md, lifecycle.md, testing/test-strategy.md, acceptance-tests.md (đủ 17/17 AT-01..AT-17); 36 docs files 0 broken links — **Phase P0 Done** | docs/evidence/DOC-04.md |
| 2026-12-05 | FND-01 | Done (gemini): go.mod, 25 internal packages, vendored htmx/xterm/lucide sprite (48 icons), Tailwind v4 CSS, depguard + import-graph test, reproducible build assets=8234d19eb827 | docs/evidence/FND-01.md |
| 2026-12-05 | FND-02 | Done (gemini): internal/core (Paths precedence, dual slog + secret redaction, typed errors HTTP/CLI mapping) + fix .gitignore cmd/woodev | docs/evidence/FND-02.md |
| 2026-12-05 | FND-03 | Done (gemini): internal/fsutil (SafeJoin, AtomicWrite + crash test, SafeRemoveAll + mount boundary, POSIX ACL) & internal/execx (no-shell, timeout) | docs/evidence/FND-03.md |
| 2026-12-05 | FND-04 | Done (gemini): internal/store (modernc sqlite WAL 0600, 1 writer + 4 readers, schema v1 11 bảng, pre-migration backup, corrupt DB detection) | docs/evidence/FND-04.md |
| 2026-12-05 | FND-05 | Done (gemini): internal/events (typed pub/sub bus, slow subscriber non-blocking + drop warn, concurrent tests) | docs/evidence/FND-05.md |
| 2026-12-05 | FND-06 | Done (gemini): internal/jobs core (worker pool, SQLite persist, weighted %, 64 KiB output cap, SSE JobUpdated, reverse Undo & failed_rollback) | docs/evidence/FND-06.md |
| 2026-12-05 | FND-07 | Done (gemini): internal/jobs LockManager (stack→runtime→site, 50 random jobs 0 deadlock) & RecoverOnStartup (subprocess SIGKILL resume + rollback PASS) | docs/evidence/FND-07.md |
| 2026-12-05 | FND-08 | Done (gemini): internal/docker Engine socket API + ComposeRunner (label dev.woodev.managed=true, no prune, Docker 29.9.1 / Compose v5.6.0 integration PASS 11.06s) | docs/evidence/FND-08.md |
| 2026-12-05 | FND-09 | Done (gemini): internal/web localhost server + ADR-013 middleware (Host allowlist 421, Origin/WS 403, CSRF 403, HttpOnly session, /auth?token=), 16/16 tests PASS | docs/evidence/FND-09.md |
| 2026-12-05 | FND-13 | Done (gemini): internal/platform detect AlmaLinux 9.8, WSL2 nat, Docker 29.9.1, Compose v5.6.0, ext4+ACL, ports 80/3306 busy (real host integration PASS 0.09s) | docs/evidence/FND-13.md |
| 2026-12-05 | FND-10 | Done (gemini): templ design system + AppShell + woodev.js + /_components showcase; Playwright Light/Dark/A11y PASS (0 console errors, 0 failed reqs, 0 a11y issues) | docs/evidence/FND-10.md |
| 2026-12-05 | FND-11 | Done (gemini): SSE /events (topic/job filter, 15s heartbeat, clean teardown), JobProgress + Activity drawer live sync, signed session surviving daemon restart; HTTP multi-client & Playwright 2-tab + restart reconnect PASS | docs/evidence/FND-11.md |
| 2026-12-05 | FND-12 | Done (gemini): Unix socket 0600 /api/v1, single-instance flock with PID conflict (exit 4), Daemon composition root, CLI `woodev serve|version|status|open` + auto-start — **Phase P1 Done (13/13)** | docs/evidence/FND-12.md |
| 2026-12-05 | STK-01 | Done (gemini): `docs/contracts/stack.md`, `stack.Spec` + deterministic `Render()` + SHA-256 hash; 4 golden configs validated with real `docker compose config --quiet` (Compose v5.6.0) PASS | docs/evidence/STK-01.md |
| 2026-12-05 | STK-02 | Done (gemini): `stack.Manager` lifecycle jobs (`stack/service start|stop|restart`), canonical locks, failure log tail capture, fixed `php-fpm -F` & `jobs.Engine` `ranUndo==0` status; real 5-container Docker integration PASS (15.52s) | docs/evidence/STK-02.md |
| 2026-12-05 | STK-03 | Done (gemini): `stack.Watcher` + pure health reducers (`ServiceStatus`, `ReduceStackHealth`), SSE `ServiceStatusChanged`, auto-reconnect; real external `docker stop` detected in 5ms (`stopped (unexpected)`) PASS | docs/evidence/STK-03.md |
| 2026-12-05 | ONB-01 | Done (gemini): 9 preflight checks (`internal/platform/preflight.go`), `GET /api/v1/doctor`, `woodev doctor [--json]`; verified on real AlmaLinux 9.8 host (0 blockers, port 80/3306 warn) | docs/evidence/ONB-01.md |
| 2026-12-05 | ONB-02 | Done (gemini): `platform.SuggestPorts` (8080/8443/8025/8081/7070 + non-colliding fallback), `CheckPortsBeforeStart` race guard wired into `stack.Manager.StartStack`; real loopback collision tests PASS | docs/evidence/ONB-02.md |
| 2026-12-05 | ONB-03 | Done (gemini): `internal/settings` typed Config + SQLite store + idempotent `InitWorkspace` (0700/0750 perms, real ACL probe, `/mnt/*` rejected, existing secrets & user files preserved) | docs/evidence/ONB-03.md |
| 2026-12-05 | STK-04 | Done (gemini): `/services` UI + ImpactAnalysisDialog listing affected sites + live SSE JobProgress; Playwright E2E + Light/Dark/Impact screenshots PASS (0 console errors, 0 failed reqs) | docs/evidence/STK-04.md |
| 2026-12-05 | ONB-04 | Done (gemini): `/onboarding` wizard UI + preflight checks + blocker guard + mid-job refresh persistence + `/sites` empty state; Playwright E2E + Light/Dark screenshots PASS | docs/evidence/ONB-04.md |
| 2026-12-05 | ONB-05 | Done (gemini): `/api/v1/{init,services,stack/*,services/*}` + CLI `woodev init|start|stop|restart|status` sharing UI services; real binary CLI E2E PASS (0.71s) | docs/evidence/ONB-05.md |
| 2026-12-05 | ONB-06 | Done (gemini): `Daemon.ReconcileOnStartup` (compose hash drift sync + AutoStart guard), user-level systemd unit `~/.config/systemd/user/woodev.service` + `woodev autostart`; reboot checklist logged in Needs human | docs/evidence/ONB-06.md |
| 2026-12-05 | SET-01 | Done (gemini): `/settings` MVP (read-only workspace/backups & site-locked ports, restart impact confirmation modal, diagnostics copy, toast surface fix); Playwright Light/Dark PASS — **Phase P2 Done (11/11)** | docs/evidence/SET-01.md |
| 2026-12-05 | SITE-01 | Done (gemini): `docs/contracts/site.md`, `site.Site` aggregate, slug/domain/kind validators, transactional SQLite allocator (20 concurrent allocs unique, 5-way race 1 ok / 4 conflict) | docs/evidence/SITE-01.md |
| 2026-12-05 | SITE-02 | Done (gemini): `site.CanTransition`, `site.ComputeStatusView` (separated `Lifecycle` vs `SiteHealth` vs `DependencyWarning`), canonical `site.Step*` constants, updated `docs/contracts/lifecycle.md` | docs/evidence/SITE-02.md |
| 2026-12-05 | FS-01 | Done (gemini): `site.PrepareSiteDir` (unmanaged refusal, `0751` traverse, ADR-004 ACLs, preserved `custom.conf`/`custom.ini`), 2-sided `FixPermissions`, `UnlockAndRemoveSiteDir`; real `php:8.3-fpm` isolation & symlink safety PASS (0.92s) | docs/evidence/FS-01.md |
| 2026-12-05 | RT-01 | Done (gemini): embedded PHP 8.3 Dockerfile + entrypoint user/CA/Xdebug sync + msmtp + OPcache hardening; real image `woodev/php-8.3:7ecf98897ae6` built & verified all 12 extensions + WP-CLI/Composer/msmtp/acl + offline cache skip (0.66s) | docs/evidence/RT-01.md |
| 2026-12-05 | RT-02 | Done (gemini): `runtime.RenderPool` + `ParseCustomINI` (syntax line errors + isolation guard) + 2 golden configs; real `php-fpm -t` PASS inside `woodev/php-8.3:7ecf98897ae6` (0.50s) | docs/evidence/RT-02.md |
| 2026-12-05 | RT-03 | Done (gemini): `runtime.PoolManager` (`ApplyPool`/`RemovePool`, per-runtime mutex, live user sync, `php-fpm -t`, `USR2` Engine API reload, socket probe, byte-for-byte rollback); real FPM container test PASS (1.57s) | docs/evidence/RT-03.md |
| 2026-12-05 | WEB-01 | Done (gemini): `webserver.RenderVhost` (active HTTP/HTTPS + disabled 503 + `.git`/`wp-config.php` deny + per-site logs + `custom.conf` include) + 3 golden configs; real `nginx -t` PASS (0.46s) | docs/evidence/WEB-01.md |
| 2026-12-05 | WEB-02 | Done (gemini): `webserver.Manager` (`ApplyVhost`/`RemoveVhost`, `nginx -t`, `nginx -s reload`, live HTTP probe, broken `custom.conf` rollback); real `nginx:1.27-alpine` + ADR-004 ACL test PASS (1.85s) | docs/evidence/WEB-02.md |
| 2026-12-05 | DNS-01 | Done (gemini): `dns.Manager.SyncNginxAliases` (preserves `--alias nginx`), managed `woodev-loopback.php` mu-plugin, `# woodev begin/end` hosts block editor + PowerShell helper + `woodev hosts`; real PHP→Nginx cURL PASS (1.57s) | docs/evidence/DNS-01.md |
| 2026-12-05 | DB-01 | Done (gemini): `database.Manager` (`ProvisionSiteDB` idempotent `utf8mb4`, `DropSiteDB` strict `^wp_`/`^u_` guard, `ExportSQLGzip`, `MYSQL_PWD` from secret file); real `mariadb:11.4` isolation & drop PASS (8.07s) | docs/evidence/DB-01.md |
| 2026-12-05 | MAIL-01 | Done (gemini): Fixed `msmtprc` (`account default`, `auto_from off`, RFC 5321 envelope `From`), added `stack.MailpitClient`/`MailpitURL` & Services Open UI link; real `php mail()` → Mailpit `/api/v1/messages` PASS (13.21s) | docs/evidence/MAIL-01.md |
| 2026-12-05 | SITE-03 | Done (gemini): `site.Orchestrator` (`site.create` with canonical `R(stack)->R(rt)->W(site)` locks, full reverse `Undo`, `RecoverOnStartup` resume/rollback, `/api/v1/sites` + `POST /sites`); 7-step rollback matrix + 3 concurrent real-stack sites PASS (13.28s) | docs/evidence/SITE-03.md |
| 2026-12-05 | WP-01 | Done (gemini): `wordpress.Installer` (atomic cached `cache/wp/<ver>/wordpress.zip`, offline reuse, ZipSlip guard, `woodev-loopback.php`, non-root `wp config create`/`wp core install`); real WP homepage 200 + admin login 302 + Mailpit reset email + ADR-004 host-edit PASS (12.15s) | docs/evidence/WP-01.md |
| 2026-12-05 | WP-02 | Done (gemini): WooCommerce install/activate + wizard skip + `WC_Install::create_pages()`, `GetWPConfig`/`SetWPConfig` strictly via `wp config set` + `/api/v1/sites/{slug}/wp-config` + ACL mask fix on `tmp/.wp-cli`; real Woo `/shop/` 200 & toggle PASS (30.08s) | docs/evidence/WP-02.md |
| 2026-12-05 | SITE-07 | Done (gemini): `site.disable` (503 disabled vhost + remove FPM pool, preserving files/DB) & `site.enable` (restore pool + active vhost + health probe) with full Undo & API/HTMX routes; real 5-container stack PASS (9.99s) | docs/evidence/SITE-07.md |
| 2026-12-05 | SITE-08 | Done (gemini): `site.delete` (pre-delete `.sql.gz` export, vhost/alias/pool/DB drop, non-following symlink unlinker, container-assisted 0700 unlock + `SafeRemoveAll`, allocation release); real stack safety test PASS (13.88s) | docs/evidence/SITE-08.md |
| 2026-12-05 | SITE-10 | Done (gemini): `site.StatusAggregator` (lifecycle + pool existence + 10s cached light HTTP probe + shared stack dependencies, live SSE updates & `Daemon.Status` `Degraded` counts); MariaDB-stop separation tests PASS | docs/evidence/SITE-10.md |
| 2026-12-05 | SITE-04 | Done (gemini): `/sites/new` Create Website form (`site_create.templ`, live auto-slugify + HTMX `/sites/validate`, 422 inline field errors, non-blocking `JobProgress` → Ready summary box + one-time password reveal/copy + rollback error banner); Playwright Light/Dark/Success PASS (2.85s) | docs/evidence/SITE-04.md |
| 2026-12-05 | SITE-05 | Done (gemini): `/sites` Websites list DataTable (`sites_list.templ`, search `/`, status/PHP filters, sort, separated status + DB degraded warning, quick actions, `ConfirmDestructive` delete modal, SSE refresh); Playwright 0/1/20 sites Light/Dark PASS (4.20s) | docs/evidence/SITE-05.md |
| 2026-12-05 | SITE-06 | Done (gemini): `/sites/{slug}` Site Details Overview (`site_detail.templ`, audit-logged HTMX secret reveal, live `WP_DEBUG`/`WP_ENVIRONMENT_TYPE` `wp config set` toggles, `Fix Permissions`, Mailpit link, honest v1.0 tabs); Playwright Light/Dark PASS (1.80s) | docs/evidence/SITE-06.md |
| 2026-12-05 | SITE-09 | Done (gemini): `platform.BuildFolderCommand`/`BuildIDECommand`/`BuildBrowserCommand`/`WSLUNCPath` (shell-free args, injection guard, missing-tool copy-path fallback) wired into Site Details Folder/IDE actions; CI PASS | docs/evidence/SITE-09.md |
| 2026-12-05 | E2E-01 | Done (gemini): Full-stack Playwright harness (`e2e/`, isolated daemon & `WOODEV_PROJECT_NAME`, onboarding PHP image build step): Onboarding → Services → WP → Overview/WP_DEBUG → Disable 503/Enable 200 → Delete+SQL dump → Woo `/shop/` 200 PASS (47.6s); **Phase P3 100% Done (21/21)** | docs/evidence/E2E-01.md |
| 2026-12-05 | LOG-01 | Done (gemini): `logs.Service` (per-site/service/daemon registry, path-traversal guard, `TailFile` rotate/truncate + rate-limit, Docker log follow, server-side level/query filter, `/logs/{sources,stream,download}` & `/api/v1/logs/*`); rotate + Docker follow PASS (2.96s) | docs/evidence/LOG-01.md |
| 2026-12-05 | LOG-02 | Done (gemini): Reusable `components.LogViewer` + SSE JS controller wired into Site Logs tab, Services `Logs` button, and Global Bottom Drawer (`/logs/drawer`); Playwright realtime PHP Fatal error + level filter + Light/Dark PASS (1.84s) | docs/evidence/LOG-02.md |
| 2026-12-05 | LOG-03 | Done (gemini): Dedicated `/jobs` Activity page + `Engine.{Retry,Resume,Rollback}` + `JobProgress` action buttons; Playwright retry-failed-job Light/Dark PASS (1.52s) | docs/evidence/LOG-03.md |
| 2026-12-05 | TERM-01 | Done (gemini): `terminal.Service` + `WS /terminal/site/{slug}` (`coder/websocket`, strict Origin+session check, `User: "<uid>:<uid>"`, `WorkingDir`, `PS1`, JSON resize, idle timeout, 0 leaked bash processes); real Docker WS PASS (1.89s) | docs/evidence/TERM-01.md |
| 2026-12-05 | TERM-02 | Done (gemini): Multi-tab xterm.js Bottom Drawer UI + Site Details `Terminal`/`WP-CLI` buttons, WP-CLI hints, FitAddon resize, Ctrl+Shift+C/V copy/paste, Light/Dark theme sync; real WP Playwright (`wp option get home`) PASS (20.67s, 0 leaked bash procs) | docs/evidence/TERM-02.md |
| 2026-12-05 | CLI-01 | Done (gemini): `woodev site list|info|create|enable|disable|delete`, non-root `woodev wp <slug> -- <args>` (`UID:UID`, auto-TTY), `woodev logs [slug|service] [-f|--list|--json]`; real-binary full-stack integration PASS (16.23s) | docs/evidence/CLI-01.md |
| 2026-12-05 | REL-01 | Done (gemini): 10-scenario real-stack MVP failure suite PASS (37.85s); caught & fixed missing `sites/<slug>/conf/php/custom.ini` load in `Orchestrator.ApplyPool`; manual WSL reboot checklist documented | docs/evidence/REL-01.md |
| 2026-12-05 | REL-02 | Done (gemini): `v0.1.0` MVP release — reproducible `linux/amd64` (18M) & `linux/arm64` (17M) builds + `SHA256SUMS`, zero-sudo `scripts/install.sh` verified with `woodev doctor`, `README.md`, `CHANGELOG.md`, threat-model sign-off (P0–P4 100% DONE!) | docs/evidence/REL-02.md |
| 2026-12-05 | RT-10 | Done (gemini): `runtime.Manager` (SPK-08 catalog 8.1..8.4, per-runtime idle sockets, `ImpactAnalysis`, `Install`/`Remove`/`SetDefault`, `/api/v1/runtimes`); real 2-runtime (`php-8.3` + `php-8.2`) integration PASS (215s, cached locally) | docs/evidence/RT-10.md |
| 2026-12-05 | RT-11 | Done (gemini): `Orchestrator.SwitchRuntime` (canonical alphabetical runtime locks, 5-step zero-data-loss pipeline + auto-rollback on probe failure, `PATCH /api/v1/sites/{slug}/runtime`); real `8.3 -> 8.2 -> 8.3` neighbor-isolation integration PASS (20.02s) | docs/evidence/RT-11.md |
| 2026-12-05 | RT-12 | Done (gemini): Migration `002_site_php_settings.sql`, runtime-level OPcache/PM/extension toggles (`PHP_INI_SCAN_DIR`), site-level pool limits + `pm=dynamic` + `slowlog` ready, `/api/v1/runtimes/{id}/settings` & `/api/v1/sites/{slug}/php-settings`; live PHP-FPM integration PASS (11.51s) | docs/evidence/RT-12.md |
| 2026-12-05 | RT-13 | Done (gemini): `/runtimes` page (installed table, catalog 8.1..8.4, shared impact banner, Runtime-Level settings, blocked/allowed Remove modal) + Site PHP tab (version switcher + Site-Level pool limits + slowlog toggle); Playwright + 4 Light/Dark screenshots PASS (2.46s) | docs/evidence/RT-13.md |
| 2026-12-05 | RT-14 | Done (gemini): Registered `site:<slug>:php-slow` in `logs.Service`, pre-created `0644` host-owned `php-slow.log`, added `cap_add: [SYS_PTRACE]` for FPM master trace capture; real `sleep(2)` slowlog trace capture & stream PASS (16.54s) | docs/evidence/RT-14.md |
| 2026-12-05 | CLI-02 | Done (gemini): `woodev php list|install|remove|default|set` + non-root `woodev php <slug> -- <args>` (`UID:UID`, auto-TTY); real-binary integration PASS (16.03s) — **P5 Multi-PHP Runtimes 100% DONE!** | docs/evidence/CLI-02.md |
| 2026-12-05 | DB-10 | Done (gemini): O(1)-memory streaming `StreamExportSQLGzip` + atomic `ExportSQLGzipToFile` + `GET/POST /sites/{slug}/db/export`; real MariaDB export + cancel cleanup PASS (4.62s) | docs/evidence/DB-10.md |
| 2026-12-05 | DB-11 | Done (gemini): Safe SQL Import (`ImportSQLSafe`: mandatory pre-import backup, `wp_imp_*` staging, atomic `RENAME TABLE` swap + VIEW fallback, `--default-character-set=utf8mb4`, optional non-root WP-CLI search-replace); real broken-SQL/utf8mb4/VIEW integration PASS (10.01s) | docs/evidence/DB-11.md |
| 2026-12-05 | DB-12 | Done (gemini): `DBStats` (`information_schema`), `ResetSiteDB` (pre-reset safety backup + typed slug confirm), `SiteDBInfo`, `SetPublishMariaDBPort` (`127.0.0.1:<port>` + MariaDB recreate); real MariaDB stats/reset PASS (7.15s) | docs/evidence/DB-12.md |
| 2026-12-05 | DB-13 | Done (gemini): On-demand localhost Adminer (`AdminerURL` prefilling server/user/db with zero password in URL, 30m `AdminerIdleController`, `POST /sites/{slug}/db/adminer` & `/stack/adminer/stop`); unit & CI PASS | docs/evidence/DB-13.md |
| 2026-12-05 | DB-14 | Done (gemini): Site Database tab UI (stats, connection info, on-demand Adminer, streaming export, safe import + search-replace, host port publish, typed-slug Reset DB); Playwright + Light/Dark screenshots PASS (1.50s) | docs/evidence/DB-14.md |
| 2026-12-05 | RDS-01 | Done (gemini): `internal/cache/valkey.go` (`RenderACLFile`, `SyncACLs` live `ACL LOAD` without restart, `FlushSiteDB`, `SiteDBStats`, `valkey_admin_password` seeded on init); real Valkey 8 ACL isolation integration PASS (1.57s) | docs/evidence/RDS-01.md |
| 2026-12-05 | RDS-02 | Done (gemini): `Repository.SetRedisEnabled`, `Daemon.EnableSiteRedis`/`DisableSiteRedis`/`FlushSiteRedis`/`GetSiteRedisStats`, Site Database tab Redis Object Cache card + endpoints | docs/evidence/RDS-02.md |
| 2026-12-05 | RDS-03 | Done (gemini): Real 2-WP-site full-stack cache isolation integration (`TestRedisObjectCacheAndCrossSiteFlushIsolation`) verifying panel FLUSHDB and `wp cache flush` on site A never affect site B PASS (45.14s) | docs/evidence/RDS-03.md |
| 2026-12-05 | WP-10 | Done (gemini): Reversible WP Tools & Recovery (`ClearSiteCaches`, `DisableSitePlugins`/`RestoreSitePlugins`, `SwitchSiteDefaultTheme`/`RestoreSitePreviousTheme`, `ResetSiteWPAdminPassword` with pre-reset SQL safety backup + secret sync), non-root `woodev composer`, Site Overview card + Playwright Light/Dark PASS (7.42s) + real full-stack WP+Composer integration PASS (60.76s). **Phase P6 100% DONE!** | docs/evidence/WP-10.md |
| 2026-12-05 | BKP-01..04 | Done (gemini): `.woodev.tar.gz` archive format + `manifest.json` contract (`docs/contracts/lifecycle.md` §4), `internal/backup` (verify, tamper/TarSlip rejection, external mount exclusion, cancel-safe atomic creation, retention & manifest-verified delete), `Daemon.CreateSiteBackup`/`RestoreBackup`; mandatory round-trip backup→mutate→restore→compare + restore-to-new-site integration PASS (30.03s) | docs/evidence/BKP-01.md |
| 2026-12-05 | BKP-05 | Done (gemini): `/backups` Web UI (filter, Create Backup, Verify, dual-mode Restore modal, Delete modal), `/api/v1/backups/*`, `woodev backup list|create|verify|restore|delete`; Playwright Light/Dark screenshots inspected PASS (2.11s) | docs/evidence/BKP-05.md |
| 2026-12-05 | SITE-20..22 | Done (gemini): Site Clone (`Daemon.CloneSite`, CLI `woodev site clone`, UI), Site Edit (`Daemon.EditSite` with pre-domain backup + search-replace + vhost/alias reload), Blank PHP no-DB & generic PHP Nginx vhost (`SkipDB`, `GenericPHP`); real full-stack integration PASS (28.14s). **Phase P7 100% DONE!** | docs/evidence/SITE-20.md |
| 2026-12-05 | MNT-01..03 | Done (gemini): `internal/mounts` (path validation, forbidden roots, multi-site sharing, reversible POSIX ACLs, `ActiveExternalMountSpecs` with `MountInNginx`), `Daemon.AttachSiteMount`/`DetachSiteMount`, Site Mounts tab UI + Playwright Light/Dark PASS (1.98s) + real-stack 2-site sharing & missing-source safety integration PASS (20.27s) | docs/evidence/MNT-01.md |
| 2026-12-05 | TLS-01..03 | Done (gemini): Pure-Go ECDSA P-256 Local Root CA (`state/ca`, `0600` key) & 825d SAN leaf certs (`internal/tls`), `Daemon.ToggleSiteHTTPS` (Nginx TLS vhost + optional 301 redirect + WP URLs & `FORCE_SSL_ADMIN`), zero-sudo Linux/WSL2/Firefox trust helpers + downloadable `rootCA.crt`; strict TLS real-stack integration PASS (16.66s) | docs/evidence/TLS-01.md |
| 2026-12-05 | XDB-01, NET-01, SET-02 | Done (gemini): Xdebug ADR-011 dedicated `-debug` profile + real DBGp TCP handshake integration PASS (15.57s), LAN access `0.0.0.0` opt-in with restart modal (panel strictly `127.0.0.1`), full Settings (`default_ide`, `default_site_kind`, `retention_count`, redacted `.tar.gz` diagnostics bundle). **Phase P8 100% DONE!** | docs/evidence/XDB-01.md |
| 2026-12-05 | HRD-01..04 | Done (gemini): Drift detection & repair (`DetectDrift`/`RepairDrift`), Service recovery alerts (`DetectServiceRecoveryAlerts`), sparse CPU/RAM stats (`SampleServiceStats`), safe Port Change Migration (`MigratePorts` with pre-migrate DB backups + WP search-replace + Nginx recreate) + gzip CRC32 backup verify hardening; real-stack integration PASS (39.08s) | docs/evidence/HRD-01.md |
| 2026-12-05 | HRD-05..07 | Done (gemini): Full mandatory scenarios matrix (16/17 automated PASS + WSL2 reboot manual checklist), Playwright UX review pass across all 7 routes × Light/Dark (0 console/HTTP errors, Services dark-mode polish + Settings copy fix), real-stack benchmarks published (`docs/testing/benchmarks.md`: 131.76 MiB idle, 139.36 MiB @ 5 sites, p50 66.82 ms) | docs/evidence/HRD-05.md |
| 2026-12-05 | REL-10 | Done (gemini): **WooDev `v1.0.0` GA Release** — Plan §11 sign-off, v0.1→v1.0 SQLite upgrade test (`TestUpgradeFromV01SchemaFixture` PASS), updated `README.md`/`CHANGELOG.md`, reproducible static `linux/amd64` (19M) + `linux/arm64` (18M) builds + `SHA256SUMS` + zero-sudo `install.sh` & `woodev doctor` smoke test PASS. **P0–P9 100% DONE!** | docs/evidence/REL-10.md |

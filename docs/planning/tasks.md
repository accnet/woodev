# WooDev — Tasks

> Nguồn: [plan.md](plan.md) · ADR: [decisions.md](../architecture/decisions.md) · Rủi ro: [risks.md](risks.md)
> Cập nhật lần cuối: 2026-12-05

## 0. Quy ước

- **Task ID:** `<AREA>-<NN>`. **Feature ID:** F01–F13 theo yêu cầu; `X` = cross-cutting.
- **Status:** `Todo` · `In progress` · `Blocked(<lý do>)` · `Review` · `Done`. Chỉ `Done` khi thỏa **DoD chung** dưới đây + AC của task, có bằng chứng (link log test/screenshot trong `progress.md`).
- **Size:** S (≤½ ngày) · M (≤2 ngày) · L (≤4 ngày). Task > L phải tách.
- **[contract]**: task định nghĩa interface/contract; phải merge trước khi các task phụ thuộc chạy song song.
- Phase P10+ chỉ ở mức epic; tách task chi tiết khi phase bắt đầu (tránh task mơ hồ).

**DoD chung (áp dụng mọi task implementation):** code + test liên quan chạy pass (`go test ./...`, `-race` cho package có concurrency, integration/E2E nếu task yêu cầu) · không shell interpolation · lỗi trả về typed error có thông điệp cho người dùng · thao tác phá hủy có xác nhận · docs/contract cập nhật · không placeholder/mock trong production path · `progress.md` cập nhật.

## 1. Tổng quan theo phase

| Phase | Tasks | Mục tiêu |
|---|---|---|
| P0 Discovery | ENV-01, SPK-01…11, DOC-01…04 | Kiểm chứng giả định, docs nền |
| P1 Foundation | FND-01…13 | Khung ứng dụng chạy được |
| P2 Onboarding & Stack | ONB-01…06, STK-01…04, SET-01 | Stack healthy từ máy sạch |
| P3 Site lifecycle | SITE-01…10, RT-01…03, WEB-01…02, DNS-01, DB-01, FS-01, WP-01…02, MAIL-01, E2E-01 | Tạo/quản lý site end-to-end |
| P4 Observability + MVP | LOG-01…03, TERM-01…02, CLI-01, REL-01…02 | **v0.1** |
| P5 Runtimes | RT-10…14, CLI-02 | Multi-PHP |
| P6 Data & Services | DB-10…14, RDS-01…03, WP-10 | DB tools, Redis |
| P7 Backup & Clone | BKP-01…05, SITE-20…22 | Backup/restore/clone |
| P8 Power tools | MNT-01…03, TLS-01…03, XDB-01, NET-01, SET-02 | Mounts, HTTPS, Xdebug |
| P9 Hardening | HRD-01…07, REL-10 | **v1.0** |
| P10+ | EPIC-A…L | v1.x |

## 2. Dependency graph, critical path, lanes

```mermaid
graph TD
  ENV01[ENV-01] --> SPK & FND01[FND-01]
  SPK[SPK-01..11] --> DOC02[DOC-02]
  FND01 --> FND02[FND-02] --> FND03[FND-03] & FND04[FND-04]
  FND04 --> FND05[FND-05] --> FND06[FND-06] --> FND07[FND-07]
  FND03 --> FND08[FND-08] --> FND13[FND-13]
  FND02 --> FND09[FND-09] --> FND10[FND-10] --> FND11[FND-11]
  FND06 --> FND11
  FND07 --> FND12[FND-12]
  FND13 --> ONB01[ONB-01] --> ONB02[ONB-02] --> ONB03[ONB-03]
  FND08 --> STK01[STK-01 contract] --> STK02[STK-02] --> STK03[STK-03] --> STK04[STK-04]
  ONB03 --> ONB04[ONB-04] & ONB05[ONB-05]
  STK02 --> ONB05 --> ONB06[ONB-06]
  STK01 --> SITE01[SITE-01 contract] --> SITE02[SITE-02 contract]
  STK02 --> RT01[RT-01] --> RT02[RT-02] --> RT03[RT-03]
  STK02 --> WEB01[WEB-01] --> WEB02[WEB-02] --> DNS01[DNS-01]
  STK02 --> DB01[DB-01]
  SITE01 --> FS01[FS-01]
  RT03 & WEB02 & DB01 & FS01 & SITE02 --> SITE03[SITE-03]
  SITE03 --> WP01[WP-01] --> WP02[WP-02]
  SITE02 --> SITE04[SITE-04 UI] & SITE05[SITE-05 UI]
  WP02 --> SITE07[SITE-07] & SITE08[SITE-08] & E2E01[E2E-01]
  SITE03 --> LOG01[LOG-01] --> LOG02[LOG-02]
  RT03 --> TERM01[TERM-01] --> TERM02[TERM-02]
  E2E01 & LOG02 & TERM02 --> REL01[REL-01] --> REL02[REL-02 v0.1]
```

**Critical path (MVP):** ENV-01 → SPK-01/02/07 → FND-01 → FND-02 → FND-04 → FND-05 → FND-06 → FND-08 → STK-01 → STK-02 → RT-01 → RT-02 → RT-03 → SITE-03 → WP-01 → WP-02 → E2E-01 → REL-01 → REL-02.

**Lanes song song:**

| Phase | Lane A (core/orchestration) | Lane B (docker/infra) | Lane C (web/UI) |
|---|---|---|---|
| P0 | SPK-01, SPK-02, SPK-03 | SPK-05, SPK-06, SPK-07, SPK-08 | SPK-04, SPK-09, SPK-10, SPK-11, DOC-01, DOC-03 |
| P1 | FND-04→05→06→07→12 | FND-03→08→13 | FND-09→10→11 |
| P2 | ONB-01→02→03→05→06 | STK-01→02→03 | ONB-04, STK-04, SET-01 |
| P3 | SITE-01→02→FS-01→SITE-03→WP-01→02 | RT-01→02→03 · WEB-01→02→DNS-01 · DB-01 | SITE-05, SITE-04, SITE-06, SITE-09 (theo contract SITE-02) |
| P4 | LOG-01, CLI-01 | TERM-01 | LOG-02, LOG-03, TERM-02 |

Quy tắc phối hợp: Lane C chỉ dùng contract đã merge (STK-01, SITE-01/02); không lane nào sửa `internal/jobs` hoặc `internal/store/migrations` đồng thời — migration đánh số được cấp theo thứ tự merge.

---

## P0 — Discovery & Spikes

Spike = prototype ném đi trong `spikes/<id>/` + báo cáo kết quả vào ADR tương ứng (mục Evidence). Spike không vào production code.

### ENV-01 · Chuẩn bị môi trường phát triển — S
- **Feature:** X · **Deps:** — · **Status:** Done
- **Objective:** Có thể build/test Go và chạy Docker integration trên máy dev.
- **Scope:** Cài Go stable mới nhất vào `~/.local/go` (không sudo), `git init` + `.gitignore`, cài `templ`, Tailwind standalone CLI, `golangci-lint`, Playwright (Node 22 có sẵn).
- **Implementation:** Script `scripts/dev-setup.sh` idempotent, kiểm tra checksum binary tải về.
- **AC:** `go version`, `templ version`, `tailwindcss --help`, `npx playwright --version` chạy được; repo có commit đầu chứa `plan.md` + `docs/`.
- **Tests:** chạy script 2 lần không lỗi.
- **Failure handling:** thiếu mạng → báo rõ bước lỗi, không để cài dở trong PATH.

### SPK-01 · Ownership & ACL trên bind mount (ADR-004) — M
- **Feature:** F04, F07 · **Deps:** ENV-01 · **Status:** Done
- **Objective:** Chứng minh mô hình UID site trong container + default ACL cho phép host user và PHP cùng đọc/ghi mà không 777, không sudo.
- **Scope:** ext4 trong WSL2 (AlmaLinux) + 1 Ubuntu (WSL hoặc VM). FPM container 2 pool UID 20001/20002.
- **Kịch bản đo:** WP cài plugin/upload ảnh → host sửa được; VS Code (Remote WSL) save file → PHP đọc/ghi; `git checkout`/`git stash`; `composer install` trên host; `unzip`, `cp -a`, `rsync -a` vào site; `chmod 644` làm hẹp mask?; site 1 có đọc được file site 2 không; xóa toàn bộ thư mục site từ host; `/mnt/c` bị phát hiện không hỗ trợ.
- **AC:** Báo cáo bảng pass/fail từng kịch bản; quyết định ADR-004 Accepted hoặc chuyển fallback; danh sách lệnh "fix-permissions" cần thiết.
- **Failure handling:** nếu ACL thất bại ở kịch bản chính → **dừng**, ghi kết quả vào evidence + Open questions, hỏi người dùng; không tự chuyển `shared-uid` (quyết định 2026-12-05).

### SPK-02 · Multi-pool PHP-FPM trong một container (ADR-005) — M
- **Feature:** F04 · **Deps:** ENV-01 · **Status:** Done
- **Objective:** Kiểm chứng pool per-site: `user` numeric/tên được tạo runtime, unix socket vs TCP với nginx container, `php-fpm -t` với config nháp, `USR2` reload ảnh hưởng request đang chạy, 1 pool config lỗi ảnh hưởng gì, ondemand idle memory, OPcache `validate_permission` ngăn đọc cache chéo, `open_basedir` per pool.
- **AC:** Pipeline validate→swap→reload→probe→rollback chạy được bằng script; số liệu RAM master + N pool idle; ADR-005 cập nhật.

### SPK-03 · Xdebug per-pool vs debug profile (ADR-011) — S
- **Deps:** SPK-02 · **Status:** Done · **Objective:** Xác định `xdebug.mode` có set được qua `php_admin_value`/`env[XDEBUG_MODE]` per pool không và overhead khi extension được load nhưng `mode=off`.
- **AC:** Đo req/s WP homepage: không xdebug / load + off / debug; chọn phương án ADR-011.

### SPK-04 · Redis isolation (ADR-010) — S
- **Deps:** ENV-01 · **Status:** Done · **Objective:** Redis ACL user + DB index per site với plugin Redis Object Cache (phpredis), `WP_REDIS_USERNAME/PASSWORD` hoặc dạng mảng.
- **AC:** Flush từ WP admin site A không mất key site B; `FLUSHALL` bị từ chối với user site; chốt image (Redis vs Valkey — xem R14) và ACL rule cụ thể.

### SPK-05 · Networking, domains & ports trên WSL2 (ADR-009, ADR-016) — M
- **Deps:** ENV-01 · **Status:** Done · **Objective:** Kiểm chứng từ browser Windows: port publish `127.0.0.1:8080/8443` trong WSL truy cập được qua localhost forwarding (NAT và mirrored mode); **`shop.localhost:8080` mở được không cần hosts** (Chrome, Edge, Firefox); `.test` qua Windows hosts; nginx listen cùng port với port publish; WP trong container gọi được chính nó bằng network alias; **libcurl/PHP trong container resolve `*.localhost` thế nào** (về 127.0.0.1 hay qua DNS) và phương án khắc phục (mu-plugin `CURLOPT_CONNECT_TO` vs forwarder) — WP Site Health loopback + WP-Cron phải pass; đổi alias bằng `network disconnect/connect --alias` không recreate; công cụ trên host (curl, wget) resolve `*.localhost`.
- **AC:** Ma trận kết quả; phương án loopback cho `.localhost` được chọn và chứng minh bằng Site Health pass; quy trình hosts helper Windows (PowerShell elevated) cho `.test` có script (chạy thử là việc của người dùng → Needs human).

### SPK-06 · Local CA & trust store (ADR-014) — S
- **Deps:** ENV-01 · **Status:** Done · **Objective:** CA Go sinh cert; trust trên Windows bằng `certutil.exe -user -addstore Root` từ WSL; Chrome/Edge Windows chấp nhận; Linux trust (AlmaLinux `update-ca-trust`, Ubuntu `update-ca-certificates`); `curl` trong PHP container trust CA (WP loopback HTTPS).
- **AC:** Browser hiển thị khóa xanh cho `https://demo.localhost:8443` (và `demo.test` nếu đã có hosts); xác nhận trình duyệt chấp nhận cert cho tên `*.localhost`; ghi lại bước cần quyền admin.

### SPK-07 · Compose selective recreate & mounts (ADR-003, ADR-008) — S
- **Deps:** ENV-01 · **Status:** Done · **Objective:** Với compose project có nginx + 2 php + mariadb: đổi config 1 service → `up -d` chỉ recreate service đó? Thời gian recreate PHP container + downtime nginx khi thêm bind mount; `--wait` với healthcheck; labels; volume giữ nguyên; tên project tránh đụng `saas-*`, `fulfillment-core-*`.
- **AC:** Số liệu thời gian; xác nhận không recreate service khác; ADR-003/008 cập nhật.

### SPK-08 · Build PHP images local (ADR-015) — S
- **Deps:** ENV-01 · **Status:** Done · **Objective:** Đo thời gian/kích thước build image PHP 8.x với bộ extension WP/Woo; cache layer; build qua Engine API stream progress.
- **AC:** Số liệu cold/warm build; danh sách extension chốt; quyết định base Debian vs Alpine (musl/iconv/imagick).

### SPK-09 · Terminal WebSocket ↔ docker exec — S
- **Deps:** ENV-01 · **Status:** Done · **Objective:** xterm.js ↔ WS ↔ Engine API exec attach TTY với `User: "<uid>"`, resize, Ctrl-C, đóng tab dọn exec; prompt khi UID không có trong `/etc/passwd`.
- **AC:** Demo chạy `wp plugin list` tương tác; không rò rỉ exec process sau đóng.

### SPK-10 · MariaDB import/export streaming — S
- **Deps:** ENV-01 · **Status:** Done · **Objective:** Stream dump 1 GB qua exec stdin/stdout (không copy file vào container), gzip on-the-fly, progress theo bytes, hủy giữa chừng, charset utf8mb4.
- **AC:** Throughput đo được; hủy không để DB nửa vời khi import vào DB tạm rồi swap (đánh giá khả thi).

### SPK-11 · Benchmark tài nguyên — S
- **Deps:** SPK-02 · **Status:** Done · **Objective:** RAM/CPU idle của shared stack với 1/5/10 site WP vs 10 site mỗi site 1 bộ container (baseline kiểu LocalWP/DDEV).
- **AC:** Bảng số liệu; xác nhận hoặc phản bác tiền đề tiết kiệm tài nguyên; ghi vào `risks.md`.

### DOC-01 · Product docs — M
- **Deps:** — · **Status:** Done · **Objective:** `docs/product/requirements.md` (FR/NFR có ID), `features.md` (inventory từ plan §5), `user-flows.md` (onboarding, create site, debug lỗi site, đổi PHP, backup/restore, xóa site).
- **AC:** Mỗi flow có happy path + 2 failure path; được tham chiếu bởi acceptance tests.

### DOC-02 · Architecture docs — M
- **Deps:** SPK-01, 02, 05, 07 · **Status:** Done · **Objective:** `architecture.md`, `data-model.md` (ERD: settings, runtimes, sites, site_secrets, mounts, allocations, jobs, job_steps, activity, backups), `security.md` (threat model STRIDE: browser→panel, CLI socket, docker.sock, containers→host FS, secrets at rest).
- **AC:** Mọi ADR Proposed liên quan có trạng thái mới; threat model liệt kê mitigations map tới task.

### DOC-03 · Design docs — M
- **Deps:** DOC-01 · **Status:** Done · **Objective:** `design-system.md` (tokens: màu light/dark, typography, spacing, density, button/input/table/badge/status, icon set), `wireframes.md` (ASCII/low-fi: Websites list, Site details tabs, Create form, Services, Runtimes, Backups, Settings, bottom drawer), `ui-contracts.md` (mỗi màn hình: dữ liệu, trạng thái loading/empty/error/disabled/success, actions, HTMX targets).
- **AC:** Đủ cho FND-10 và các task UI không cần hỏi lại.

### DOC-04 · Contracts & test docs — M
- **Deps:** DOC-02 · **Status:** Done · **Objective:** `contracts/api.md` (JSON API v1), `contracts/htmx.md` (quy ước partial, `HX-Trigger` events, SSE event names), `contracts/lifecycle.md` (state machine site/job, steps + undo từng operation), `testing/test-strategy.md`, `testing/acceptance-tests.md` (17 kịch bản bắt buộc → test ID).
- **AC:** Mỗi kịch bản bắt buộc trong yêu cầu §12 có test ID và phase.

---

## P1 — Foundation

### FND-01 · Repo skeleton & build pipeline — M
- **Feature:** X · **Deps:** ENV-01 · **Status:** Done
- **Objective:** Một lệnh `make build` tạo binary đơn có assets embed.
- **Scope:** `go.mod`, layout `cmd/woodev`, `internal/*` (theo plan §4.1), `web/` (templ, css input, vendored htmx/xterm/lucide), `Makefile` (generate, css, build, test, test-integration, e2e, lint), `golangci-lint` + depguard cho module boundary, script CI local.
- **AC:** `make build` → `bin/woodev` chạy `woodev version`; `make lint` bắt được import `internal/docker` từ `internal/web`.
- **Tests:** test import-graph; build reproducible (2 lần build cùng hash assets).

### FND-02 · Config paths, logging, errors — S
- **Deps:** FND-01 · **Status:** Done · **Objective:** Chuẩn hóa đường dẫn (`~/WooDev` mặc định, override bằng flag/env), `slog` JSON ra file + text ra console, typed errors (`ErrNotFound`, `ErrConflict`, `ErrValidation{Field}`, `ErrPrecondition`, `ErrExternal{Tool}`) map sang HTTP/CLI exit code.
- **AC:** Lỗi hiển thị cho người dùng có message + hint, log có `op`, `site`, `job_id`.
- **Tests:** unit cho mapping lỗi.

### FND-03 · fsutil & execx — M
- **Deps:** FND-02 · **Status:** Done · **Objective:** Primitive an toàn cho filesystem và process.
- **Implementation:** `SafeJoin(root, rel)` (chặn `..`, absolute, symlink thoát root qua `EvalSymlinks`); `AtomicWrite` (temp + fsync + rename + fsync dir); `SafeRemoveAll(root, target)` (target phải nằm trong root sau resolve, không follow symlink, không vượt mount point — kiểm tra `st_dev`); ACL helpers (get/set default ACL qua `setfacl`/`getfacl` args tách biệt hoặc xattr trực tiếp); `execx.Run(ctx, name, args...)` với timeout, capture, không shell.
- **AC:** Không API nào nhận chuỗi lệnh shell.
- **Tests:** table tests path traversal, symlink ra ngoài, bind mount trong cây (dùng tmpfs nếu có quyền, nếu không mô phỏng `st_dev`), atomic write khi crash (kill giữa chừng không để file rỗng).
- **Failure handling:** mọi lỗi kèm path tuyệt đối đã resolve.

### FND-04 · Store: SQLite + migrations — M
- **Deps:** FND-02 · **Status:** Done · **Objective:** `internal/store` với modernc sqlite, WAL, 1 writer, migration runner embed, backup trước migrate.
- **Scope:** Schema v1: `settings`, `runtimes`, `sites`, `site_secrets`, `allocations` (uid, redis_db, ports), `jobs`, `job_steps`, `activity`. File DB mode 0600.
- **AC:** Khởi động lần 2 không chạy lại migration; DB hỏng → báo lỗi rõ + gợi ý restore từ backup tự động.
- **Tests:** migration test từ DB rỗng; test concurrent read khi write; test backup file tạo ra.

### FND-05 · Events pub/sub — S
- **Deps:** FND-04 · **Status:** Done · **Objective:** Bus in-process typed (`JobUpdated`, `SiteStatusChanged`, `ServiceStatusChanged`, `LogLine`), subscriber chậm không block publisher (buffer + drop với cảnh báo).
- **Tests:** `-race`, subscriber chậm.

### FND-06 · Job engine core (ADR-007) — L
- **Deps:** FND-05 · **Status:** Done · **Objective:** Chạy operation dạng step có tiến độ, persist, cancel.
- **Implementation:** `Job{ID, Type, Target, Status, Steps}`, `Step{Name, Do, Undo, Resumable, Weight}`; worker pool; `context` cancel/timeout per step; progress % theo weight; log từng step vào `job_steps.output` (giới hạn kích thước); publish event.
- **Contracts:** `jobs.Submit(ctx, Spec) (JobID, error)`, `jobs.Cancel(id)`, `jobs.Get(id)`; contract trong `contracts/lifecycle.md`.
- **AC:** Step fail → Undo các step đã xong theo thứ tự ngược; Undo fail → job `failed_rollback` với chi tiết, không nuốt lỗi.
- **Tests:** unit với step giả: success, fail giữa, cancel, timeout, Undo lỗi; `-race`.

### FND-07 · Keyed locks & crash recovery — M
- **Deps:** FND-06 · **Status:** Done · **Objective:** Lock `stack`/`runtime:<id>`/`site:<id>` thứ tự cố định; khởi động lại → job `running` thành `interrupted` → resume hoặc rollback.
- **AC:** 2 job cùng site chạy tuần tự; job khác site chạy song song; stack-W chặn mọi job site.
- **Tests:** concurrency test 50 job ngẫu nhiên không deadlock (timeout test); test kill process giữa step (subprocess test) → recovery đúng.

### FND-08 · Docker adapter — L
- **Deps:** FND-03 · **Status:** Done · **Objective:** Interface `docker.Engine` (Ping, Version, Inspect, List by label, Events, Logs stream, Stats, Exec (attach/TTY, user, workdir, env, stdin), Build stream, Network connect/disconnect, Volume list) + `compose.Runner` (Up/Down/Ps/Config với project + file, args tách biệt).
- **AC:** Mọi list/cleanup lọc theo label `dev.woodev.managed=true` + project; không có hàm prune toàn cục.
- **Tests:** integration với Docker thật (busybox): exec user uid, stream logs, events, compose up/down trong project test ngẫu nhiên; unit với fake.
- **Failure handling:** Docker daemon không chạy / mất kết nối giữa chừng → `ErrExternal{Docker}` + reconnect events với backoff.

### FND-09 · HTTP server & security middleware (ADR-013) — M
- **Deps:** FND-02 · **Status:** Done · **Objective:** Server bind `127.0.0.1:<panel_port>`, graceful shutdown, middleware: request ID, structured log, recover, Host allowlist, Origin check (non-GET + WS), CSRF, session cookie, bootstrap token `/auth?token=`.
- **AC:** Request Host lạ → 421/403; POST không CSRF → 403; WS Origin lạ → từ chối.
- **Tests:** unit middleware table tests; test DNS-rebinding (Host: evil.com) bị chặn.

### FND-10 · Design system & layout shell — L
- **Deps:** FND-09, DOC-03 · **Status:** Done · **Objective:** templ components dùng chung: AppShell (sidebar nav 5 mục, top bar, bottom drawer), Button, IconButton, Input/Select/Toggle/Field+error, DataTable (sort/filter header, empty/loading/error), StatusBadge, Tabs, Dialog/ConfirmDestructive (gõ tên để xác nhận), Toast, ProgressBar, KeyValue, CodeBlock/CopyButton; Light/Dark/System; keyboard focus rõ.
- **AC:** Trang `/_components` (chỉ dev build) hiển thị mọi component ở mọi state; Playwright screenshot light/dark; không component nào duplicate trong module.
- **Tests:** templ render unit tests; Playwright visual smoke; a11y check cơ bản (axe).

### FND-11 · SSE & job progress UI — M
- **Deps:** FND-10, FND-06 · **Status:** Done · **Objective:** Endpoint `/events` SSE (filter theo topic), component JobProgress (step list, %, log tail, cancel), Activity drawer skeleton dùng dữ liệu job thật.
- **AC:** Job demo dev-only (sleep steps) hiển thị realtime, reconnect SSE sau khi server restart; nhiều tab không lỗi.
- **Tests:** integration HTTP SSE; Playwright xem progress.

### FND-12 · JSON API, Unix socket, CLI skeleton (ADR-006) — M
- **Deps:** FND-07 · **Status:** Done · **Objective:** `woodev serve` (single-instance `flock`), `/api/v1` trên Unix socket 0600, client Go dùng bởi CLI cobra; `woodev version|status|open`; CLI tự start daemon nếu cần.
- **AC:** Chạy `woodev serve` lần 2 → báo đã chạy + PID; CLI tương thích version check.
- **Tests:** integration CLI ↔ daemon; socket permission test.

### FND-13 · Platform detection — M
- **Deps:** FND-08 · **Status:** Done · **Objective:** Detect OS/distro, WSL (version, networking mode), SELinux mode, systemd, Docker Engine/Compose version + quyền socket, FS của workspace (ext4/drvfs) + hỗ trợ ACL, port đang LISTEN (kèm process nếu đọc được).
- **AC:** Trên máy dev hiện tại báo đúng: AlmaLinux 9.8, WSL2, Docker 29.9.1, Compose 5.6.0, port 80/3306 bận.
- **Tests:** unit với fixture `/proc`, `/etc/os-release`; integration trên máy thật.

---

## P2 — Onboarding & Shared Stack

### STK-01 · Stack spec & compose generation [contract] — M
- **Feature:** F03 · **Deps:** FND-08, SPK-07 · **Status:** Done
- **Objective:** Model desired state stack (services: nginx, php-<profile>…, mariadb, redis, mailpit; adminer optional) → render `generated/compose/compose.yaml` deterministic + hash.
- **Implementation:** network `woodev_net`, volumes `woodev_mariadb`, `woodev_redis`; labels; healthchecks; `restart: unless-stopped`; port publish theo settings; mount `workspace/sites` → `/srv/sites`, `generated/nginx` → nginx conf dir (thư mục, không file đơn); image tags pinned.
- **Contracts:** `stack.Spec`, `stack.Render(Spec) ([]byte, Hash)`.
- **AC:** Golden test; `docker compose config` validate pass; không publish MariaDB/Redis/FPM mặc định.
- **Tests:** golden files cho 4 cấu hình; validate bằng compose CLI thật.

### STK-02 · Stack lifecycle jobs — M
- **Deps:** STK-01, FND-07 · **Status:** Done · **Objective:** Job `stack.start|stop|restart`, `service.start|stop|restart <name>` dưới lock `stack`/`runtime`, chờ health (`--wait` hoặc poll), timeout.
- **AC:** Start lần 2 idempotent; stop không xóa volume; restart 1 service không recreate service khác.
- **Tests:** integration trong project test; failure: image pull lỗi, healthcheck fail → job failed với log container cuối.

### STK-03 · Observed state & health — M
- **Deps:** STK-02 · **Status:** Done · **Objective:** Watcher Docker events + inspect định kỳ → `ServiceStatus{desired, observed, health, since, lastError}`; publish SSE; phát hiện Docker daemon down/up.
- **AC:** `docker stop woodev-nginx-1` bên ngoài → UI chuyển `stopped (unexpected)` trong ≤3s; Docker daemon restart → watcher tự nối lại.
- **Tests:** integration kill container; unit state reducer.

### STK-04 · Services page — M
- **Deps:** STK-03, FND-11 · **Status:** Done · **Objective:** Trang Services: bảng service (status, health, image, ports, uptime), action start/stop/restart với **impact analysis** (danh sách site bị ảnh hưởng) trước khi xác nhận; nút stack start/stop.
- **Contracts:** `ui-contracts.md#services`.
- **AC:** Đủ state loading/empty/error/disabled; thao tác đang chạy disable nút + hiển thị job.
- **Tests:** Playwright: restart php → thấy impact dialog → job progress → healthy.

### ONB-01 · Preflight checks — M
- **Feature:** F01 · **Deps:** FND-13 · **Status:** Done · **Objective:** Danh sách check có ID, severity (blocker/warn/info), hint khắc phục: Docker tồn tại + chạy + quyền, Compose ≥ min, disk trống, workspace FS hỗ trợ ACL & không phải drvfs, ports, SELinux, systemd (autostart).
- **AC:** `woodev doctor` in bảng check; API trả JSON cho UI.
- **Tests:** unit mỗi check với fixture; integration trên máy dev (phải báo port 80 bận, warn).

### ONB-02 · Port allocation & conflict resolution — S
- **Deps:** ONB-01 · **Status:** Done · **Objective:** Đề xuất port HTTP/HTTPS/Mailpit/Adminer/panel: ưu tiên mặc định, nếu bận thì port trống kế tiếp từ danh sách ưu tiên (8080/8443…); kiểm tra lại ngay trước `up` (race).
- **AC:** Mặc định 8080/8443 (quyết định 2026-12-05); nếu bận thì đề xuất port trống kế tiếp; người dùng chỉnh được; port bị chiếm giữa chừng → job báo lỗi rõ process đang giữ.
- **Tests:** unit với listener giả; integration mở socket chiếm port rồi start stack.

### ONB-03 · Workspace init — S
- **Deps:** ONB-02, FND-04 · **Status:** Done · **Objective:** Tạo cấu trúc `~/WooDev/{sites,backups,state,generated,cache}` quyền 0700/0750 phù hợp, kiểm tra ACL thực tế (tạo file test, set default ACL), ghi settings.
- **AC:** Chạy lại idempotent; workspace đã có dữ liệu không bị ghi đè; từ chối workspace trên `/mnt/*` với giải thích.

### ONB-04 · First-run wizard UI — M
- **Deps:** ONB-03, FND-11 · **Status:** Done · **Objective:** Màn hình first-run: kết quả preflight, chọn workspace, ports (mặc định 8080/8443), domain suffix (mặc định `.localhost`, tùy chọn `.test`), PHP mặc định → submit chạy job "Initialize stack" (build image, up, health) với progress.
- **AC:** Blocker chặn tiếp tục kèm hint; refresh giữa chừng thấy job đang chạy; xong chuyển tới Websites (empty state có CTA tạo site).
- **Tests:** Playwright full onboarding trên project test.

### ONB-05 · CLI init/start/stop/status — S
- **Deps:** ONB-03, STK-02, FND-12 · **Status:** Done · **Objective:** `woodev init` (non-interactive flags + interactive), `woodev start|stop`, `woodev status` (stack + sites summary), dùng chung service với UI.
- **Tests:** integration CLI end-to-end trên project test.

### ONB-06 · Startup reconcile & autostart — M
- **Deps:** ONB-05, STK-03 · **Status:** Done · **Objective:** Khi daemon khởi động: recovery job (FND-07), so artifact hash, đảm bảo stack theo setting auto-start, cài/gỡ systemd user unit `woodev.service` (WSL có systemd).
- **AC:** Reboot WSL (`wsl --shutdown`) → panel và stack tự lên, site truy cập được; không có systemd → hướng dẫn thay thế.
- **Tests:** integration restart daemon; manual checklist reboot.

### SET-01 · Settings (subset MVP) — S
- **Feature:** F12 · **Deps:** FND-11 · **Status:** Done · **Objective:** Trang Settings: ports (read-only sau khi có site, link tới migration ở P9), workspace/backup path (read-only), domain suffix, default PHP, auto-start, appearance, diagnostics (copy thông tin môi trường).
- **AC:** Thay đổi cần restart service hiển thị impact trước khi lưu.

---

## P3 — Site lifecycle (MVP)

### SITE-01 · Site model & allocations [contract] — M
- **Feature:** F02 · **Deps:** STK-01 · **Status:** Done
- **Objective:** Aggregate `Site{ID, Slug, Domain, Kind(wp|woo|blank), RuntimeID, UID, DBName, DBUser, RedisDB, Enabled, Lifecycle, CreatedAt}`; validation slug (`^[a-z0-9][a-z0-9-]{1,40}$`), domain (suffix mặc định `.localhost`, cho phép `.test`; không trùng, không reserved, không phải `localhost` trần); cấp phát UID/DB name/user deterministic từ slug + ID; secrets lưu `site_secrets`.
- **Contracts:** `site.Service` interface (Create/Get/List/Enable/Disable/Delete), DTO cho UI/API.
- **AC:** Allocation unique dưới tạo đồng thời (transaction).
- **Tests:** unit validation; concurrent allocation test.

### SITE-02 · Site lifecycle contract [contract] — S
- **Deps:** SITE-01, DOC-04 · **Status:** Done · **Objective:** Định nghĩa state machine `provisioning → ready ⇄ disabled`, `failed`, `deleting`; health hiển thị tách: `site status` vs `shared service status`; danh sách step create/enable/disable/delete với Undo.
- **AC:** `contracts/lifecycle.md` cập nhật; UI tasks và orchestration tasks dùng chung enum.

### FS-01 · Site directory & permissions — M
- **Feature:** F07 · **Deps:** SITE-01, SPK-01 · **Status:** Done · **Objective:** Tạo `sites/<slug>/{public,logs,tmp,conf/{nginx,php}}`, áp ACL theo ADR-004 (hoặc shared-uid), user override files (`conf/nginx/custom.conf`, `conf/php/custom.ini`) không bao giờ bị ghi đè; `fix-permissions` idempotent.
- **AC:** Sau WP install, host user sửa được mọi file; site A UID không ghi được site B.
- **Tests:** integration với FPM container thật (kịch bản SPK-01 thành test tự động).
- **Failure handling:** thư mục đã tồn tại không thuộc WooDev → từ chối, không ghi đè.

### RT-01 · PHP runtime image (default) — M
- **Feature:** F04 · **Deps:** STK-02, SPK-08 · **Status:** Done · **Objective:** Dockerfile embed cho PHP mặc định, build job stream progress, tag theo hash; entrypoint đồng bộ user site từ file `generated/php/<profile>/users` (thư mục mount) trước khi start FPM; WP-CLI, Composer, msmtp.
- **AC:** Rebuild chỉ khi hash đổi; build fail hiển thị log; offline với image đã có vẫn chạy.
- **Tests:** integration build + `php -m` chứa đủ extension.

### RT-02 · FPM pool & site ini renderer — S
- **Deps:** RT-01, SITE-01 · **Status:** Done · **Objective:** Render pool `<slug>.conf`: `user`, `listen` (theo SPK-02), `pm=ondemand`, `pm.max_children`, `pm.process_idle_timeout`, `php_admin_value[error_log]`, `open_basedir`, `upload_tmp_dir`, `sys_temp_dir`, memory/upload/time; `include` custom ini.
- **Tests:** golden files; `php-fpm -t` trong container với output render.

### RT-03 · Pool apply pipeline — M
- **Deps:** RT-02, FND-07 · **Status:** Done · **Objective:** Step `ApplyPool` / `RemovePool` dưới lock `runtime`: render staging → user sync → `php-fpm -t` → swap → `USR2` → probe → rollback nếu fail.
- **AC:** Pool lỗi cố ý → site khác trên runtime không downtime quá reload; file cũ được khôi phục.
- **Tests:** integration + failure injection (config lỗi, container stop giữa chừng).

### WEB-01 · Nginx vhost renderer — S
- **Feature:** F05 · **Deps:** STK-02 · **Status:** Done · **Objective:** Vhost per site: server_name, root `/srv/sites/<slug>/public`, WP rewrite (`try_files`), PHP upstream theo runtime, `client_max_body_size` = upload limit, access/error log per site trong `sites/<slug>/logs`, chặn `.git`, `wp-config.php`, hidden files, include custom.conf; vhost disabled trả trang "site disabled".
- **Tests:** golden; `nginx -t` trong container.

### WEB-02 · Nginx apply pipeline — S
- **Deps:** WEB-01 · **Status:** Done · **Objective:** Staging → `nginx -t` (với toàn bộ cây config mới) → swap thư mục → `nginx -s reload` → probe HTTP → rollback.
- **AC:** Custom.conf lỗi của user → apply fail với dòng lỗi, config cũ vẫn chạy.
- **Tests:** integration + config lỗi cố ý.

### DNS-01 · Domain resolution — M
- **Deps:** WEB-02, SPK-05 · **Status:** Done · **Objective:** Network alias cho nginx (WP loopback); với `.localhost`: cài mu-plugin `woodev-loopback.php` (hoặc forwarder theo kết quả SPK-05) — file do WooDev quản lý, có header, gỡ khi site đổi sang `.test`/xóa; với `.test`: hosts helper: sinh block marker `# woodev begin/end` cho Linux (`sudo woodev hosts apply` — lệnh riêng, chỉ sửa block của mình) và script PowerShell cho Windows (WSL), UI hiển thị trạng thái "domain resolvable?" (kiểm tra từ host).
- **AC:** Với `.localhost` (mặc định) không cần bước nào từ người dùng và Site Health loopback + WP-Cron pass; với `.test` UI hướng dẫn 1 lần, không tự leo quyền.
- **Tests:** unit block editor (không đụng dòng ngoài marker); integration curl từ container PHP tới domain.

### DB-01 · MariaDB provisioning — S
- **Feature:** F06 · **Deps:** STK-02 · **Status:** Done · **Objective:** Tạo DB `wp_<slug>`, user `u_<slug>@'%'` trong network (hoặc subnet woodev), password 32 ký tự crypto/rand, grant chỉ DB đó; drop khi Undo/delete; admin credentials trong `state/` 0600.
- **AC:** Idempotent (tạo lại không lỗi nếu đã tồn tại đúng của WooDev); không drop DB không thuộc registry.
- **Tests:** integration; user site A không truy cập được DB site B.

### SITE-03 · Create site orchestration — L
- **Feature:** F02 · **Deps:** RT-03, WEB-02, DB-01, FS-01, SITE-02 · **Status:** Done · **Objective:** Job `site.create`: validate → allocate → FS → DB → pool → vhost → alias → (WP install ở WP-01) → health check → `ready`; Undo đầy đủ; resume sau crash.
- **API/UI contracts:** `POST /api/v1/sites`, HTMX `POST /sites` trả job panel.
- **AC:** Panel bị kill ở mỗi step → khởi động lại → hoặc hoàn tất hoặc rollback sạch (không file/DB/pool mồ côi); 3 site tạo đồng thời thành công.
- **Tests:** integration matrix kill-at-step; concurrency test.

### WP-01 · WordPress install — M
- **Feature:** F08 · **Deps:** SITE-03 · **Status:** Done · **Objective:** Step: core download (cache zip trong `cache/wp/<version>` để offline/nhanh), `wp config create` (DB, salts, `WP_ENVIRONMENT_TYPE=local`, `WP_HOME/SITEURL` có port), `wp core install` (admin user + password sinh ngẫu nhiên hiển thị 1 lần + lưu secret), chạy dưới UID site qua exec; chọn version.
- **AC:** Login admin thành công; email gửi qua Mailpit (MAIL-01).
- **Failure handling:** mất mạng khi tải → dùng cache nếu có, nếu không fail rõ ràng + rollback.

### WP-02 · WooCommerce & WP constants — S
- **Deps:** WP-01 · **Status:** Done · **Objective:** Option cài WooCommerce (`wp plugin install woocommerce --activate`, bỏ qua onboarding wizard), quản lý `WP_DEBUG`, `WP_DEBUG_LOG` (→ `sites/<slug>/logs/debug.log`), `WP_DEBUG_DISPLAY`, `WP_ENVIRONMENT_TYPE` qua `wp config set` (không sửa file bằng regex).
- **AC:** Toggle từ UI phản ánh đúng trong `wp-config.php`; Woo trang shop load.

### MAIL-01 · Mailpit — S
- **Deps:** STK-01, RT-01 · **Status:** Done · **Objective:** Service mailpit trong stack, `sendmail_path` msmtp → mailpit, link UI Mailpit từ Services và site Overview.
- **AC:** WP gửi email reset password hiện trong Mailpit.

### SITE-04 · Create site form — M
- **Deps:** SITE-02, FND-10 · **Status:** Done · **Objective:** Form đơn giản (tên site → slug/domain tự gợi ý, loại WP/Woo), advanced mở rộng (WP version, PHP runtime, admin user/email, debug on); validate inline qua HTMX; submit → job progress inline, không block UI.
- **AC:** Theo `ui-contracts.md#create-site`; lỗi server hiển thị theo field.
- **Tests:** Playwright happy + validation + job fail hiển thị lỗi và rollback.

### SITE-05 · Websites list — M
- **Deps:** SITE-02, FND-10 · **Status:** Done · **Objective:** Trang mặc định: DataTable (name, domain, PHP, status, shared-service health, created), search, filter (status, PHP), sort, quick actions (open, admin, folder, IDE, enable/disable, delete), empty state, cập nhật realtime qua SSE.
- **Tests:** Playwright với 0/1/20 site; keyboard navigation.

### SITE-06 · Site details — Overview — M
- **Deps:** SITE-05, WP-02 · **Status:** Done · **Objective:** Header (status, actions), tabs (Overview, PHP, Database, Mounts, Logs, Settings — tab chưa có feature hiển thị trạng thái "available in v1.0", không placeholder giả dữ liệu); Overview: URLs, admin credentials (reveal/copy), DB connection info, paths, runtime, toggles WP_DEBUG.
- **Tests:** Playwright.

### SITE-07 · Enable / Disable — S
- **Deps:** WP-02 · **Status:** Done · **Objective:** Disable = vhost trả trang disabled + pool removed (giải phóng tài nguyên); Enable ngược lại; dữ liệu không đổi.
- **Tests:** integration + Playwright toggle.

### SITE-08 · Delete site — M
- **Deps:** WP-02 · **Status:** Done · **Objective:** Dialog gõ slug để xác nhận, option "export DB trước khi xóa" (mặc định bật khi có BKP; MVP: dump SQL nhanh vào `backups/`); job: disable → drop pool/vhost/alias → drop DB/user → `SafeRemoveAll(sites/<slug>)` → release allocations.
- **AC:** Repo/thư mục ngoài workspace không bị chạm (test với symlink + mount trỏ ra ngoài); file thuộc UID site xóa được (qua ACL hoặc helper container giới hạn đúng thư mục).
- **Tests:** integration safety tests bắt buộc.

### SITE-09 · Open folder / IDE — S
- **Deps:** SITE-06, FND-13 · **Status:** Done · **Objective:** Open site/admin (browser), folder (`xdg-open` hoặc WSL: `explorer.exe` với đường dẫn `\\wsl.localhost\<distro>\…`), IDE (`code` mặc định, cấu hình được) — exec args tách biệt; nếu không có tool → hiển thị đường dẫn + copy.
- **Tests:** unit build command per platform.

### SITE-10 · Site status aggregation — S
- **Deps:** SITE-03, STK-03 · **Status:** Done · **Objective:** Health site = lifecycle + pool có tồn tại + HTTP probe định kỳ (nhẹ) + trạng thái dịch vụ phụ thuộc; UI phân biệt "site lỗi" và "MariaDB đang dừng".
- **Tests:** stop mariadb → mọi site hiển thị "degraded: database service stopped".

### E2E-01 · Playwright harness & MVP flows — M
- **Deps:** WP-02, SITE-04…08 · **Status:** Done · **Objective:** Harness khởi động daemon với workspace/project test, port ngẫu nhiên; flows: onboarding, tạo WP, tạo Woo, disable/enable, delete, xem logs; screenshot light/dark để review UI.
- **AC:** Chạy được bằng `make e2e`; screenshot lưu vào `test-results/` và được review (ghi nhận lỗi UI vào progress).

---

## P4 — Observability & MVP release

### LOG-01 · Log sources & streaming — M
- **Feature:** F10 · **Deps:** SITE-03 · **Status:** Done · **Objective:** Registry nguồn log: per-site (nginx access/error, PHP pool error, WP debug.log), per-service (Docker logs); tail từ offset, follow (inotify/poll), xử lý rotate/truncate, giới hạn tốc độ; filter level/text phía server.
- **Tests:** unit tail với rotate; integration Docker logs follow.

### LOG-02 · Log viewer UI — M
- **Deps:** LOG-01, FND-11 · **Status:** Done · **Objective:** Component LogViewer dùng chung (site Logs tab, Services, bottom drawer): chọn nguồn, follow/pause, search, filter, highlight error, tải xuống.
- **Tests:** Playwright: lỗi PHP cố ý xuất hiện realtime.

### LOG-03 · Activity & job detail — S
- **Deps:** FND-11 · **Status:** Done · **Objective:** Activity list (drawer + trang), job detail (steps, output, lỗi, thời gian), action Retry / Resume / Rollback khi hợp lệ.
- **Tests:** Playwright retry job fail.

### TERM-01 · Terminal backend — M
- **Deps:** RT-03, SPK-09 · **Status:** Done · **Objective:** WS `/terminal/site/<slug>` (Origin + session check) ↔ exec TTY `User=<siteuid>`, `WorkingDir=/srv/sites/<slug>/public`, env `HOME`, `PS1` có tên site; resize; timeout idle; dọn exec khi đóng.
- **AC:** Không có endpoint nào mở shell host; terminal không chạy được với root.
- **Tests:** integration WS client.

### TERM-02 · Terminal UI — S
- **Deps:** TERM-01, FND-10 · **Status:** Done · **Objective:** xterm.js trong bottom drawer, nhiều tab, nút "WP-CLI" mở terminal với gợi ý `wp`, copy/paste, theme theo appearance.
- **Tests:** Playwright gõ `wp option get home`.

### CLI-01 · CLI site/wp/logs — S
- **Feature:** F13 · **Deps:** SITE-08, LOG-01, TERM-01 · **Status:** Done · **Objective:** `woodev site list|create|enable|disable|delete`, `woodev wp <slug> -- <args>` (exec dưới UID site, TTY nếu có), `woodev logs <slug|service> [-f]`; output table/JSON.
- **Tests:** integration CLI.

### REL-01 · MVP failure-scenario suite — L
- **Deps:** E2E-01, LOG-02, TERM-02 · **Status:** Done · **Objective:** Test tự động cho kịch bản MVP: nhiều site, tạo đồng thời, restart shared service, port bị chiếm, Docker dừng đột ngột, panel tắt giữa provisioning, nginx/FPM config lỗi, permission, xóa site an toàn, recreate container không mất dữ liệu; manual: reboot WSL.
- **AC:** Tất cả pass với log làm bằng chứng; lỗi tìm thấy → task fix riêng.

### REL-02 · Release v0.1 — S
- **Deps:** REL-01 · **Status:** Done · **Objective:** Build binary linux/amd64+arm64, script cài đặt (`~/.local/bin`), quickstart docs, CHANGELOG, threat-model review sign-off, cài thử trên máy sạch (Ubuntu WSL2 + AlmaLinux WSL2).

---

## P5 — Runtimes (F04 full)

### RT-10 · Multi-runtime install/remove — M
- **Deps:** REL-02 · **Status:** Done · **Objective:** Danh sách PHP version hỗ trợ (từ SPK-08), job install (build + thêm service compose + up), remove (chỉ khi không còn site, hoặc yêu cầu chuyển site trước).
- **AC:** Impact analysis khi thay đổi runtime dùng chung; remove không xóa image khác.
- **Tests:** integration install 2 runtime.

### RT-11 · Đổi PHP version của site — M
- **Deps:** RT-10 · **Status:** Done · **Objective:** Job: apply pool ở runtime mới → đổi upstream vhost → probe → remove pool cũ; rollback nếu probe fail; dữ liệu không đổi.
- **Tests:** integration đổi 8.x → 8.y → lại; site khác không ảnh hưởng.

### RT-12 · Runtime & pool settings — M
- **Deps:** RT-10 · **Status:** Done · **Objective:** Runtime-level: extensions bật/tắt (conf.d), OPcache, pm defaults; site-level: memory_limit, upload, max_execution_time, pm, max_children; UI hiển thị rõ cấp nào; thay đổi runtime-level liệt kê site bị ảnh hưởng.
- **Tests:** golden + integration `php -i` trong pool.

### RT-13 · Runtimes page & site PHP tab — M
- **Deps:** RT-11, RT-12 · **Status:** Done · **Objective:** UI Runtimes (bảng runtime, sites dùng, status, actions) + tab PHP của site.
- **Tests:** Playwright.

### RT-14 · Pool logging & slowlog — S
- **Deps:** RT-12 · **Status:** Done · **Objective:** `slowlog`, `request_slowlog_timeout` tùy chọn, error log per pool → LOG sources.

### CLI-02 · `woodev php` — S
- **Deps:** RT-11 · **Status:** Done · **Objective:** `woodev php list|install|remove`, `woodev php set <slug> <version>`, `woodev php <slug> -- <args>`.

---

## P6 — Data & Services

### DB-10 · Export SQL — S
- **Deps:** REL-02, SPK-10 · **Status:** Done · **Objective:** Stream `mariadb-dump --single-transaction` qua exec → file gzip trong `backups/` hoặc download; progress; cancel.

### DB-11 · Import SQL — M
- **Deps:** DB-10 · **Status:** Done · **Objective:** Upload/chọn file (.sql/.sql.gz), backup tự động trước import, import vào DB tạm rồi swap (nếu SPK-10 khả thi) hoặc restore backup khi lỗi; option search-replace domain sau import.
- **AC:** Import file hỏng → DB về trạng thái trước, thông báo dòng lỗi.
- **Tests:** integration với dump hỏng (kịch bản bắt buộc).

### DB-12 · Reset DB, size, connection info, publish port — S
- **Deps:** DB-10 · **Status:** Done · **Objective:** Reset (backup trước, xác nhận gõ tên), dung lượng DB, connection info (trong network + từ host nếu publish), toggle publish MariaDB `127.0.0.1:<port>` (impact: recreate mariadb).

### DB-13 · Adminer on-demand — S
- **Deps:** DB-12 · **Status:** Done · **Objective:** Service adminer chỉ chạy khi mở, bind 127.0.0.1, tự dừng khi idle; mở với server/db/user điền sẵn (không truyền password qua URL).

### DB-14 · Database tab UI — S
- **Deps:** DB-11, DB-12 · **Status:** Done · **Objective:** Tab Database của site gom các action trên.

### RDS-01 · Redis service & per-site ACL — M
- **Feature:** F09 · **Deps:** SPK-04, REL-02 · **Status:** Done · **Objective:** Service redis (image theo SPK-04), `aclfile` sinh ra trong thư mục mount, allocate DB index + user/password per site, apply bằng `ACL LOAD` (không restart).
- **Tests:** integration quyền user.

### RDS-02 · Object cache toggle, flush, stats — M
- **Deps:** RDS-01 · **Status:** Done · **Objective:** Bật: cài plugin Redis Object Cache + constants + `wp redis enable`; tắt ngược lại; Clear cache = FLUSHDB DB của site; memory/keys per DB.
- **Tests:** integration.

### RDS-03 · Cache isolation tests — S
- **Deps:** RDS-02 · **Status:** Done · **Objective:** Kịch bản bắt buộc "clear cache không ảnh hưởng website khác" (từ panel, từ WP admin, từ WP-CLI `wp cache flush`).

### WP-10 · WP tools & recovery — M
- **Deps:** REL-02 · **Status:** Done · **Objective:** Clear cache (object + transient + rewrite flush), recovery: tắt toàn bộ plugin (rename thư mục có thể hoàn tác), chuyển theme mặc định, reset mật khẩu admin, Composer trong terminal/CLI.
- **AC:** Mọi recovery action có hoàn tác hoặc backup.

---

## P7 — Backup, Restore & Clone

### BKP-01 · Backup format & manifest [contract] — S
- **Deps:** REL-02 · **Status:** Done · **Objective:** Định dạng `tar.zst` (hoặc tar.gz nếu không thêm dependency) gồm `manifest.json` (version, site, WP/PHP version, kiểu backup, checksum từng phần, loại trừ), `db.sql.gz`, `files/`; quy tắc: repo mount ngoài **không** nằm trong backup, chỉ ghi vào manifest.
- **AC:** Spec trong `contracts/lifecycle.md`; verify = kiểm checksum.

### BKP-02 · Backup jobs — M
- **Deps:** BKP-01, DB-10 · **Status:** Done · **Objective:** DB-only, files-only, full; ghi tạm + rename khi xong; verify sau khi tạo.
- **Tests:** integration; kill giữa chừng → không để backup "hợp lệ" bị hỏng.

### BKP-03 · Restore — M
- **Deps:** BKP-02 · **Status:** Done · **Objective:** Restore vào site hiện có (safety backup trước, xác nhận ghi đè) hoặc site mới; search-replace nếu domain khác; fix-permissions sau restore.
- **Tests:** round-trip backup→sửa→restore→so sánh (kịch bản bắt buộc).

### BKP-04 · Retention & storage — S
- **Deps:** BKP-02 · **Status:** Done · **Objective:** Chính sách giữ N bản/site, dung lượng, xóa thủ công có xác nhận; chỉ xóa file trong `backups/` có manifest WooDev.

### BKP-05 · Backups page & CLI — M
- **Deps:** BKP-03, BKP-04 · **Status:** Done · **Objective:** Trang Backups (lọc theo site, verify, restore, delete) + `woodev backup create|list|restore|verify`.

### SITE-20 · Clone site — M
- **Deps:** BKP-02 · **Status:** Done · **Objective:** Clone = backup nội bộ → restore thành site mới (slug/domain/UID/DB mới) → search-replace → mounts ngoài được tham chiếu lại, không copy.
- **Tests:** clone rồi sửa bản clone không ảnh hưởng bản gốc.

### SITE-21 · Edit site — S
- **Deps:** SITE-20 · **Status:** Done · **Objective:** Sửa tên hiển thị, domain (search-replace + vhost + alias + hosts), WP_ENVIRONMENT_TYPE; đổi domain có backup trước.

### SITE-22 · Blank PHP environment — S
- **Deps:** REL-02 · **Status:** Done · **Objective:** Kind `blank`: chỉ docroot + pool + vhost generic (không WP rewrite), DB tùy chọn.

---

## P8 — Power tools

### MNT-01 · Mount model & validation [contract] — M
- **Feature:** F07 · **Deps:** REL-02, SPK-07 · **Status:** Done · **Objective:** `Mount{ID, HostPath, Kind(plugin|theme|custom), Target, Mode(ro|rw), Sites[]}`; validate: path tồn tại, là thư mục, không trong workspace/sites khác, không chồng lấn mount khác, không phải `/`, `$HOME`, `/mnt/c` gốc…; rw cần xác nhận áp ACL lên repo (hiển thị lệnh gỡ).

### MNT-02 · Apply mounts — L
- **Deps:** MNT-01 · **Status:** Done · **Objective:** Render compose với mount mới → impact analysis (runtime + nginx recreate, sites bị gián đoạn) → recreate có health check → tạo symlink trong site → rollback nếu fail. Gỡ mount: xóa symlink, không đụng repo.
- **Tests:** kịch bản "source mount bị mất" (xóa repo trên host → site báo lỗi rõ, không crash stack); mount 1 repo vào 2 site.

### MNT-03 · Mounts tab UI — S
- **Deps:** MNT-02 · **Status:** Done · **Objective:** Tab Mounts của site + trang quản lý repo dùng chung.

### TLS-01 · Local CA & cert issuance — M
- **Feature:** F05 · **Deps:** SPK-06, REL-02 · **Status:** Done · **Objective:** CA, cert per-site, renew trước hạn, lưu `state/ca` 0600.

### TLS-02 · HTTPS vhost & URL migration — M
- **Deps:** TLS-01 · **Status:** Done · **Objective:** Listener 443/HTTPS port, vhost TLS, toggle HTTPS per site (search-replace `http→https`, `FORCE_SSL_ADMIN`), redirect tùy chọn.

### TLS-03 · Trust helpers — S
- **Deps:** TLS-01 · **Status:** Done · **Objective:** UI hiển thị trạng thái trust; sinh lệnh cài CA cho Linux distro/Windows (WSL), hướng dẫn Firefox.

### XDB-01 · Xdebug toggle per site — M
- **Feature:** F04/F08 · **Deps:** SPK-03, RT-11 · **Status:** Done · **Objective:** Theo ADR-011: bật/tắt debug per site, `client_host` đúng cho WSL (Windows IDE vs IDE trong WSL), hiển thị path mapping và snippet `launch.json`.
- **Tests:** integration kết nối DBGp tới listener test.

### NET-01 · LAN access / bind address — S
- **Deps:** REL-02 · **Status:** Done · **Objective:** Opt-in publish `0.0.0.0` với cảnh báo; panel vẫn chỉ localhost.

### SET-02 · Settings còn lại — S
- **Deps:** SET-01 · **Status:** Done · **Objective:** Default IDE, default site config, diagnostics bundle (zip log + env info, loại secrets).

---

## P9 — Hardening & v1.0

### HRD-01 · Drift detection & repair — M
- **Deps:** v0.1 · **Status:** Done · **Objective:** So hash artifact/compose/config observed với desired; UI liệt kê drift + "Repair" (re-render qua pipeline).

### HRD-02 · Service recovery — S
- **Deps:** STK-03 · **Status:** Done · **Objective:** Phát hiện crash loop, hiển thị log cuối, action recovery có hướng dẫn (vd: rollback config gần nhất).

### HRD-03 · CPU/RAM monitoring — S
- **Deps:** STK-03 · **Status:** Done · **Objective:** Stats per service (Engine stats stream, lấy mẫu thưa), hiển thị trên Services.

### HRD-04 · Port change migration — M
- **Deps:** BKP-02 · **Status:** Done · **Objective:** Đổi HTTP/HTTPS port: backup DB mọi site → search-replace → recreate nginx → verify.

### HRD-05 · Full mandatory scenarios suite — L
- **Deps:** P5–P8 · **Status:** In progress (gemini) · **Objective:** Toàn bộ 17 kịch bản bắt buộc + concurrency + failure injection chạy tự động (trừ reboot: manual checklist có ghi kết quả).

### HRD-06 · UX review pass — M
- **Deps:** P5–P8 · **Status:** In progress (gemini) · **Objective:** Playwright screenshot mọi màn hình × state × theme; review checklist (density, hierarchy, consistency, keyboard, responsive, destructive confirmations); fix.

### HRD-07 · Resource benchmark & docs — S
- **Deps:** HRD-05 · **Status:** In progress (gemini) · **Objective:** Đo lại SPK-11 với sản phẩm thật; công bố trong docs.

### REL-10 · Release v1.0 — S
- **Deps:** HRD-01…07 · **Status:** In progress (gemini) · **Objective:** Release criteria plan §11; docs người dùng đầy đủ; upgrade test từ v0.1 (migration DB + artifact).

---

## P10+ — Epics v1.x (tách task khi bắt đầu)

| Epic | Nội dung | Feature |
|---|---|---|
| EPIC-A | Import website hiện có (thư mục + SQL, hoặc file backup plugin phổ biến) | F02 |
| EPIC-B | Snapshot nhanh (DB + files diff) | F11 |
| EPIC-C | Export/import environment (site.yaml + backup) | F11 |
| EPIC-D | Resource limits per service, CPU/RAM budgets | F03, F12 |
| EPIC-E | Quản lý images/networks/volumes WooDev | F03 |
| EPIC-F | MariaDB version & settings management | F06 |
| EPIC-G | Git repositories & worktrees cho mounts | F07 |
| EPIC-H | Node.js tooling container | F08 |
| EPIC-I | Custom runtime profiles | F04 |
| EPIC-J | MCP server (client của API v1) | F13 |
| EPIC-K | Automated testing (PHPUnit/WP test suite, Playwright per site) | F13 |
| EPIC-L | Docker context khác (remote/rootless) | F12 |

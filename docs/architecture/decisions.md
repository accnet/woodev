# Architecture Decision Records

Trạng thái: **Accepted** (đã chốt, có bằng chứng hoặc là ràng buộc từ yêu cầu) · **Proposed** (đề xuất, chờ spike) · **Superseded**.
Mỗi ADR Proposed phải có spike tương ứng trong `tasks.md`; khi spike xong, cập nhật mục *Evidence* và trạng thái.

| ID | Quyết định | Trạng thái | Spike |
|---|---|---|---|
| ADR-001 | Modular monolith Go, panel chạy trên host, runtime trong Docker | Accepted | — |
| ADR-002 | SQLite là source of truth; config file là artifact sinh ra | Accepted | — |
| ADR-003 | Docker: Engine API để quan sát/exec, Compose CLI để apply | Accepted | SPK-07 |
| ADR-004 | Ownership: UID site trong container + POSIX default ACL | Accepted | SPK-01 |
| ADR-005 | Một FPM container / runtime profile, pool / site, pipeline validate-reload-rollback | Accepted | SPK-02 |
| ADR-006 | Một daemon sở hữu state; CLI là client qua Unix socket | Accepted | — |
| ADR-007 | Job engine trên SQLite, step idempotent + compensation, keyed locks | Accepted | — |
| ADR-008 | Workspace mount một lần; mount ngoài = recreate có impact analysis | Accepted | SPK-07 |
| ADR-009 | Domain `.localhost` mặc định; `.test` tùy chọn + hosts helper; resolve nội bộ qua network alias + mu-plugin `CURLOPT_CONNECT_TO` | Accepted | SPK-05 |
| ADR-010 | Cache: Valkey 8 (`valkey/valkey:8-alpine`), DB index + key prefix + ACL user riêng mỗi site | Accepted | SPK-04 |
| ADR-011 | Xdebug qua runtime profile `-debug` riêng | Accepted | SPK-03 |
| ADR-012 | UI: templ + HTMX + Tailwind standalone + Lucide sprite + SSE + xterm.js/WS | Accepted | — |
| ADR-013 | Bảo mật panel: 127.0.0.1, Host allowlist, Origin, CSRF, session bootstrap token | Accepted | — |
| ADR-014 | Local CA viết bằng Go (không mkcert) | Accepted | SPK-06 |
| ADR-015 | PHP image build local từ Dockerfile embed (Debian base) | Accepted | SPK-08 |
| ADR-016 | Port 8080/8443 mặc định; publish 127.0.0.1; DB/Redis không publish mặc định | Accepted | SPK-05 |
| ADR-017 | `modernc.org/sqlite` + migration runner nội bộ | Accepted | — |

---

## ADR-001 — Modular monolith Go, panel trên host

- **Context:** Yêu cầu đã chốt stack Go + HTMX + SQLite, phân phối 1 binary.
- **Problem:** Panel chạy ở đâu và chia module thế nào.
- **Options:** (a) panel trên host; (b) panel trong container có mount docker.sock.
- **Decision:** (a). Một binary `woodev`, package theo `internal/<module>`, boundary kiểm tra bằng lint.
- **Rationale:** Panel cần mở IDE/folder, ghi file workspace với UID host, quản lý hosts/CA; container hóa panel làm các việc này khó hơn và vẫn phải mount docker.sock.
- **Trade-offs:** Cần cài binary trên host; phải xử lý khác biệt distro.
- **Consequences:** `internal/platform` detect OS/WSL/distro; systemd user unit cho autostart.
- **Evidence:** Ràng buộc yêu cầu §3.

## ADR-002 — SQLite là source of truth

- **Context:** Yêu cầu "single source of truth", "declarative desired state", YAML hoặc tương đương.
- **Problem:** Desired state nằm ở YAML do người dùng sửa hay DB?
- **Options:** (a) YAML files là nguồn; (b) SQLite là nguồn, YAML/conf là output; (c) lai.
- **Decision:** (b). SQLite lưu desired state + jobs + activity. compose.yaml, vhost, pool, php.ini là artifact sinh ra (header + hash). Mỗi site có `site.yaml` (output) để export và khôi phục registry.
- **Rationale:** Transaction, migration, truy vấn cho UI, tránh conflict giữa user sửa tay và panel.
- **Trade-offs:** Người dùng không "sửa YAML rồi apply" như DDEV. Bù lại: override có kiểm soát (`custom.conf` include per-site cho nginx/php ini) — vùng do user sở hữu, WooDev không ghi đè.
- **Consequences:** Drift detection = so hash artifact với render hiện tại.
- **Evidence:** Chốt trong [data-model.md](data-model.md) và [architecture.md](architecture.md) (DOC-02); không xung đột với kết quả các spike P0.

## ADR-003 — Docker integration

- **Context:** Cần generate compose, start/stop, health, logs, exec, stats, events.
- **Options:** (a) chỉ Compose CLI; (b) chỉ Engine API (tự tạo container); (c) Compose CLI để apply + Engine API để observe/exec; (d) nhúng compose như Go library.
- **Decision:** (c). `docker compose -p woodev -f <generated> up -d --remove-orphans <services>` (args tách biệt, không shell). Engine API (official Go client) cho inspect, events, logs, stats, exec/attach. Mọi resource có label `dev.woodev.managed=true`, `dev.woodev.component=...`.
- **Rationale:** Compose cho reconciliation khai báo + recreate có chọn lọc miễn phí và người dùng debug được bằng file; Engine API cho streaming/typed. (d) kéo dependency rất nặng.
- **Trade-offs:** Phụ thuộc phiên bản Compose CLI (máy dev: v5.6.0) → parse `docker compose version --format json`, test với min version.
- **Consequences:** Không dùng `docker system prune`; cleanup chỉ theo label + project.
- **Evidence:** [docs/evidence/SPK-07.md](../evidence/SPK-07.md) — Compose v5.6.0 `up -d --wait` chỉ recreate đúng service thay đổi (`php83` 1.59s, `nginx` 1.67s); các service khác (`php83_b`, `mariadb`) giữ nguyên Container ID & volume; label `dev.woodev.managed=true` + project name cách ly hoàn toàn với 16 container ngoài WooDev.

## ADR-004 — File ownership & permissions

- **Context:** Yêu cầu UID/GID riêng mỗi site, sửa code trên host, cấm chmod 777.
- **Problem:** PHP (UID site) và IDE/git (UID host) cùng ghi một cây thư mục.
- **Options:**
  1. Mọi pool chạy dưới UID host (đơn giản, không cách ly).
  2. UID site + group chung trên host + setgid + umask 002 (cần sudo tạo group; umask bị tool bỏ qua).
  3. **UID site chỉ tồn tại trong container + POSIX default ACL** (`u:<hostuid>:rwx`, `u:<siteuid>:rwx`, mask rwx) trên thư mục site, do host user (owner) đặt — không cần sudo.
  4. idmapped mounts (yêu cầu kernel/runtime hỗ trợ, phức tạp, không chắc trên WSL2).
- **Decision:** 3 làm mặc định (**Accepted** sau SPK-01); 1 làm fallback `ownership_mode=shared-uid` khi FS không hỗ trợ ACL.
- **Rationale:** Giữ cách ly UID giữa site (OS-level lẫn PHP `open_basedir`) mà không cần quyền root host và không `chmod 777`.
- **Trade-offs:** Tool đổi mode (`chmod 644`, `unzip`, `cp -a`, `rsync -a`) hoặc plugin PHP gọi trực tiếp `mkdir(..., 0755)` làm thu hẹp ACL `mask`; file `mv` từ `/tmp` không kế thừa default ACL; host user bị `EPERM` khi `setfacl` lên file thuộc UID site.
- **Consequences:** Workspace phải trên FS hỗ trợ ACL (ext4/xfs/btrfs); chặn `/mnt/*` (`9p`/`drvfs`). `WP-01` cấu hình `FS_CHMOD_DIR=0775`, `FS_CHMOD_FILE=0664`. `RT-01` cài gói `acl` trong image PHP. `woodev site fix-permissions` chạy 2 phía (host + container scoped vào `/srv/sites/<slug>`, không follow symlink `-P`). `SITE-08` mở ACL mask các thư mục thuộc UID site bằng container helper (`-xdev ! -type l`) trước khi `fsutil.SafeRemoveAll` trên host. UID site cấp phát từ dải 20000–29999, lưu DB, không tái sử dụng khi còn file.
- **Evidence:** [docs/evidence/SPK-01.md](../evidence/SPK-01.md) — Pass trên AlmaLinux 9.8 WSL2 ext4 (WordPress `wp_mkdir_p`/0775, VS Code save, git checkout/stash, composer, cross-site OS isolation, `/mnt/c` detection, container-assisted `fix-permissions` và delete). Chưa test trên Ubuntu WSL2 (đưa vào checklist `REL-02`).

## ADR-005 — PHP-FPM topology

- **Decision:** (**Accepted** sau SPK-02) Mỗi runtime profile (vd `php83`, `php83-debug`) = 1 container FPM master; mỗi site = 1 pool `pm=ondemand`, `user=<siteuid>` (hỗ trợ cả tên lẫn numeric UID), **Unix socket** `/run/woodev-fpm/<runtime>/<slug>.sock` (`listen.owner=101`, `listen.group=101`, `listen.mode=0660`) trong volume dùng chung với `nginx:1.27-alpine`; `php_admin_value` cho `open_basedir`/logs/`upload_tmp_dir` per site; site-level ini qua pool, runtime-level qua `conf.d`. `FS-01` cấp thêm ACL read-only `u:101:rX` (và default) cho Nginx phục vụ static assets.
- **Apply pipeline:** render nháp → thư mục staging → `php-fpm -t -y /etc/woodev-fpm/staging-fpm.conf` trong container → backup live + swap → gửi tín hiệu `USR2` qua Docker Engine API `ContainerKill(..., "USR2")` (không phụ thuộc binary `kill`) → health probe `/__woodev_ping` qua nginx → nếu fail, khôi phục backup + `USR2`.
- **OPcache:** `validate_timestamps=1`, `revalidate_freq=0` (dev), `validate_permission=1`, `validate_root=1`, `memory_consumption` theo số site.
- **Không phải security sandbox** — ghi rõ trong UI/docs.
- **Evidence:** [docs/evidence/SPK-02.md](../evidence/SPK-02.md) — Pass toàn bộ kịch bản: Unix socket `0660` (`101:101`), numeric UID `20002`, OPcache `validate_permission=1` chặn đọc chéo, `php-fpm -t` chặn pool lỗi trước swap, rollback tự động khi probe fail, `USR2` giữ nguyên request in-flight 2s không rớt, 10 pool ondemand idle chỉ tốn **10.45 MiB** (1 master process, 0 idle workers).

## ADR-006 — Single daemon, CLI client

- **Problem:** Web UI và CLI dùng chung nghiệp vụ; nếu CLI tự chạy service sẽ có 2 tiến trình cùng giữ lock/job trên 1 DB.
- **Decision:** `woodev serve` (daemon, single-instance qua `flock` trên `state/woodev.lock`) là nơi duy nhất chạy job. CLI gọi JSON API `/api/v1` qua Unix socket `0600` trong `$XDG_RUNTIME_DIR` (fallback `state/`). CLI tự khởi động daemon nếu chưa chạy (trừ `woodev init`/`doctor` chạy offline).
- **Trade-offs:** Thêm 1 API layer (JSON) song song HTMX handlers — chấp nhận vì cùng gọi application services.
- **Consequences:** Future MCP server cũng là client của API này.

## ADR-007 — Job engine & locking

- **Decision:** Bảng `jobs`, `job_steps`; mỗi operation là danh sách step `{Name, Do(ctx), Undo(ctx), Resumable}` idempotent. Worker pool trong daemon (mặc định 4). Trạng thái: `queued → running → succeeded | failed | cancelled | interrupted → (resumed | rolled_back)`.
- **Locks:** keyed RW lock in-memory, thứ tự cố định `stack → runtime:<id> → site:<id>`; khai báo trước khi chạy job (không nâng cấp lock giữa chừng). Lock lease ghi vào DB chỉ để chẩn đoán.
- **Recovery khi khởi động:** job `running` → `interrupted`; nếu mọi step còn lại Resumable → tự resume; ngược lại chạy Undo theo thứ tự ngược cho step đã xong; báo trong Activity.
- **Rationale:** Ứng dụng local, một tiến trình — không cần queue ngoài.

## ADR-008 — Mount strategy

- **Decision:** `workspace/sites` mount 1 lần vào nginx và mọi FPM container cùng đường dẫn `/srv/sites` → thêm/xóa site không recreate. Repo ngoài (plugin/theme) mount tại `/srv/ext/<mount-id>` (ro hoặc rw) vào container của runtime site đang dùng và nginx; trong site tạo symlink `wp-content/plugins/<name> → /srv/ext/<mount-id>` (symlink tương đối với container path, không trỏ ra host). Thay đổi mount = job recreate có impact analysis, gom batch.
- **Tuyệt đối:** xóa site không follow symlink/mount; không đụng repo ngoài.
- **Evidence:** [docs/evidence/SPK-07.md](../evidence/SPK-07.md) — Thêm external mount vào `php83` mất 1,589 ms (không recreate `nginx`/`php83_b`/`mariadb`); thêm vào `nginx` mất 1,672 ms với HTTP downtime đo được chỉ **405 ms** (8/196 probe 50ms); dữ liệu MariaDB nguyên vẹn.

## ADR-009 — Domains & name resolution

- **Status:** **Accepted** 2026-12-05 sau SPK-05 (điều chỉnh từ `.test` mặc định của yêu cầu gốc theo quyết định người dùng).
- **Decision:** Suffix mặc định **`.localhost`** (RFC 6761; zero-config, không cần sửa hosts). **`.test`** là tùy chọn khi tạo site hoặc trong Settings, kèm hosts helper: Linux ghi block `# woodev begin/end` khi user tự chạy `sudo woodev hosts apply`; WSL2 sinh script PowerShell elevated cho Windows hosts (`windows-hosts-helper.ps1`) — panel không tự leo quyền.
- **Resolve nội bộ (WP loopback, WP-Cron, Site Health, REST tới chính nó):**
  - nginx container **listen cùng số port với port publish** (vd `8080:8080`, `8443:8443`), publish cả `127.0.0.1` và `[::1]` (kèm `listen [::]:<port>`) vì glibc/AlmaLinux resolve `*.localhost` về `::1` trước.
  - nginx có network alias cho mọi domain site; cập nhật động bằng `network disconnect/connect --alias nginx --alias <domains...>` (không recreate, luôn bảo toàn `--alias nginx`).
  - **Xử lý R19 (`libcurl` ép `*.localhost` về loopback):** chọn **phương án (a)** — cài mu-plugin `woodev-loopback.php` (hook `http_api_curl`, gắn `CURLOPT_CONNECT_TO` cho `*.localhost` → `nginx:<port>`), do WooDev quản lý (gỡ khi đổi sang `.test`/xóa).
- **Trade-offs:** `.localhost` không cần quyền admin nhưng cần mu-plugin cho WP HTTP API; `.test` ngược lại.
- **Evidence:** [docs/evidence/SPK-05.md](../evidence/SPK-05.md) — Xác nhận `libcurl 8.14.1` ép `*.localhost` về loopback (0ms fail); `CURLOPT_CONNECT_TO` pass `HTTP 200`; dynamic alias update không đổi Container ID/PID; host `curl` (IPv4+IPv6) và Playwright Chromium pass `HTTP 200` zero-config. Xác nhận trình duyệt Windows thật ghi vào `Needs human`.

## ADR-010 — Redis isolation

- **Decision:** (**Accepted** sau SPK-04) Dùng **`valkey/valkey:8-alpine`** (BSD-3-Clause, tương thích hoàn toàn giao thức Redis, loại bỏ rủi ro license R14), `databases 256`, `aclfile` nằm trong thư mục mount (áp động bằng `ACL LOAD` không restart). Mỗi site nhận DB index riêng + key prefix `<slug>:` + ACL user `site_<id>` với mật khẩu 32 ký tự: `user site_<id> on ><pass> ~<slug>:* +@all -@dangerous +flushdb +info +client|setname -flushall` (`+select` được giữ lại vì `phpredis` cần `SELECT <db>` sau `AUTH`). Trong `wp-config.php` dùng `WP_REDIS_DATABASE`, `WP_REDIS_PREFIX`, và `WP_REDIS_PASSWORD = ['site_<id>', '<pass>']`. Clear cache từ panel = `SELECT n` + `FLUSHDB` bằng user `woodev_admin`.
- **Trade-offs:** ACL không giới hạn được DB index nên kết hợp cả DB index riêng lẫn key pattern `~<slug>:*` (đủ cô lập vận hành cho môi trường dev tin cậy).
- **Evidence:** [docs/evidence/SPK-04.md](../evidence/SPK-04.md) — Pass toàn bộ kịch bản trên `valkey/valkey:8-alpine` (RAM 5.22 MiB): `FLUSHDB` site A không mất key site B, cross-prefix bị `NOPERM`, `FLUSHALL`/`CONFIG`/`SHUTDOWN`/`DEBUG` bị chặn, `ACL LOAD` không restart container.

## ADR-011 — Xdebug

- **Decision:** (**Accepted** sau SPK-03) Runtime image có sẵn `xdebug.so` nhưng container thường không nạp (`xdebug.ini.disabled`); profile `-debug` là container riêng nạp `xdebug.mode=debug,develop`. Bật debug cho site = di chuyển pool sang container `-debug` + đổi upstream nginx.
- **Evidence:** [docs/evidence/SPK-03.md](../evidence/SPK-03.md) — Xác nhận Xdebug 3 khóa mode tại `MINIT` nên `php_admin_value[xdebug.mode]` và `env[XDEBUG_MODE]` theo pool không kích hoạt được (`xdebug_info('mode') == []`); bật `debug,develop` (dù `start_with_request=trigger`) làm giảm **-56.2%** req/s trang chủ WordPress (**30.1 req/s** vs **68.7 req/s** baseline).

## ADR-012 — UI stack

- **Decision:** `templ` (typed components, compile-time check) thay `html/template`; HTMX vendored; Tailwind v4 standalone CLI build lúc `make`, output embed; Lucide icons dưới dạng SVG sprite chỉ gồm icon dùng; SSE cho job/log/status; WebSocket + xterm.js cho terminal; `go:embed` toàn bộ assets.
- **Trade-offs:** thêm codegen (`templ generate`) vào build; không cần Node cho production build.

## ADR-013 — Panel security

- **Decision:** Bind `127.0.0.1:7070` mặc định; middleware: Host header allowlist (chống DNS rebinding), Origin/Referer check cho mọi non-GET và WebSocket, CSRF token (double-submit + `SameSite=Strict`), session cookie `HttpOnly`. Bootstrap: daemon sinh token ngẫu nhiên, `woodev open` mở URL `/auth?token=…` một lần để đặt cookie. Unix socket API quyền `0600`. Không có host shell trong UI; terminal chỉ `docker exec` vào container với UID site.
- **Lưu ý:** Quyền Docker = root host; ghi rõ trong threat model (`docs/architecture/security.md`).

## ADR-014 — Local CA

- **Decision:** (**Accepted** sau SPK-06) CA (ECDSA P-256, 10 năm) sinh bằng Go `crypto/x509`, lưu `state/ca/` (`ca.key` 0600); cert per-site (SAN = domain + `*.domain`), thời hạn **397 ngày** (< 398 ngày giới hạn trình duyệt). PHP container tự trust CA tại entrypoint (`cp /etc/woodev-ca/ca.crt /usr/local/share/ca-certificates/ && update-ca-certificates`) để WP loopback HTTPS chạy strict TLS verify. Trust store host: Linux (`/etc/pki/ca-trust/source/anchors/` hoặc `/usr/local/share/ca-certificates/` qua lệnh `sudo` sinh sẵn), Windows (`certutil.exe -user -addstore Root` từ WSL — không cần admin UAC, hiện hộp thoại xác nhận), Firefox NSS: hướng dẫn `security.enterprise_roots.enabled` hoặc import thủ công.
- **Evidence:** [docs/evidence/SPK-06.md](../evidence/SPK-06.md) — Pass toàn bộ: Go sinh ECDSA P-256 CA + leaf cert `openssl verify OK`; host `curl --cacert` + PHP container strict `CURLOPT_SSL_VERIFYPEER=true` (kết hợp `CURLOPT_CONNECT_TO` cho `.localhost` và Docker alias cho `.test`) đạt `HTTP 200 TLSv1.3`; `/mnt/c/WINDOWS/system32/certutil.exe` sẵn sàng từ WSL2. Xác nhận khóa xanh trên browser Windows ghi vào `Needs human`.

## ADR-015 — PHP images

- **Decision:** (**Accepted** sau SPK-08) Dockerfile per PHP version embed trong binary, base **Debian** `php:<ver>-fpm` chính thức (tránh lỗi musl `iconv`/Imagick của Alpine) + `mlocati/php-extension-installer:2`, cài bộ extensions WP/Woo chốt (`bcmath`, `exif`, `gd`, `imagick`, `intl`, `mysqli`, `opcache`, `pdo_mysql`, `redis`, `soap`, `zip`, `xdebug` tắt mặc định), `WP-CLI`, `Composer`, `msmtp`, `acl` (`setfacl`), `mariadb-client`. Build local bằng Engine API `/build` stream progress, tag `woodev/php:<ver>-<hash>`; chỉ rebuild khi hash đổi.
- **Trade-offs:** Lần đầu build mất ~3.7 phút (warm build 127 ms, size 1.09 GB) — hiển thị progress qua SSE; không phụ thuộc registry riêng.
- **Evidence:** [docs/evidence/SPK-08.md](../evidence/SPK-08.md) — Cold build 3m43s (4,147 stream events), warm build 127ms, size 1.09 GB, toàn bộ 12 extension + WP-CLI 3.0.1 + Composer 2.11.3 + msmtp + setfacl + glibc `iconv//TRANSLIT` PASS.

## ADR-016 — Ports & exposure

- **Status:** Accepted 2026-12-05 (người dùng chọn 8080/8443).
- **Decision:** Mặc định HTTP **8080** / HTTPS **8443**; onboarding kiểm tra và nếu bận thì đề xuất port trống kế tiếp. nginx trong container listen cùng số port (xem ADR-009). Publish trên `127.0.0.1` (LAN là opt-in). MariaDB/Redis không publish; tùy chọn publish `127.0.0.1:<port>` cho GUI client. Mailpit UI/Adminer publish `127.0.0.1`. Đổi HTTP(S) port sau khi có site = job migration (`wp search-replace` cho mọi site, có backup).
- **Evidence:** Máy dev: 80 và 3306 đã bị chiếm bởi dịch vụ host → port fallback là bắt buộc. [SPK-05](../evidence/SPK-05.md) xác nhận thêm cần publish cả `127.0.0.1` và `[::1]` (dual-stack loopback) vì `*.localhost` trên AlmaLinux resolve `::1` trước.

## ADR-017 — SQLite driver & migrations

- **Decision:** `modernc.org/sqlite` (pure Go, build tĩnh, không cgo), WAL mode, `busy_timeout`, 1 writer connection. Migration runner nội bộ (~100 dòng) đọc `migrations/*.sql` embed; bảng `schema_migrations`; backup DB trước khi migrate.

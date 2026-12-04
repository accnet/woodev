# WooDev — UI Contracts

> Nguồn: [design-system.md](design-system.md) · [wireframes.md](wireframes.md) · [user-flows.md](../product/user-flows.md)
> Cập nhật lần cuối: 2026-12-05

Tài liệu định nghĩa hợp đồng giao diện cho từng màn hình: routes, dữ liệu view-model, đầy đủ 5 trạng thái (`loading`, `empty`, `error`, `disabled`, `success`), hành động, HTMX target/swap và SSE events. Mọi handler `internal/web` chỉ gọi application services, tuyệt đối không trả dữ liệu giả trong production.

---

## 0. Quy ước HTMX, SSE & Bảo mật dùng chung

- **Full-page vs Partial:** Nếu request có header `HX-Request: true`, handler có thể trả về fragment templ tương ứng; nếu không, trả full page bọc trong `AppShell`.
- **CSRF & Origin:** Mọi `POST`/`PUT`/`PATCH`/`DELETE` đi kèm header `X-CSRF-Token` (tự gắn trên `<body>` bằng `hx-headers='{"X-CSRF-Token":"..."}'`) và kiểm tra `Origin` + `Host` allowlist (`FND-09`).
- **SSE Endpoint:** `GET /events?topics=jobs,sites,services` (`text/event-stream`, heartbeat mỗi 15s, client tự reconnect).
  - Event names chuẩn: `JobUpdated`, `SiteStatusChanged`, `ServiceStatusChanged`, `StackHealthChanged`, `LogLine`.
- **Toast Triggers:** Handler trả header `HX-Trigger: {"woodev:toast": {"tone": "ok|warn|err", "title": "...", "message": "..."}}` để vùng toast trong `AppShell` hiển thị thông báo mà không mất state trang.
- **Error Fragment:** Mọi lỗi validation trả HTTP `422 Unprocessable Entity` kèm fragment form có lỗi gắn đúng từng field (`ErrValidation{Field}`); lỗi hệ thống trả banner có mã lỗi + gợi ý khắc phục.

---

## 1. Onboarding — First-Run Wizard (`#onboarding`, `ONB-04`)

- **Routes:** `GET /onboarding`, `POST /onboarding/preflight` (re-check), `POST /onboarding/validate`, `POST /onboarding/init`, `GET /onboarding/job/{id}`.
- **Dữ liệu cần:** `PreflightReport{Checks[]}` (`ID`, `Name`, `Severity`, `Detail`, `FixHint`, `Passed`), `SuggestedConfig{WorkspacePath, HTTPPort, HTTPSPort, DomainSuffix, DefaultPHP, AutoStart, CanAutostart}`, `ActiveInitJob` (nếu có job đang chạy để sống sót sau refresh).
- **5 Trạng thái:**
  - `loading`: Skeleton bảng preflight khi chạy check; spinner nút `Re-check`.
  - `empty`: Không áp dụng (preflight luôn trả danh sách check).
  - `error`: Blocker preflight (vd Docker chưa chạy) hiển thị banner đỏ + lệnh khắc phục; lỗi init job hiển thị `JobProgress` trạng thái `failed` + log cuối + nút `Edit Config` & `Retry`.
  - `disabled`: Nút `Continue` disabled khi có ít nhất 1 check `Severity=blocker`; nút `Initialize Stack` disabled khi đang submit hoặc path nằm trên `/mnt/*`.
  - `success`: Job `stack.init` đạt `succeeded` → hiển thị nút / tự chuyển `HX-Redirect: /sites`.
- **HTMX / SSE:**
  - `Re-check`: `hx-post="/onboarding/preflight" hx-target="#preflight-table" hx-swap="outerHTML"`.
  - `Initialize`: `hx-post="/onboarding/init" hx-target="#onboarding-stage" hx-swap="innerHTML"` → trả component `JobProgress` lắng nghe SSE `JobUpdated`.

---

## 2. Websites List (`#websites`, `SITE-05`)

- **Routes:** `GET /sites` (default `/`), `GET /sites/table` (HTMX partial cho search/filter/sort/SSE refresh), `POST /sites/{slug}/enable`, `POST /sites/{slug}/disable`, `POST /sites/{slug}/open/{target}` (`folder|ide`).
- **Dữ liệu cần:** `Sites[]` (`ID`, `Slug`, `Name`, `Domain`, `URL`, `AdminURL`, `Kind`, `RuntimeLabel`, `Lifecycle`, `SiteStatus`, `DependencyWarning`, `CreatedAt`), `Filters{Query, Status, Runtime, SortBy, SortDir}`, `AvailableRuntimes[]`, `StackHealth`.
- **5 Trạng thái:**
  - `loading`: Thanh tiến độ mảnh đầu bảng (`htmx-indicator`) khi lọc/tìm kiếm; giữ bảng cũ mờ nhẹ tránh giật layout.
  - `empty`: (a) 0 site trong hệ thống → Empty state kèm CTA **Create your first website**; (b) 0 kết quả khớp bộ lọc → nút **Clear filters**.
  - `error`: Banner lỗi phía trên bảng (ví dụ Docker daemon mất kết nối) kèm nút `Retry`; từng dòng site hiển thị badge `error` hoặc `degraded` kèm lý do rõ ràng (phân biệt lỗi site vs shared service).
  - `disabled`: Site trạng thái `disabled` hiển thị badge xám, ẩn nút `Open Site`, hiện nút `Enable`; site đang có job (`provisioning`/`deleting`) disable mọi action sửa/xóa trên dòng đó và hiện liên kết tới job.
  - `success`: Dòng cập nhật realtime qua SSE; toast xác nhận sau enable/disable/open IDE.
- **HTMX / SSE:**
  - Search input: `hx-get="/sites/table" hx-trigger="input changed delay:250ms, search" hx-target="#sites-table-body" hx-include="#sites-filter-form" hx-push-url="true"`.
  - SSE `SiteStatusChanged` / `ServiceStatusChanged` → kích hoạt `hx-get="/sites/table"` hoặc swap đúng dòng `#site-row-{slug}`.

---

## 3. Create Website Form (`#create-site`, `SITE-04`)

- **Routes:** `GET /sites/new`, `POST /sites/validate` (inline validation slug/domain), `POST /sites` (tạo job `site.create`).
- **Dữ liệu cần:** `DefaultDomainSuffix`, `HTTPPort`, `Runtimes[]`, `WPVersions[]`, `DefaultAdminEmail`, `StackReady` (bool + lý do nếu stack dừng).
- **5 Trạng thái:**
  - `loading`: Nút `Create Website` chuyển `loading` khi submit; sau khi nhận `JobID` hiển thị `JobProgress` streaming qua SSE.
  - `empty`: Không có runtime cài đặt (trường hợp hiếm) → link tới Onboarding/Runtimes.
  - `error`: Validation fail (`422`) gắn lỗi ngay dưới trường tương ứng (`name`, `slug`, `domain`, `admin_email`); nếu `StackReady=false` hiện banner `ErrPrecondition` + nút **Start Stack**; nếu job fail → hiển thị bước lỗi + kết quả rollback + nút **Retry** / **Edit Form**.
  - `disabled`: Nút `Create Website` disabled khi `StackReady=false` hoặc đang submit.
  - `success`: Job đạt `ready` → hiển thị summary box (URL, Admin URL, mật khẩu admin 1 lần có nút copy) + nút **Go to Site Details** & **Open Site**.
- **HTMX / SSE:**
  - Validate slug/domain: `hx-post="/sites/validate" hx-trigger="blur, input changed delay:300ms" hx-target="#domain-feedback" hx-swap="innerHTML"`.
  - Submit form: `hx-post="/sites" hx-target="#create-site-container" hx-swap="innerHTML"`.

---

## 4. Site Details (`#site-details`, `SITE-06`, `SITE-07`, `SITE-08`, `SITE-09`, `RT-13`, `DB-14`, `MNT-03`, `LOG-02`)

- **Routes:**
  - `GET /sites/{slug}` (mặc định tab Overview)
  - `GET /sites/{slug}/tab/{overview|php|database|mounts|logs|settings}`
  - `POST /sites/{slug}/wp-debug` (toggle `WP_DEBUG`, `WP_DEBUG_LOG`, `WP_DEBUG_DISPLAY`, `WP_ENVIRONMENT_TYPE`)
  - `POST /sites/{slug}/fix-permissions`
  - `POST /sites/{slug}/enable` · `POST /sites/{slug}/disable`
  - `DELETE /sites/{slug}` (từ `ConfirmDestructive`, kèm cờ `export_db`)
- **Dữ liệu cần:** `SiteDetail{Site, Runtime, AdminCredentials(masked), DBInfo(masked), MailpitURL, Paths, WPDebugFlags, CustomConfigPaths, Mounts[], ActiveJob, ServiceHealth}`.
- **5 Trạng thái:**
  - `loading`: Chuyển tab hiển thị loading indicator trên vùng `#site-tab-panel`; toggle debug hiển thị spinner nhỏ trên switch.
  - `empty`: Tab `Mounts` chưa có mount nào → empty state + nút Add Mount (v1.0); Tab `Logs` file log chưa sinh → "No log entries yet".
  - `error`: Header tách biệt rõ `SiteStatus` và `DependencyWarning` (vd: MariaDB đang dừng); lỗi khi apply custom config hiển thị nguyên văn lỗi + dòng từ `nginx -t`/`php-fpm -t`.
  - `disabled`:
    - Các tab chưa thuộc MVP ở v0.1 (`Database` tools, `Mounts`, switch PHP ở tab `PHP`) hiển thị trạng thái thật **"Available in v1.0"** + mô tả phạm vi, tuyệt đối không render dữ liệu giả.
    - Khi site đang có job chạy, disable các nút đổi cấu hình/xóa để tránh thao tác chồng.
  - `success`: Cập nhật tức thời sau toggle/fix-permissions; sau delete thành công `HX-Redirect: /sites` + toast.
- **Destructive Action (`SITE-08`):** Bấm **Delete Website** mở `ConfirmDestructive` (phải gõ đúng `slug`, hiển thị danh sách "Sẽ xóa" vs "Giữ nguyên external repos & backups", checkbox `Export DB before delete`).

---

## 5. Services Page (`#services`, `STK-04`)

- **Routes:** `GET /services`, `GET /services/table`, `GET /services/{name}/impact?action={stop|restart}`, `POST /services/{name}/{start|stop|restart}`, `POST /stack/{start|stop|restart}`.
- **Dữ liệu cần:** `Services[]` (`Name`, `DisplayName`, `Desired`, `Observed`, `Health`, `Image`, `Ports[]`, `Uptime`, `LastError`, `ExternalURL`, `DependentSites[]`, `ActiveJobID`, `CPU/RAM` ở v1.0), `StackState`, `DockerReachable`.
- **5 Trạng thái:**
  - `loading`: Indicator khi gọi action; dòng service có job đang chạy hiển thị badge `Restarting...` / `Starting...` kèm link mở Activity.
  - `empty`: Stack chưa khởi tạo → link quay về `/onboarding`.
  - `error`: Docker daemon không kết nối được → banner đỏ toàn trang hướng dẫn kiểm tra Docker; service `stopped (unexpected)` hoặc `unhealthy` hiển thị `LastError` + nút xem logs & restart.
  - `disabled`: Disable nút `Start`/`Stop`/`Restart` của chính service (và nút stack) khi đang có job giữ lock `stack` hoặc `runtime:<id>`.
  - `success`: Cập nhật trạng thái healthy realtime qua SSE `ServiceStatusChanged` trong ≤3 giây.
- **Impact Analysis (Bắt buộc):**
  - Bấm `Stop` hoặc `Restart` trên service dùng chung (`nginx`, `php-*`, `mariadb`, `redis`) → `hx-get="/services/{name}/impact?action=restart" hx-target="#modal-root"` mở `ImpactAnalysisDialog` liệt kê đầy đủ `DependentSites[]` trước khi gửi `POST`.

---

## 6. Runtimes Page (`#runtimes`, `RT-13`)

- **Routes:** `GET /runtimes`, `POST /runtimes/{version}/install`, `GET /runtimes/{version}/impact`, `DELETE /runtimes/{version}`, `POST /runtimes/{version}/settings`.
- **Dữ liệu cần:** `InstalledRuntimes[]` (`ID`, `Version`, `Status`, `SitesCount`, `Sites[]`, `IsDefault`, `Extensions[]`, `OPcacheConfig`), `AvailableVersions[]`.
- **5 Trạng thái:**
  - `loading`: Job cài đặt/build hiển thị `JobProgress` (build log stream).
  - `empty`: Chưa cài thêm runtime phụ nào (chỉ có default).
  - `error`: Build image thất bại hiển thị log cuối + nút `Retry`; cố gỡ runtime đang có site → chặn bằng danh sách site phụ thuộc.
  - `disabled`: Ở v0.1, hiển thị rõ runtime mặc định đang chạy và ghi chú quản lý multi-PHP khả dụng từ v1.0; nút `Remove` disabled khi `SitesCount > 0` hoặc `IsDefault=true`.
  - `success`: Runtime mới xuất hiện trong bảng và dropdown tạo/đổi PHP của site.

---

## 7. Backups Page (`#backups`, `BKP-05`)

- **Routes:** `GET /backups`, `POST /backups` (create), `POST /backups/{id}/verify`, `GET /backups/{id}/restore-modal`, `POST /backups/{id}/restore`, `DELETE /backups/{id}`.
- **Dữ liệu cần:** `Backups[]` (`ID`, `SiteSlug`, `Kind`, `CreatedAt`, `SizeBytes`, `Verified`, `ManifestValid`, `ExternalMountRefs[]`), `StorageUsedBytes`, `FilterSite`.
- **5 Trạng thái:**
  - `loading`: Job tạo/restore/verify hiển thị `JobProgress` qua SSE.
  - `empty`: Chưa có backup nào → empty state + CTA **Create Backup** (ở v0.1 hiển thị thông báo tính năng full backup ở v1.0, vẫn liệt kê file SQL export khi xóa site nếu có).
  - `error`: Backup hỏng checksum đánh dấu badge đỏ `Corrupt` và **disable** nút Restore; lỗi restore hiện thông báo đã tự khôi phục từ safety backup.
  - `disabled`: Nút Restore disabled khi backup chưa hợp lệ hoặc site đích đang bận job khác.
  - `success`: Toast xác nhận kèm kết quả verify checksum / đường dẫn restore.

---

## 8. Settings Page (`#settings`, `SET-01`, `SET-02`)

- **Routes:** `GET /settings`, `POST /settings` (hoặc từng section `POST /settings/{section}`), `GET /settings/diagnostics` (copy text / tải bundle ở v1.0).
- **Dữ liệu cần:** `Settings{PanelPort, HTTPPort, HTTPSPort, WorkspacePath, BackupPath, DefaultDomainSuffix, DefaultPHP, AutoStart, DefaultIDE, Appearance}`, `HasSites` (bool), `DiagnosticsText`.
- **5 Trạng thái:**
  - `loading`: Spinner nút `Save Changes`.
  - `empty`: Không áp dụng (luôn có giá trị mặc định sau onboarding).
  - `error`: Lỗi validate field (port trùng, IDE command rỗng) gắn trực tiếp theo field.
  - `disabled`: `WorkspacePath`, `BackupPath` read-only sau init; `HTTPPort`/`HTTPSPort` read-only khi `HasSites=true` (ở v0.1 giải thích lý do, ở v1.0 có nút mở migration job `HRD-04`).
  - `success`: Lưu xong hiển thị toast; nếu thay đổi yêu cầu restart shared service → mở `ImpactAnalysisDialog` trước khi lưu/apply.

---

## 9. Global Bottom Drawer (`#bottom-drawer`, `FND-11`, `LOG-02`, `LOG-03`, `TERM-02`)

### 9.1 Terminal Tab (`TERM-02`)
- **Endpoint:** `WS /terminal/site/{slug}` (kiểm tra `Origin` + session cookie; chạy `docker exec` với `User=<siteuid>`, `WorkingDir=/srv/sites/<slug>/public`).
- **5 Trạng thái:** `loading` (Connecting TTY...), `empty` (chưa chọn site → dropdown chọn site đang chạy + nút `Open Terminal` / `Open WP-CLI`), `error` (container dừng / mất kết nối WS → nút `Reconnect`), `disabled` (site đang `disabled` hoặc PHP container dừng), `success` (phiên `xterm.js` tương tác, hỗ trợ nhiều tab, resize tự động, đồng bộ theme light/dark).

### 9.2 Logs Tab (`LOG-02`)
- **Endpoints:** `GET /logs/sources`, `GET /logs/stream?source={id}&level={lvl}&q={text}` (SSE `LogLine`), `GET /logs/download?source={id}`.
- **5 Trạng thái:** `loading`, `empty` ("No matching log lines"), `error` (mất stream → nút `Reconnect`), `disabled` (tạm dừng follow), `success` (dòng log mới tự cuộn khi `Follow=on`, highlight `ERROR`/`FATAL`/`WARN`).

### 9.3 Activity & Job Detail Tab (`FND-11`, `LOG-03`)
- **Endpoints:** `GET /jobs` (danh sách gần đây), `GET /jobs/{id}` (chi tiết từng step + output log), `POST /jobs/{id}/cancel`, `POST /jobs/{id}/retry`, `POST /jobs/{id}/resume`, `POST /jobs/{id}/rollback`.
- **5 Trạng thái:** `loading`, `empty` ("No recent activity"), `error` (hiển thị chi tiết step lỗi + nút `Retry`/`Rollback` khi hợp lệ), `disabled` (nút `Cancel` chỉ bật khi job `queued`/`running`), `success` (cập nhật badge số job đang chạy ở TopBar & Drawer realtime qua SSE `JobUpdated`).

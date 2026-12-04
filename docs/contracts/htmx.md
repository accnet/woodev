# WooDev — HTMX & SSE Contract

> Nguồn: [ADR-012](../architecture/decisions.md) · [ADR-013](../architecture/decisions.md) · [UI Contracts](../design/ui-contracts.md)
> Cập nhật lần cuối: 2026-12-05

Tài liệu chuẩn hóa quy ước HTMX partials, response headers (`HX-Trigger`, `HX-Redirect`), xử lý lỗi HTTP `422`, bảo mật CSRF/Origin và tên sự kiện SSE giữa `internal/web` và frontend.

---

## 1. Quy ước Partial & Layout Swap

1. **Full page vs Partial:**
   - Truy cập trực tiếp trình duyệt (không có `HX-Request: true`): render full HTML document bọc `components.AppShell(...)`.
   - Request HTMX (`HX-Request: true` và `HX-Target` cụ thể): chỉ render đúng fragment `templ.Component` tương ứng.
2. **Bảo tồn Global Bottom Drawer:**
   - Điều hướng sidebar giữ nguyên `#bottom-drawer` (không phá phiên `xterm.js` hoặc luồng `LogViewer` đang mở) bằng cách swap nội dung vào `#main-content` kèm `hx-push-url="true"`.
3. **Validation `422 Unprocessable Entity`:**
   - Script khởi tạo trong `web/js/app.js` bật `htmx.config.responseHandling` cho status `422` (`swap: true, error: false`) để HTMX tự động swap lại fragment form có thông báo lỗi theo từng field mà không mất dữ liệu người dùng vừa nhập.

## 2. Bảo mật HTMX & WebSocket (`FND-09`)

- `<body>` gắn `hx-headers='{"X-CSRF-Token": "<token>"}'`.
- Mọi request non-GET bắt buộc qua middleware `HostAllowlist → OriginCheck → SessionAuth → CSRFVerify`.
- Mọi nút submit có `hx-disabled-elt="this"` để tránh double-submit khi mạng chậm.

## 3. Server Response Triggers (`HX-Trigger`)

| Event Name | Payload JSON | Hành vi phía Client |
|---|---|---|
| `woodev:toast` | `{"tone":"ok\|warn\|err\|info","title":"...","message":"...","actionUrl?":"...","actionLabel?":"..."}` | Thêm toast vào `#toast-region` (`aria-live`). |
| `woodev:modal-close` | `true` | Đóng `<dialog>` trong `#modal-root` và xóa nội dung. |
| `woodev:drawer-open` | `{"tab":"terminal\|logs\|activity","site?":"...","source?":"...","jobId?":"..."}` | Mở rộng Global Bottom Drawer đúng tab và nạp ngữ cảnh tương ứng. |
| `woodev:sites-refresh` | `true` | Kích hoạt refresh `#sites-table-body` nếu đang ở trang Websites. |
| `woodev:services-refresh` | `true` | Kích hoạt refresh `#services-table-body` nếu đang ở trang Services. |
| `woodev:jobs-refresh` | `true` | Kích hoạt refresh danh sách job trong Activity drawer và badge TopBar. |

## 4. SSE Event Contract (`GET /events` & `GET /logs/stream`)

- **Heartbeat:** Server gửi comment `: ping\n\n` mỗi **15 giây** để chống WSL2/proxy timeout (`R17`).
- **Reconnect:** Browser `EventSource` tự nối lại; khi nối lại sau restart daemon (`FND-11`), client nhận event `connected` và tự đồng bộ lại bảng trạng thái hiện tại.

| SSE Event Name | Topic | Payload JSON | Consumer UI |
|---|---|---|---|
| `connected` | all | `{"server_time":"...","daemon_version":"..."}` | Ẩn banner mất kết nối |
| `JobUpdated` | `jobs` | `{"job_id":"...","type":"...","target":"...","status":"...","progress_pct":71,"current_step":"..."}` | `JobProgress`, Activity drawer, TopBar job badge |
| `SiteStatusChanged` | `sites` | `{"slug":"...","lifecycle":"ready","site_health":"ok","dependency_warning":""}` | Websites row, Site Details header |
| `ServiceStatusChanged` | `services` | `{"service":"mariadb","desired":"running","observed":"stopped","health":"unhealthy","error":"..."}` | Services table, TopBar stack pill, Site degraded banner |
| `LogLine` | `logs` (kênh riêng `/logs/stream`) | `{"ts":"...","source":"...","level":"error\|warn\|info","line":"..."}` | `LogViewer` (Site Logs, Services Logs, Bottom Drawer) |

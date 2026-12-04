# Evidence — DOC-04 (Contracts & Test Docs)

- **Task:** DOC-04 · Contracts & test docs
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

1. [docs/contracts/api.md](../contracts/api.md) — Đặc tả JSON API `/api/v1` trên Unix socket (`0600`), error envelope ánh xạ typed errors ↔ HTTP status ↔ CLI exit code, async `202` job contract và toàn bộ endpoints MVP + v1.0.
2. [docs/contracts/htmx.md](../contracts/htmx.md) — Quy ước HTMX full-page vs partial, bảo tồn Bottom Drawer, cấu hình HTTP `422` swap form, CSRF/Origin, danh sách `HX-Trigger` events và SSE event schema (`connected`, `JobUpdated`, `SiteStatusChanged`, `ServiceStatusChanged`, `LogLine`, heartbeat 15s).
3. [docs/contracts/lifecycle.md](../contracts/lifecycle.md) — State machine `Site` và `Job`, phân tách `Lifecycle`/`SiteHealth`/`DependencyWarning`, thứ tự khóa chống deadlock `stack → runtime → site`, bảng Step + Undo đầy đủ cho `site.create`, `site.enable/disable`, `site.delete`, `site.switch_php`, `stack.*`, `mounts.apply` và schema `manifest.json` cho backup (`BKP-01`).
4. [docs/testing/test-strategy.md](../testing/test-strategy.md) — Chiến lược kiểm thử 8 tầng và quy tắc an toàn môi trường dev.
5. [docs/testing/acceptance-tests.md](../testing/acceptance-tests.md) — Ánh xạ đầy đủ **17/17 kịch bản bắt buộc** (`/plan.md` §12) thành `AT-01`…`AT-17` kèm Phase, Task ID, User Flow, loại test và tiêu chí đạt.

## Kiểm chứng

- Kiểm tra toàn bộ liên kết markdown nội bộ trên thư mục `docs/`: 0 broken links.
- Đối chiếu đủ 17/17 kịch bản bắt buộc trong `/plan.md` §12.

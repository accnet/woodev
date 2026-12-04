# Evidence — DOC-03 (Design Docs)

- **Task:** DOC-03 · Design docs
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

1. [docs/design/design-system.md](../design/design-system.md) — Quy tắc thẩm mỹ developer-tool tối giản, bảng token màu Light/Dark đạt chuẩn contrast WCAG AA (Tailwind v4 `@theme` + `data-theme`), typography sans/monospace offline, spacing/density/border/shadow tiết chế, bảng inventory đầy đủ 19 reusable components trong `internal/web/components/` (khớp hoàn toàn `FND-10`), danh sách subset Lucide SVG sprite và chuẩn keyboard navigation / ARIA / `axe-core`.
2. [docs/design/wireframes.md](../design/wireframes.md) — Wireframe low-fi (ASCII) cho `AppShell` + 3 responsive breakpoints, First-Run Setup Wizard 3 bước (`ONB-04`), Websites List + empty state (`SITE-05`), Create Website Form + inline job progress (`SITE-04`), Site Details header + 6 tabs (`Overview`, `PHP`, `Database`, `Mounts`, `Logs`, `Settings`), Services + `ImpactAnalysisDialog` (`STK-04`), Runtimes (`RT-13`), Backups (`BKP-05`), Settings (`SET-01`), và Global Bottom Drawer (`Terminal` / `Logs` / `Activity`).
3. [docs/design/ui-contracts.md](../design/ui-contracts.md) — Hợp đồng giao diện cho từng màn hình (`#onboarding`, `#websites`, `#create-site`, `#site-details`, `#services`, `#runtimes`, `#backups`, `#settings`, `#bottom-drawer`): routes, view-model DTOs, đủ 5 trạng thái (`loading`, `empty`, `error`, `disabled`, `success`), hành động người dùng, quy ước HTMX target/swap/`HX-Trigger`/CSRF/`422`, SSE event names và phân tách trung thực trạng thái v0.1 vs v1.0 (không dữ liệu giả).

## Kiểm chứng đã chạy

- Kiểm tra liên kết markdown nội bộ bằng Python script: `Checked files: 6`, `Broken links: []`.
- Đối chiếu checklist AC của `DOC-03` và các task UI phụ thuộc (`FND-10`, `ONB-04`, `STK-04`, `SET-01`, `SITE-04`, `SITE-05`, `SITE-06`, `LOG-02`, `TERM-02`):
  - Đủ mọi anchor tham chiếu từ `tasks.md` (`ui-contracts.md#services`, `ui-contracts.md#create-site`).
  - Đủ mọi component yêu cầu trong `FND-10` kèm state cho trang `/_components`.
  - Mọi màn hình đều đặc tả đủ 5 trạng thái `loading / empty / error / disabled / success`.

## Chưa kiểm chứng / Chờ tiếp theo

- Kiểm chứng visual (Playwright screenshots Light + Dark + `axe-core`) sẽ chạy khi triển khai **FND-10** (sau khi `FND-01`/`FND-02` và `FND-09` merge).

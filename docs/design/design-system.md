# WooDev — Design System

> Nguồn: [/plan.md](../../plan.md) §5 · [Requirements](../product/requirements.md) (`NFR-05`) · [ADR-012](../architecture/decisions.md)
> Cập nhật lần cuối: 2026-12-05

Tài liệu này là nguồn sự thật cho thiết kế giao diện WooDev (triển khai bằng `templ` + Tailwind CSS v4 standalone CLI + HTMX + Lucide SVG sprite trong `internal/web/components/` và `web/css/`). Đủ chi tiết để triển khai trực tiếp `FND-10` và toàn bộ các task UI mà không phải phỏng đoán token hay hành vi component.

---

## 1. Nguyên tắc thẩm mỹ (Developer Tool Ethos)

1. **Data-first, không trang trí thừa:** Ưu tiên `DataTable`, list view và `KeyValue` dạng hàng ngang gọn gàng. Không lạm dụng card lồng card, đổ bóng lớn (`shadow-lg`), gradient nền hay bo góc lớn (`rounded-2xl`).
2. **Mật độ thông tin hợp lý (Compact Developer Density):** Bề mặt sạch, đường viền 1px mảnh (`border`) phân tách khu vực thay vì drop-shadow; nhìn nhanh thấy trạng thái site, PHP runtime, port và sức khỏe shared stack.
3. **Phân cấp thị giác rõ ràng:**
   - Primary: Tên website, domain truy cập, trạng thái chính, hành động chính.
   - Secondary: Slug, UID, tên DB, đường dẫn FS, timestamp, metadata kỹ thuật (dùng monospace + màu muted).
4. **Trung thực với trạng thái thật:** Phân biệt rõ **Site Status** và **Shared Service Status**. Không dùng dữ liệu giả/placeholder trong production; tính năng chưa có ở v0.1 hiển thị thông báo ngắn gọn "Available in v1.0".
5. **An toàn vận hành trong UI:** Mọi thao tác phá hủy dùng `ConfirmDestructive` (gõ slug xác nhận); mọi thay đổi shared service/runtime hiển thị **Impact Analysis** liệt kê các site bị ảnh hưởng trước khi chạy; job dài chạy bất đồng bộ với tiến độ SSE, không block điều hướng.

---

## 2. Design Tokens (Tailwind CSS v4 `@theme` & Light/Dark)

Cơ chế theme: attribute `data-theme="light" | "dark"` trên `<html>` (mặc định `system` đồng bộ qua `prefers-color-scheme` + script inline cực nhỏ trong `<head>` để tránh FOUC).

### 2.1 Color Tokens

| Semantic Token | CSS Variable | Light Value | Dark Value | Mục đích sử dụng |
|---|---|---|---|---|
| Canvas | `--bg-canvas` | `#F8FAFC` (slate-50) | `#0B0F14` | Nền tổng thể ngoài khung nội dung |
| Surface | `--bg-surface` | `#FFFFFF` | `#11161D` | Nền bảng, sidebar, panel chính, dialog |
| Surface Subtle | `--bg-subtle` | `#F1F5F9` (slate-100) | `#18202A` | Header bảng, hover row, code block, input nền nhẹ |
| Surface Elevated | `--bg-elevated` | `#FFFFFF` | `#1D2632` | Popover, dropdown, toast, bottom drawer |
| Border Default | `--border-default` | `#E2E8F0` (slate-200) | `#263140` | Đường phân tách panel, bảng, input |
| Border Strong | `--border-strong` | `#CBD5E1` (slate-300) | `#384659` | Viền input khi hover, viền nút secondary |
| Text Primary | `--text-primary` | `#0F172A` (slate-900) | `#E6EDF3` | Tiêu đề, nội dung chính |
| Text Secondary | `--text-secondary` | `#475569` (slate-600) | `#9BA7B4` | Nhãn cột, mô tả phụ, icon thường |
| Text Muted | `--text-muted` | `#64748B` (slate-500) | `#6E7B8B` | Timestamp, hint, disabled text |
| Accent Primary | `--accent` | `#2563EB` (blue-600) | `#3B82F6` (blue-500) | Primary CTA, active tab, focus ring, link |
| Accent Hover | `--accent-hover` | `#1D4ED8` (blue-700) | `#60A5FA` (blue-400) | Trạng thái hover của nút chính |
| Accent Subtle | `--accent-subtle` | `#EFF6FF` (blue-50) | `#172554` (blue-950/60) | Active nav item background, selected row |
| Status Success | `--status-ok-fg` / `--status-ok-bg` | `#15803D` / `#DCFCE7` | `#4ADE80` / `#052E16` | `ready`, `healthy`, `running`, `pass` |
| Status Warning | `--status-warn-fg` / `--status-warn-bg` | `#B45309` / `#FEF3C7` | `#FBBF24` / `#451A03` | `degraded`, `warn`, `interrupted`, `drift` |
| Status Danger | `--status-err-fg` / `--status-err-bg` | `#B91C1C` / `#FEE2E2` | `#F87171` / `#450A0A` | `error`, `failed`, `blocker`, destructive CTA |
| Status Info | `--status-info-fg` / `--status-info-bg` | `#1D4ED8` / `#DBEAFE` | `#60A5FA` / `#172554` | `provisioning`, `running job`, `info` |
| Status Neutral | `--status-muted-fg` / `--status-muted-bg` | `#475569` / `#F1F5F9` | `#94A3B8` / `#1E293B` | `disabled`, `stopped`, `unavailable` |

> **Contrast yêu cầu:** Mọi cặp foreground/background phải đạt tối thiểu WCAG AA (`≥ 4.5:1` cho chữ thường, `≥ 3:1` cho UI controls & chữ lớn).

### 2.2 Typography

- **UI Sans (`--font-sans`):** `ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif` (zero external webfont request — hoạt động 100% offline).
- **Monospace (`--font-mono`):** `"JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace` — bắt buộc dùng cho: domain/URL, slug, port, đường dẫn FS, DB name/user, UID, mã lệnh CLI, log stream và terminal.

| Role | Size / Line-height | Weight | Tracking | Dùng ở đâu |
|---|---|---|---|---|
| Page Title (`h1`) | `20px` / `28px` (`1.25rem`) | `600` | `-0.01em` | Tiêu đề trang (`Websites`, tên site) |
| Section Title (`h2`) | `15px` / `22px` (`0.9375rem`) | `600` | `0` | Nhóm thiết lập, tiêu đề dialog |
| Body / Table Cell | `13px` / `20px` (`0.8125rem`) | `400` | `0` | Nội dung chính, ô bảng dữ liệu |
| UI Control / Label | `13px` / `18px` (`0.8125rem`) | `500` | `0` | Nút bấm, tab, nhãn form |
| Table Header / Eyebrow | `11px` / `16px` (`0.6875rem`) | `600` | `+0.04em` (uppercase) | `<th>`, tiêu đề nhóm sidebar |
| Technical Meta / Badge | `12px` / `16px` (`0.75rem`) | `500` | `0` | Badge, hint, đường dẫn phụ |
| Code / Log Line | `12px` / `18px` (`0.75rem`) | `400` | `0` | `LogViewer`, `CodeBlock`, `xterm.js` |

### 2.3 Spacing, Density & Borders

- **Base grid:** `4px` (`0.25rem`).
- **Layout dimensions:**
  - Sidebar width: `220px` (desktop), thu gọn `56px` (icon-only ở compact), slide-over ở `< 768px`.
  - Top bar height: `48px` (`3rem`).
  - Bottom drawer: mặc định thu gọn thành thanh `32px` (chỉ hiện tabs + active job badge); khi mở cao `280px` (kéo resize `180px`–`65vh`).
  - Page container padding: `20px 24px` (max-width không giới hạn cứng cho bảng dữ liệu; form/settings giới hạn `max-w-3xl` để dễ đọc).
- **Density chuẩn:**
  - Table header height: `36px`.
  - Table row height: `44px` (single-line) hoặc `52px` (2 dòng tên + domain).
  - Input / Button `md` height: `34px`; `sm` height: `28px`.
- **Border radius (tiết chế):**
  - Input, Button, Dropdown, Surface panel: `6px` (`rounded-md`).
  - Badge, Code inline, Checkbox: `4px` (`rounded`).
  - Status dot: `9999px` (`rounded-full`, kích thước `8px`).
- **Shadows (tối giản):**
  - Surface & Table: **không shadow**, dùng `1px solid var(--border-default)`.
  - Dropdown / Toast: `0 4px 12px rgb(0 0 0 / 0.08)` (dark: `0 4px 16px rgb(0 0 0 / 0.45)`).
  - Modal Dialog: `0 12px 32px rgb(0 0 0 / 0.16)` kèm backdrop `rgb(15 23 42 / 0.45)`.

---

## 3. Reusable Component Inventory (`internal/web/components/`)

Mọi màn hình **chỉ được dùng** các component chuẩn dưới đây; không tự định nghĩa lại markup button/table/modal riêng trong từng module. Trang dev-only `/_components` phải render toàn bộ component này ở mọi trạng thái để chụp Playwright light + dark (`FND-10`).

| Component | Variants / Props chính | States bắt buộc | Ghi chú triển khai |
|---|---|---|---|
| `AppShell` | `ActiveNav`, `StackHealth`, `ActiveJobCount`, `DrawerOpen`, `Theme` | Normal, Stack degraded banner, Docker unreachable banner, Drawer collapsed/expanded | Sidebar 5 mục (`Websites`, `Services`, `Runtimes`, `Backups`, `Settings`), TopBar, Main slot, BottomDrawer |
| `Button` | `Variant` (`primary`, `secondary`, `ghost`, `danger`), `Size` (`sm`, `md`), `Icon`, `Type` | Default, Hover, Focus, Active, Loading (spinner + `aria-busy`), Disabled | Dùng `hx-disabled-elt="this"` cho HTMX submit |
| `IconButton` | `Icon`, `Label` (bắt buộc cho `aria-label` + tooltip), `Variant`, `Size` | Default, Hover, Focus, Disabled | Kích thước hit-target tối thiểu `28×28px` (table) hoặc `34×34px` (toolbar) |
| `Field` | `Label`, `Name`, `Hint`, `Error`, `Required` | Default, Error (viền đỏ + message có `role="alert"`), Disabled | Wrapper chuẩn cho `Input`, `Select`, `Toggle` |
| `Input` | `Type` (`text`, `password`, `number`, `search`), `Mono`, `Prefix`, `Suffix` | Default, Focus, Invalid, Readonly, Disabled | Hỗ trợ suffix tĩnh như `.localhost` |
| `Select` | `Options`, `Selected`, `Disabled` | Default, Focus, Invalid, Disabled | Native `<select>` styled nhất quán cho a11y & bàn phím |
| `Toggle` | `Checked`, `Label`, `Description`, `Loading` | Off, On, Loading, Disabled | `<button role="switch" aria-checked="...">` |
| `DataTable` | `Columns` (sortable), `Rows`, `SortBy`, `SortDir`, `FilterToolbar`, `EmptyState`, `ErrorState` | Loading (skeleton rows), Empty (CTA), Error (Retry), Populated, Updating | Sticky header, sort bằng `<a/button>` HTMX cập nhật `<tbody>` + URL query |
| `StatusBadge` | `Tone` (`ok`, `warn`, `err`, `info`, `muted`), `Label`, `Dot`, `Pulse` (cho `running`/`provisioning`) | 5 tone + pulse animation (tôn trọng `prefers-reduced-motion`) | Hiển thị nhất quán trạng thái site, service, job, preflight |
| `Tabs` | `Items` (`ID`, `Label`, `Href`, `Badge`, `Disabled`, `UnavailableNote`), `ActiveID` | Active, Inactive, Hover, Focus, Unavailable (hiển thị tag `v1.0` trung thực, vẫn click xem trạng thái hoặc rõ lý do) | Underline 2px accent; hỗ trợ phím mũi tên trái/phải |
| `Dialog` | `ID`, `Title`, `Size` (`sm`, `md`, `lg`), `Closeable` | Closed, Open, Submitting | Dùng native `<dialog>` với focus trap + phím `Esc` đóng |
| `ConfirmDestructive` | `Title`, `WillDelete[]`, `WillKeep[]`, `ConfirmToken` (slug), `ExtraCheckbox`, `PostURL`, `Target` | Locked (chưa gõ đúng token), Ready, Submitting, Error | Nút confirm `danger` chỉ enable khi input khớp chính xác `ConfirmToken` |
| `ImpactAnalysisDialog` | `ActionTitle`, `TargetService`, `AffectedSites[]`, `DowntimeNote`, `PostURL` | Open, Submitting | Bắt buộc trước khi restart/stop shared service, đổi runtime settings hoặc thêm external mount |
| `Toast` | `Tone`, `Title`, `Message`, `ActionLabel/Href`, `Dismissible` | Enter, Visible, Dismissed | Stack góc dưới-phải (trên thanh drawer); error toast không tự biến mất |
| `ProgressBar` | `Percent` (`0..100`), `Indeterminate`, `Tone` | Determinate, Indeterminate, Complete, Failed | Kèm `role="progressbar"` + `aria-valuenow` |
| `JobProgress` | `JobID`, `Title`, `Status`, `Steps[]` (`Name`, `Status`, `Duration`, `OutputTail`), `CanCancel`, `CanRetry` | Queued, Running (SSE), Succeeded, Failed, Rolling back, Interrupted | Dùng chung trong onboarding, create site inline, và Activity detail |
| `KeyValue` | `Items[]` (`Key`, `Value`, `Mono`, `Secret`, `Copyable`, `Href`) | Normal, Secret masked/revealed, Copied feedback | Dùng trong Site Overview, DB info, Diagnostics |
| `CodeBlock` & `CopyButton` | `Content`, `Language`, `Copyable` | Default, Copied (`✓ Copied` 2 giây) | Dùng cho lệnh `sudo woodev hosts apply`, PowerShell script, `launch.json`, logs |
| `LogViewer` | `Sources[]`, `SelectedSource`, `Follow`, `LevelFilter`, `Query`, `DownloadURL`, `StreamURL` | Connecting, Streaming, Paused, Empty (chưa có log), Error (disconnected + Reconnect) | Dùng chung ở Site → Logs, Services → Logs, và Bottom Drawer → Logs |

---

## 4. Icon Set (Lucide SVG Sprite Subset)

Toàn bộ icon được đóng gói vào 1 file SVG sprite duy nhất (`web/assets/lucide-sprite.svg`, `go:embed`, kích thước chuẩn `16px` stroke `1.75` cho UI và `14px` cho badge/inline).

**Danh sách icon chuẩn:**
- **Navigation:** `globe` (Websites), `server` (Services), `cpu` (Runtimes), `archive` (Backups), `settings` (Settings), `terminal` (Terminal), `scroll-text` (Logs), `activity` (Activity).
- **Actions:** `plus`, `play`, `square` (stop), `rotate-cw` (restart/retry), `trash-2`, `external-link`, `folder-open`, `code-2` (IDE), `copy`, `check`, `eye`, `eye-off`, `download`, `upload`, `search`, `filter`, `arrow-up-down`, `chevron-down`, `chevron-right`, `x`, `more-horizontal`, `wrench` (fix/repair), `shield-check` (TLS/verify).
- **Status & Theme:** `check-circle-2`, `alert-triangle`, `x-circle`, `info`, `loader-2` (spin), `sun`, `moon`, `monitor` (system theme), `panel-bottom-open`, `panel-bottom-close`.

---

## 5. Keyboard Navigation & Accessibility (A11y)

1. **Focus Indicator:** Mọi phần tử tương tác dùng `focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--accent)]`. Không bao giờ `outline-none` mà không có thay thế.
2. **Global Keyboard Shortcuts** (chỉ kích hoạt khi focus không nằm trong `<input>`, `<textarea>`, `<select>` hoặc `xterm.js`):
   - `g w` → Websites · `g s` → Services · `g r` → Runtimes · `g b` → Backups · `g ,` → Settings
   - `/` → Focus ô tìm kiếm của trang hiện tại
   - `` Ctrl+` `` → Bật/tắt Global Bottom Drawer
   - `Esc` → Đóng dialog/popover đang mở hoặc blur search
3. **ARIA & Live Regions:**
   - Toast container dùng `aria-live="polite"` (hoặc `assertive` cho lỗi nghiêm trọng).
   - Job progress status dùng `aria-live="polite"`.
   - Status không chỉ truyền đạt bằng màu sắc: luôn đi kèm **chữ rõ ràng** và/hoặc icon khác biệt.
4. **Reduced Motion:** Khi `prefers-reduced-motion: reduce`, tắt animation pulse và chuyển cảnh drawer tức thì.
5. **Automated Baseline:** Mọi màn hình chính và `/_components` phải chạy kiểm tra `axe-core` trong Playwright với **0 lỗi Critical/Serious** (nhãn form, contrast, landmark `<nav>`/`<main>`/`<header>`, thứ tự heading).

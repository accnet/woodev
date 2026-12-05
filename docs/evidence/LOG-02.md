# Evidence — LOG-02: Shared LogViewer UI (Site Logs Tab, Services, Global Bottom Drawer)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/LOG-02-log-viewer-ui` (`/home/accnet/woodev-gemini-LOG-02`)

## Summary of Changes
- Implemented reusable `components.LogViewer` (`internal/web/components/log_viewer.templ`) with:
  - Source selector, server-side minimum level filter (`all|warn|error`), debounced search filter, Follow/Pause toggle, Clear, Download link, live status indicator, and highlighted INFO / WARN / ERROR monospace viewport (capped at 2000 DOM lines).
- Added SSE lifecycle controller in `web/assets/woodev.js` (`mountLogViewer` / `initLogViewers` / `cleanupDetachedLogViewers`) using safe `textContent` rendering (zero XSS) and automatic `EventSource` cleanup across HTMX swaps.
- Wired `LogViewer` into all 3 locations required by `LOG-02`:
  1. **Site Details → Logs tab** (`internal/web/views/site_detail.templ`) scoped to the site's 4 logs (`php-error`, `wp-debug`, `nginx-error`, `nginx-access`).
  2. **Services page** (`internal/web/views/services.templ`): `Logs` action per running service opening the Bottom Drawer onto `service:<name>`.
  3. **Global Bottom Drawer** (`internal/web/components/shell.templ` → `GET /logs/drawer`).
- Added Playwright E2E test (`internal/web/log_viewer_playwright_test.go`).

## Visual Review
- Captured and visually inspected `test-results/log02-light.png` and `test-results/log02-dark.png`: crisp INFO/WARN/ERROR row highlighting, aligned toolbar controls, zero console/5xx errors.

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-LOG-02 && ./scripts/ci-local.sh ci && go test -v -tags=integration -run TestLogViewerPlaywright ./internal/web
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
[OK] Local CI passed (assets=a7d1035e515c).
=== RUN   TestLogViewerPlaywrightRealtimePHPErrorAndDrawer
--- PASS: TestLogViewerPlaywrightRealtimePHPErrorAndDrawer (1.84s)
PASS
ok  	github.com/accnet/woodev/internal/web	1.839s
```

Verified in Chromium via Playwright:
1. Appending a live PHP Fatal error to `sites/shop-logs/logs/php-error.log` while the Logs tab is open streams it in realtime with `data-log-level="error"` highlighting.
2. Selecting `Errors only` filters out INFO/WARN lines server-side while keeping the Fatal error.
3. Follow/Pause toggle switches live/paused state cleanly.
4. Clicking the Bottom Drawer `Logs` tab mounts the shared `#drawer-log-viewer`.

## Unverified / Notes
- `go test -race` skipped because host lacks `gcc`.

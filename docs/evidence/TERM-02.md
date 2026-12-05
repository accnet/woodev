# Evidence — TERM-02 (Terminal UI — xterm.js Bottom Drawer)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/TERM-02-terminal-ui`

## Summary of Implementation

- Embedded vendored `/assets/xterm.css`, `/assets/xterm.min.js`, and `/assets/xterm-addon-fit.min.js` in `internal/web/components/shell.templ` and wired the Bottom Drawer `Terminal` tab to `GET /terminal/drawer`.
- Created `internal/web/components/terminal_drawer.templ` (`components.TerminalDrawer`) and `Server.handleTerminalDrawer` (`internal/web/terminal_handlers.go`):
  - Ready-site selector, **+ Terminal**, **WP-CLI**, **Copy**, **Paste**, and **Reconnect** toolbar actions.
  - Multi-tab terminal session strip with per-tab live connection status dot and close (`×`) button.
  - Contextual **WP-CLI** quick-command strip (`wp option get home`, `wp plugin list`, `wp user list`, `wp cache flush`, `wp --info`) when an active tab is in WP-CLI mode.
- Added quick **Terminal** and **WP-CLI** buttons to Site Details (`internal/web/views/site_detail.templ`) that open the Bottom Drawer directly into a live non-root container shell for the site.
- Built the multi-tab xterm.js controller in `web/assets/woodev.js`:
  - `FitAddon` + `ResizeObserver` sending JSON `{"type":"resize","cols":...,"rows":...}` control frames over `WS /terminal/site/{slug}`.
  - Live Light/Dark xterm theme synchronization with `data-theme`.
  - Copy/Paste (`Ctrl+Shift+C` / `Ctrl+Shift+V` without sending `SIGINT`, plus toolbar Copy/Paste buttons).
  - Guaranteed WebSocket & terminal disposal on tab close, drawer switch, and `beforeunload`.

## Commands Run & Results

1. **Local CI (`./scripts/ci-local.sh ci`):**
   - `templ generate`, Tailwind CSS v4 standalone build, `golangci-lint` (`0 issues`), all unit tests PASS, reproducible build PASS (`assets=ba192745574b`).
2. **Unit Test (`internal/web/terminal_drawer_test.go`):**
   - `TestTerminalDrawerHandler`: verified ready-only site filtering, default `auto-open=false`, and `?slug=shop-ready&mode=wp` auto-open behavior — PASS.
3. **Real-Stack Playwright Integration Test (`go test -v -tags=integration -run TestTerminalUIPlaywrightWPCLIOptionGetHome ./internal/app/...`):**
   - Booted real `app.Daemon` + isolated 5-container Docker Compose stack (`woodev-test-gemini-term02-*`), provisioned real WordPress site `term-shop`.
   - Playwright opened `/sites/term-shop`, clicked `WP-CLI`, verified Bottom Drawer opened and rendered xterm.js with `[WooDev WP-CLI]` hint banner.
   - Typed `wp option get home` + `Enter` inside xterm.js → verified real WP-CLI printed `http://term-shop.localhost:<httpPort>` inside `.xterm-rows`.
   - Opened second tab (`+ Terminal`), switched between tabs, toggled Dark theme, captured screenshots, closed both tabs, and verified `0` leaked `bash` processes inside `php-8.3` container.
   - Result: `--- PASS: TestTerminalUIPlaywrightWPCLIOptionGetHome (20.67s)` with 0 console errors.
4. **Visual Screenshot Inspection:**
   - Inspected `test-results/term02-light.png` and `test-results/term02-dark.png` via `read_file`: verified clean alignment, crisp Light/Dark xterm palettes, visible multi-tab strip, WP-CLI quick-command buttons, and real `wp option get home` output.

## Unverified / Notes

- Host lacks `gcc`, so Go unit tests ran without `-race` (logged in `progress.md` → `Needs human`).

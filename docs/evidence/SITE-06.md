# Evidence — SITE-06: Site Details & Overview UI

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/SITE-06-site-details-overview` (`/home/accnet/woodev-gemini-SITE-06`)

## Summary of Changes
- Implemented `internal/web/views/site_detail.templ` and `internal/web/site_detail_handlers.go`:
  - Site Header: breadcrumb, Name, Kind pill, separated Status badge + shared-stack `DependencyWarning` alert banner, and quick actions (`Open Site`, `WP Admin`, `Mailpit`, `Enable`/`Disable`, `Delete` opening `ConfirmDestructive`).
  - HTMX Tab Bar (`Overview`, `PHP`, `Database`, `Mounts`, `Logs`, `Settings`) swapping `#site-tabs-and-panel` with `hx-push-url`; tabs outside MVP scope display honest `"Available in v1.0"` / Phase P4 status messages with zero fake placeholder data.
  - Overview Cards:
    - **URLs & Tools:** Website URL, WP Admin URL, Mailpit Inbox URL (`MAIL-01`) with Copy buttons.
    - **Credentials & Database:** Masked WP Admin Password and MariaDB Password (never leaked in initial HTML); server-side audit-logged `POST /sites/{slug}/secrets/reveal` revealing on demand + Copy.
    - **Paths & Runtime:** Site Directory, Document Root, Logs, Custom Nginx/PHP paths, PHP runtime, UID, Redis DB index, and `Fix Permissions` button (`POST /sites/{slug}/fix-permissions` → `site.Orchestrator.FixPermissions`).
    - **WordPress Debug & Environment:** Live `WP_DEBUG`, `WP_DEBUG_LOG`, `WP_DEBUG_DISPLAY`, `WP_ENVIRONMENT_TYPE` form saving via `POST /sites/{slug}/wp-debug` (`wp config set`).
- Wired `SiteDetailsExtras` on `web.Server` and `Daemon`.
- Added Playwright E2E test (`internal/web/site_detail_playwright_test.go`).

## Visual Review
- Captured and visually inspected `test-results/site06-light.png` and `test-results/site06-dark.png` (2x2 card layout, single-line header buttons, clean contrast in both themes, 0 console/HTTP errors).
- Refined tab HTMX swap target to `#site-tabs-and-panel` so the active tab underline updates cleanly on HTMX tab switches.

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-SITE-06 && ./scripts/ci-local.sh ci && go test -v -tags=integration -run TestSiteDetailsOverviewPlaywright ./internal/web
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
=== [3/4] Unit & Import-Graph Tests ===
ok  	github.com/accnet/woodev/internal/web	0.124s
[OK] Local CI passed (assets=9950544112d1).
=== RUN   TestSiteDetailsOverviewPlaywrightAndScreenshots
--- PASS: TestSiteDetailsOverviewPlaywrightAndScreenshots (1.80s)
PASS
ok  	github.com/accnet/woodev/internal/web	1.801s
```

## Unverified / Notes
- `go test -race` skipped because host lacks `gcc`.

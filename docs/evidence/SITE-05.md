# Evidence — SITE-05: Websites List UI (DataTable, Search, Filter, Sort, SSE & ConfirmDestructive)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/SITE-05-websites-list` (`/home/accnet/woodev-gemini-SITE-05`)

## Summary of Changes
- Implemented `internal/web/views/sites_list.templ` replacing the temporary `/sites` placeholder:
  - Full Websites DataTable displaying Website (Name + Kind pill + Slug), Domain (clickable URL when active, muted when disabled), PHP runtime pill, separated Status badge + shared-service `DependencyWarning` (`degraded: database service stopped`), Created time, and Quick Actions (`Open`, `Admin`, `Enable`/`Disable`, `Delete` opening `ConfirmDestructive`).
  - Search input (`/` keyboard shortcut), Status filter, PHP runtime filter, Sort selector (`Newest`, `Name A–Z`, `Domain`, `Status`), and empty states for both 0 total sites and 0 filter matches ("Clear filters").
  - Live SSE refresh on `woodev:sites-refresh` and `woodev:services-refresh` (`GET /sites/table`).
- Added `GET /sites`, `GET /sites/table`, and `GET /sites/{slug}/delete-dialog` (`ConfirmDestructive` with typed slug confirmation, "Will delete" vs "Will keep" lists, and pre-delete DB export checkbox) in `internal/web/sites_handlers.go` and `internal/web/server.go`.
- Added Playwright E2E test (`internal/web/sites_list_playwright_test.go`).

## Visual Review & Polish
- Captured & visually reviewed `test-results/site05-empty.png`, `test-results/site05-light.png`, and `test-results/site05-dark.png`.
- Caught and fixed subtle idle opacity on `#sites-loading-bar` (`opacity-0 [&.htmx-request]:opacity-100`).

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-SITE-05 && ./scripts/ci-local.sh ci && go test -v -tags=integration -run TestWebsitesListPlaywright ./internal/web
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
=== [3/4] Unit & Import-Graph Tests ===
ok  	github.com/accnet/woodev/internal/web	0.125s
[OK] Local CI passed (assets=47b3e75519b7).
=== RUN   TestWebsitesListPlaywright0And1And20SitesAndKeyboard
--- PASS: TestWebsitesListPlaywright0And1And20SitesAndKeyboard (4.20s)
PASS
ok  	github.com/accnet/woodev/internal/web	4.204s
```

Verified in Chromium via Playwright:
- **0 sites:** Empty state + "Create Website" CTA rendered cleanly.
- **1 site with MariaDB stopped:** Site row shows separated `degraded: database service stopped` warning without marking site failed.
- **20 sites:** `/` keyboard shortcut focuses search input, searching `shop-15` narrows to 1 row, status filter `disabled` narrows to 4 rows, Delete button opens `ConfirmDestructive` modal requiring exact slug typing before enabling submit, Escape closes modal, 0 console/5xx errors in Light & Dark themes.

## Unverified / Notes
- `go test -race` skipped because host lacks `gcc`.

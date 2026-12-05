# Evidence — SITE-04: Create Website Form UI

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/SITE-04-create-site-form` (`/home/accnet/woodev-gemini-SITE-04`)

## Summary of Changes
- Implemented `internal/web/views/site_create.templ` matching `docs/design/ui-contracts.md#create-site`:
  - Simple form: Website Name (auto-suggesting slug via `data-slug-source` in `web/assets/woodev.js`), Slug + Domain Suffix (`.localhost` default / `.test`), live HTMX inline validation (`POST /sites/validate` → `Available` preview URL or `Invalid` alert), and Template Kind cards (WordPress / WooCommerce / Blank PHP).
  - Expandable Advanced Options (`<details>`): WordPress Version, PHP Runtime, Admin Username, Admin Email, `WP_DEBUG` toggle.
  - Stack-stopped precondition banner (`ErrorBanner` + "Open Services" CTA + disabled submit button).
  - Non-blocking `SiteCreateProgressPanel`: streams live `JobProgress` via SSE (`GET /sites/new/job/{id}`), transitions to **Website Ready** summary box (Site URL, WP Admin URL, one-time password Reveal/Hide & Copy, Go to Site Details / Open Site) on success, or **Failed & Rolled Back** banner with failed step + "Edit Form & Try Again" on failure.
- Added HTTP routes (`GET /sites/new`, `POST /sites/validate`, `POST /sites`, `GET /sites/new/job/{id}`) in `internal/web/server.go` and `internal/web/sites_handlers.go`.
- Enhanced `web/assets/woodev.js` to swap 409 conflict fragments inline, auto-slugify site name, and toggle `Reveal`/`Hide` label on secret reveal buttons.
- Added unit tests (`internal/web/site_create_test.go`) and Playwright E2E test (`internal/web/site_create_playwright_test.go`).

## Visual Review & Polish
- Captured & visually reviewed `test-results/site04-light.png`, `test-results/site04-dark.png`, and `test-results/site04-success.png`.
- Caught and fixed two visual details during screenshot review:
  1. Added `shrink-0 whitespace-nowrap` to "Back to Websites" button so it stays single-line.
  2. Toggled secret reveal button text between `Reveal` and `Hide` in `web/assets/woodev.js`.

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-SITE-04 && ./scripts/ci-local.sh ci && go test -v -tags=integration -run TestSiteCreateFormPlaywright ./internal/web
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
=== [3/4] Unit & Import-Graph Tests ===
ok  	github.com/accnet/woodev/internal/web	0.123s
[OK] Local CI passed (assets=494d4927befa).
=== RUN   TestSiteCreateFormPlaywrightFlowsAndScreenshots
--- PASS: TestSiteCreateFormPlaywrightFlowsAndScreenshots (2.85s)
PASS
ok  	github.com/accnet/woodev/internal/web	2.856s
```

## Unverified / Notes
- `go test -race` skipped because host lacks `gcc`.

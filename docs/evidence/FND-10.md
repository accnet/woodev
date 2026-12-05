# Evidence — FND-10: Design system & layout shell

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/FND-10-design-system`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, templ v0.3.1118, tailwindcss v4.3.5, golangci-lint v2.15.0, Playwright Chromium 1.65.2

## Deliverables

- `web/assets/woodev.js`: client utilities (Light/Dark/System theme persistence, HTMX 422 swap handling, toast container, `ConfirmDestructive` live token validation, copy/reveal helpers, bottom drawer toggle + keyboard shortcuts `` Ctrl+` ``, `/`, `Esc`).
- `internal/web/components/`:
  - `shell.templ`: `Layout` (Skip link, `TopBar`, `Sidebar`, `<main#main-content>`, `BottomDrawer`, `#modal-root`, `#toast-container`).
  - `primitives.templ`: `Icon`, `Button`, `StatusBadge`, `Card`, `Tabs`, `Toast`, `EmptyState`, `ErrorBanner`, `CopyableField`, `LogViewer`, `TerminalContainer`.
  - `forms.templ`: `FormInput`, `FormSelect`, `FormToggle`.
  - `table.templ`: `DataTable`, `DataTableSkeleton`, `DataTableEmpty`.
  - `dialogs.templ`: `Modal`, `ConfirmDestructive`, `ImpactAnalysisDialog`.
  - `job_progress.templ`: `JobProgress`, `JobDrawerList`.
  - `showcase.templ`: `/_components` dev-only component showcase rendering loading, empty, error, disabled, and success states.
  - `components_test.go`: Go render tests verifying all components, ARIA landmarks, and state markup.
- `internal/web/dev_routes.go`: `RegisterDevRoutes()` exposing `/_components`.
- `internal/web/showcase_integration_test.go`: Playwright integration test verifying Light/Dark visual rendering, landmarks/labels a11y, zero console errors, zero HTTP ≥ 400 responses.
- `scripts/ci-local.sh`: fixed `do_test` and `do_test_int` so explicit package arguments override the default `./...`.

## Commands & Results

### 1. Local CI (codegen, Tailwind CSS, golangci-lint + depguard, unit tests, reproducible build)
```bash
./scripts/ci-local.sh ci
```
Result:
- `golangci-lint run ./...`: **0 issues**
- `go test -timeout 60s ./...`: **PASS** (all packages including `internal/web` and `internal/web/components`)
- Reproducible build: `assets=ab9dd1f9b442` identical across two consecutive builds.

### 2. Playwright Visual & Accessibility Verification (Light + Dark)
```bash
./scripts/ci-local.sh test-integration ./internal/web -run TestShowcasePlaywrightLightDarkAndA11y
```
Result:
```text
=== RUN   TestShowcasePlaywrightLightDarkAndA11y
    showcase_integration_test.go:104: A11Y_ISSUES=[]
        CONSOLE_ERRORS=[]
        FAILED_REQS=[]
--- PASS: TestShowcasePlaywrightLightDarkAndA11y (1.50s)
PASS
```
Screenshots generated and visually inspected via image viewer:
- `test-results/fnd10-light.png` (Light theme, collapsed drawer): crisp typography, aligned top bar/sidebar/table, clear validation error styling and badges.
- `test-results/fnd10-dark.png` (Dark theme, expanded drawer): high-contrast dark surfaces, readable badges/inputs/selects, clear drawer separation.

## Unverified / Notes

- `go test -race` was not executed because `gcc` is not installed on the host (logged in `docs/planning/progress.md` → Needs human).
- Screenshots in `test-results/` are ignored by `.gitignore` and not committed.

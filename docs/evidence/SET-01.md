# Evidence — SET-01: Settings (subset MVP)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/SET-01-settings-mvp`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, templ v0.3.1118, tailwindcss v4.3.5, golangci-lint v2.15.0, Playwright Chromium 1.65.2

## Deliverables

- `internal/web/views/settings.templ`: `SettingsPage`, `SettingsContent`, `settingsRestartModal` (read-only workspace/backups paths, ports read-only when `HasSites > 0` with v1.0 migration explanation, editable with restart-impact confirmation modal when `HasSites == 0`, default domain suffix, default PHP, appearance, auto-start toggle, sanitized environment diagnostics with Copy button).
- `internal/web/settings_handlers.go`: narrow `SettingsService` interface + `GET /settings`, `POST /settings` (422 field validation, restart confirmation guard, toast trigger).
- `internal/app/daemon.go`: wired `LoadSettings`, `SitesCount`, `SaveSettings`, `DiagnosticsText`.
- `web/assets/woodev.js`: fixed toast surface styling (`bg-[var(--bg-elevated)]`, solid border, tone left-accent border, shadow-lg) caught during visual screenshot review.
- `internal/app/settings_ui_integration_test.go`: Playwright E2E test verifying read-only workspace path, port change triggering `Shared Stack Restart Required` confirmation modal, save persistence into SQLite, and Light/Dark screenshots.

## Commands & Results

### 1. Local CI
```bash
./scripts/ci-local.sh ci
```
Result: `golangci-lint` **0 issues**, all unit tests **PASS**, reproducible build **PASS** (`assets=5a375e20f8ba`).

### 2. Playwright Settings Flow (Light + Dark)
```bash
./scripts/ci-local.sh test-integration ./internal/app -run TestSettingsPagePlaywrightImpactAndReadOnlyPorts
```
Result:
```text
=== RUN   TestSettingsPagePlaywrightImpactAndReadOnlyPorts
    settings_ui_integration_test.go:130: SETTINGS_OK=true CONSOLE_ERRORS=[] FAILED_REQS=[]
--- PASS: TestSettingsPagePlaywrightImpactAndReadOnlyPorts (1.67s)
PASS
```
Visually inspected `test-results/set01-light.png` & `test-results/set01-dark.png` before and after toast styling fix: solid elevated toast with green left border, clean form layout and contrast in both Light and Dark modes.

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

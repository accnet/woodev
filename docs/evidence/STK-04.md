# Evidence — STK-04: Services page

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/STK-04-services-page`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, templ v0.3.1118, tailwindcss v4.3.5, golangci-lint v2.15.0, Playwright Chromium 1.65.2

## Deliverables

- `internal/web/views/services.templ`: `ServicesPage`, `ServicesContent`, `ServicesTableWrap` (all 5 states: loading/active job, empty/uninitialized CTA, Docker unreachable error banner + per-service `LastError`, disabled buttons while stack job busy, live SSE table refresh).
- `internal/web/services_handlers.go`: narrow `StackService` interface + routes `GET /services`, `GET /services/table`, `GET /services/{name}/impact`, `POST /services/{name}/{start|stop|restart}`, `POST /stack/{start|stop|restart}`.
- `internal/app/daemon.go`: wired `stack.Manager`, `stack.Watcher`, `settings.Service`, and `web.StackService` (including SQLite-backed `ServiceImpact` querying affected enabled sites).
- `internal/web/services_test.go`: unit tests covering empty/uninitialized, Docker unreachable error banner, unexpected stopped row, impact dialog, and restart POST trigger.
- `internal/app/services_ui_integration_test.go`: Playwright E2E test verifying Restart `php-8.3` → `ImpactAnalysisDialog` listing dependent site `My Shop (my-shop.localhost:8080)` → confirm → live SSE `JobProgress` reaching `succeeded` (100%) + Light/Dark screenshots.

## Commands & Results

### 1. Local CI
```bash
./scripts/ci-local.sh ci
```
Result: `golangci-lint` **0 issues** (`depguard` clean), all unit tests **PASS**, reproducible build **PASS** (`assets=c112845094e6`).

### 2. Playwright Impact Analysis & Restart Flow (Light + Dark)
```bash
./scripts/ci-local.sh test-integration ./internal/app -run TestServicesPagePlaywrightImpactAndRestartJob
```
Result:
```text
=== RUN   TestServicesPagePlaywrightImpactAndRestartJob
    services_ui_integration_test.go:176: CONSOLE_ERRORS=[] FAILED_REQS=[]
--- PASS: TestServicesPagePlaywrightImpactAndRestartJob (2.26s)
PASS
```
Visually inspected 3 screenshots via image viewer:
- `test-results/stk04-impact.png`: ImpactAnalysisDialog listing `My Shop (my-shop.localhost:8080)` clearly over the services table.
- `test-results/stk04-light.png` & `test-results/stk04-dark.png`: completed `service.restart · php-8.3` card + 5-service table with clean typography and contrast in both Light and Dark themes.

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

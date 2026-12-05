# Evidence — FND-11: SSE & job progress UI

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/FND-11-sse-job-ui`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, templ v0.3.1118, tailwindcss v4.3.5, golangci-lint v2.15.0, Playwright Chromium 1.65.2

## Deliverables

- `internal/web/sse.go`: `GET /events?topics=jobs,sites,services&job_id=...` SSE handler with topic/job filtering, immediate `connected` event, `retry: 1000`, 15s `: ping` heartbeat, and immediate shutdown teardown via `sseDone` channel.
- `internal/web/jobs_handlers.go`: `JobService` interface + `GET /jobs/drawer` (with `list_only=1` partial refresh), `GET /jobs/badge`, `GET /jobs/{id}`, `POST /jobs/{id}/cancel` returning live `JobProgress` + `HX-Trigger` toasts/refresh.
- `internal/web/security.go`: HMAC-SHA256 signed session cookie verification (`issueSignedSession` / `verifySignedSession`) so authenticated browser tabs automatically survive daemon restarts and seamlessly reconnect SSE without losing CSRF protection.
- `internal/web/components/job_progress.templ` & `shell.templ`: `ActivityDrawer`, `ActivityDrawerList`, `TopBarJobsBadge`, `JobsDemoPage`, `#sse-disconnect-banner`, `data-sse-enabled`.
- `web/assets/woodev.js`: shared `EventSource("/events?topics=jobs,sites,services")` client with reconnect backoff, `connected` resync, debounced `JobUpdated` widget refresh, and `SiteStatusChanged`/`ServiceStatusChanged` event dispatch.
- `internal/web/dev_routes.go`: dev-only `GET /_jobs-demo` and `POST /_dev/demo-job` running a real persisted 4-step `jobs.Engine` job.
- `internal/web/sse_jobs_test.go` & `internal/app/sse_integration_test.go`: unit + HTTP SSE multi-client + Playwright multi-tab & server-restart reconnect tests.

## Commands & Results

### 1. Local CI (codegen, Tailwind CSS, golangci-lint + depguard, unit tests, reproducible build)
```bash
./scripts/ci-local.sh ci
```
Result:
- `golangci-lint run ./...`: **0 issues** (`depguard` verified `internal/web` does not import `internal/store` or `internal/docker`)
- `go test -timeout 60s ./...`: **PASS** (`internal/web` 0.122s, `internal/web/components` 0.003s)
- Reproducible build: `assets=10b6ed421cae` identical across two consecutive builds.

### 2. Real SQLite + `jobs.Engine` + Multi-Tab SSE & Server-Restart Reconnect Integration Tests
```bash
./scripts/ci-local.sh test-integration ./internal/app
```
Result:
```text
=== RUN   TestHTTPSSERealJobAndMultiClient
--- PASS: TestHTTPSSERealJobAndMultiClient (0.27s)
=== RUN   TestPlaywrightDemoJobAndSSEReconnect
    sse_integration_test.go:278: RECONNECT_OK=true BANNER_HIDDEN=true CONSOLE_ERRORS=[]
--- PASS: TestPlaywrightDemoJobAndSSEReconnect (4.31s)
PASS
ok  	github.com/accnet/woodev/internal/app	4.587s
```

### 3. Visual Verification
Inspected both screenshots via image viewer:
- `test-results/fnd11-light.png`: Light theme, completed 4-step demo job (100%, step durations + monospace log tails) + live Activity drawer populated below.
- `test-results/fnd11-dark.png`: Dark theme, high-contrast progress bar, badges, log panels, and Activity drawer.

## Unverified / Notes

- `go test -race` pending host `gcc` installation (logged in `docs/planning/progress.md` → Needs human).

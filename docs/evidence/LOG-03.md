# Evidence — LOG-03: Activity & Job Detail Page with Retry / Resume / Rollback

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/LOG-03-activity-job-detail` (`/home/accnet/woodev-gemini-LOG-03`)

## Summary of Changes
- Added `Engine.Retry`, `Engine.Resume`, and `Engine.Rollback` in `internal/jobs/recovery.go` wired through `Daemon` (`internal/app/daemon.go`) to `web.JobActionService`.
- Extended `components.JobProgress` (`internal/web/components/job_progress.templ`) with contextual `Resume`, `Rollback`, and `Retry` HTMX buttons that swap `#job-progress-<id>` in place.
- Implemented dedicated Activity & Jobs page `GET /jobs` (`internal/web/views/jobs.templ`, `internal/web/jobs_handlers.go`, `internal/web/server.go`) plus `POST /jobs/{id}/{retry,resume,rollback}` endpoints.
- Added Playwright E2E test (`internal/web/activity_jobs_playwright_test.go`).

## Visual Review
- Captured and visually inspected `test-results/log03-light.png` and `test-results/log03-dark.png`: crisp master-detail layout, clear step output & error details, single-line `Resume`/`Rollback`/`Retry` buttons, zero console/5xx errors.

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-LOG-03 && ./scripts/ci-local.sh ci && go test -v -tags=integration -run TestActivityJobsPagePlaywright ./internal/web
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
[OK] Local CI passed (assets=8f4a88dde62d).
=== RUN   TestActivityJobsPagePlaywrightRetryFailedJob
--- PASS: TestActivityJobsPagePlaywrightRetryFailedJob (1.52s)
PASS
ok  	github.com/accnet/woodev/internal/web	1.523s
```

## Unverified / Notes
- `go test -race` skipped because host lacks `gcc`.

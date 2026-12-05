# Evidence — SITE-03: Create site orchestration, crash recovery & concurrency

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/SITE-03-create-orchestration` (`/home/accnet/woodev-gemini-SITE-03`)

## Summary of Changes
- Implemented `internal/site/orchestrator.go`:
  - `Orchestrator` implementing `site.Service` over the persistent Job Engine (`site.create`), acquiring canonical locks `R(stack)` → `R(runtime:<id>)` → `W(site:<slug>)` so multiple site creations execute concurrently while respecting stack/runtime maintenance locks.
  - Full step pipeline with idempotent `Do` and reverse-order `Undo` handlers:
    1. `validate_and_allocate` (`Undo`: `ReleaseAndDelete`)
    2. `create_filesystem` (`Undo`: `UnlockAndRemoveSiteDir`)
    3. `provision_database` (`Undo`: `DropSiteDB`)
    4. `apply_fpm_pool` (`Undo`: `RemovePool`)
    5. `apply_nginx_vhost` + `SyncNginxAliases` (`Undo`: `RemoveVhost` + re-sync aliases)
    6. `install_wordpress` (hooked via `WordPressInstaller` for `WP-01`/`WP-02` when `kind != blank`)
    7. `verify_health` (HTTP probe + mark `LifecycleReady` + `SiteStatusChanged` event)
  - `BuildRecoverySpec(j jobs.Job)` wired into `Daemon` startup (`eng.RecoverOnStartup`) so interrupted `site.create` jobs automatically resume or roll back cleanly across daemon restarts.
  - `RevealSecret` with structured audit logging (`slog`).
- Wired API & Web layers:
  - `/api/v1/sites` (`GET`, `POST`), `/api/v1/sites/{slug}` (`GET`), `/api/v1/sites/{slug}/secrets/reveal` (`POST`) in `internal/api/{types,server,client}.go` and `internal/app/daemon.go`.
  - HTMX `POST /sites` in `internal/web/sites_handlers.go` returning live `JobProgress` (or 422/409 `ErrorBanner`).
- Fixed `.golangci.yml` `depguard` prefix rule (`internal/web$` + `internal/web/`) so domain packages can import `internal/webserver` while still forbidding `internal/web`.
- Added unit matrix tests (`internal/site/orchestrator_test.go`) and real 5-container Docker full-stack integration test (`internal/site/orchestrator_integration_test.go`).

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-SITE-03 && ./scripts/ci-local.sh ci && go test -v -tags=integration -run TestSiteOrchestrator ./internal/site
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
=== [3/4] Unit & Import-Graph Tests ===
ok  	github.com/accnet/woodev/internal/site	0.618s
[OK] Local CI passed (assets=5a375e20f8ba).
=== RUN   TestSiteOrchestratorConcurrentCreateAndRollbackRealStack
--- PASS: TestSiteOrchestratorConcurrentCreateAndRollbackRealStack (13.28s)
PASS
ok  	github.com/accnet/woodev/internal/site	13.288s
```

Verified:
1. **Kill/fail at every step (all 7 steps):** zero orphan SQLite `sites`, `allocations`, `site_secrets`, `sites/<slug>`, DB, pool, vhost, or DNS aliases.
2. **Simulated crash recovery (`RecoverOnStartup`):** both resumable completion (from step 3 → `ready`) and non-resumable rollback (steps 2..0 → zero orphans) verified.
3. **3 concurrent sites against real 5-container LEMP stack** (`nginx:1.27-alpine`, `woodev/php-8.3:<hash>`, `mariadb:11.4`, `valkey/valkey:8-alpine`, `axllent/mailpit:latest`): all 3 sites (`alpha-site`, `beta-site`, `gamma-site`) reached `ready` concurrently and served live PHP HTTP 200 responses; a 4th site with injected health failure rolled back leaving zero orphan files/configs/DB/rows.

## Unverified / Notes
- `go test -race` skipped because host lacks `gcc`.
- `Enable`/`Disable`/`Delete` methods on `Orchestrator` are scheduled for `SITE-07` and `SITE-08`.

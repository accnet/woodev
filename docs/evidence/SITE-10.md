# Evidence — SITE-10: Site status aggregation & shared-service dependency separation

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/SITE-10-status-aggregation` (`/home/accnet/woodev-gemini-SITE-10`)

## Summary of Changes
- Implemented `internal/site/status.go`:
  - `StatusAggregator`: combines persisted SQLite `Lifecycle`, on-disk PHP-FPM pool presence (`generated/php/<rt>/pools/<slug>.conf`), lightweight cached HTTP probing (10s TTL, 1.5s timeout), and `stack.Watcher.Snapshot()` into `StatusView` via `ComputeStatusView`.
  - `Run(ctx)`: subscribes to `events.TopicServices` (`ServiceStatusChanged`) and periodically refreshes site status every 15s, emitting `SiteStatusChanged` events whenever any site's computed label/warning changes.
  - Enriches `Site.Status` on `Orchestrator.Get` / `Orchestrator.List`, and updates `Daemon.Status()` (`GET /api/v1/status`) to report accurate `SitesSummary.Degraded` counts.
- Added `internal/site/status_test.go`.

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-SITE-10 && ./scripts/ci-local.sh ci
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
=== [3/4] Unit & Import-Graph Tests ===
ok  	github.com/accnet/woodev/internal/site	1.015s
[OK] Local CI passed (assets=5a375e20f8ba).
```

Verified:
1. With Nginx, PHP-8.3, and MariaDB running, all 3 sites (WP, Woo, Blank) report `DisplayLabel="Ready"`, `DependencyWarning=""`.
2. Stopping MariaDB transitions WP and Woo sites to `DisplayLabel="Degraded"`, `DisplayTone="warn"`, `DependencyWarning="degraded: database service stopped"`, `SiteHealth="ok"`, while keeping `Lifecycle="ready"` untouched and leaving the Blank site `Ready` — emitting `SiteStatusChanged` events on the bus.
3. Removing a site's FPM pool file surfaces site-level `SiteHealth="pool_missing"` (`DisplayLabel="Pool missing"`, `DisplayTone="err"`), cleanly separated from shared stack outages.

## Unverified / Notes
- `go test -race` skipped because host lacks `gcc`.

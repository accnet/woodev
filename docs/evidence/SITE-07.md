# Evidence — SITE-07: Site Enable / Disable workflow

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/SITE-07-enable-disable` (`/home/accnet/woodev-gemini-SITE-07`)

## Summary of Changes
- Implemented `internal/site/enable_disable.go`:
  - `Orchestrator.Disable`: validates lifecycle transition (`ready → disabled`), runs reversible `site.disable` job (`apply_disabled_vhost` HTTP 503 → `remove_fpm_pool` freeing worker resources → `mark_disabled` + Nginx alias sync + `SiteStatusChanged` event) while leaving `sites/<slug>` files and MariaDB database completely intact.
  - `Orchestrator.Enable`: validates lifecycle transition (`disabled → ready`), runs reversible `site.enable` job (`apply_fpm_pool` → `apply_nginx_vhost` + alias sync → `verify_health` + `mark_ready`).
  - Added `site.enable` / `site.disable` reconstruction to `BuildRecoverySpec`.
- Wired `POST /api/v1/sites/{slug}/enable` & `/disable` in `internal/api/{server,client}.go`, `internal/app/daemon.go`, and HTMX `POST /sites/{slug}/enable` & `/disable` in `internal/web/sites_handlers.go`.
- Added unit tests (`internal/site/enable_disable_test.go`) and real Docker integration test (`internal/site/enable_disable_integration_test.go`).

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-SITE-07 && ./scripts/ci-local.sh ci && go test -v -tags=integration -run TestSiteEnableDisable ./internal/site
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
=== [3/4] Unit & Import-Graph Tests ===
ok  	github.com/accnet/woodev/internal/site	0.800s
[OK] Local CI passed (assets=5a375e20f8ba).
=== RUN   TestSiteEnableDisableRealStack
--- PASS: TestSiteEnableDisableRealStack (9.99s)
PASS
ok  	github.com/accnet/woodev/internal/site	9.997s
```

Verified:
1. Active site returns HTTP `200`; after `Disable`, returns HTTP `503` ("Site Disabled"), FPM pool `<slug>.conf` is removed, and site files/DB remain intact.
2. After `Enable`, FPM pool and active vhost are restored and site returns HTTP `200` with data preserved.
3. Failure injection during `Disable` (`remove_fpm_pool`) rolls back active Nginx vhost cleanly.

## Unverified / Notes
- Playwright UI toggle test will be verified together with Websites list (`SITE-05`) and MVP E2E (`E2E-01`).
- `go test -race` skipped because host lacks `gcc`.

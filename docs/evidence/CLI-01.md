# Evidence — CLI-01 (CLI `site`, `wp`, `logs`)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/CLI-01-site-wp-logs-cli`

## Summary of Implementation

- Extended Unix-socket `/api/v1` client (`internal/api/client.go`, `internal/api/types.go`, `internal/app/daemon.go`):
  - Added `ListLogSources(ctx, siteSlug)` and streaming NDJSON `StreamLogs(ctx, sourceID, filter, onEntry)`.
  - Added `ProjectName` and `HTTPPort` fields to `StatusResponse` so CLI can format exact site URLs and locate the active project's runtime container safely.
- Implemented `cmd/woodev/cli_site_wp_logs.go` and wired into `cmd/woodev/main.go`:
  - `woodev site list [--json]` (aligned table & JSON)
  - `woodev site info <slug> [--json]`
  - `woodev site create <name> [--slug] [--kind wp|woo|blank] [--suffix] [--runtime] [--wp-version] [--admin-user] [--admin-email] [--debug] [--json]`
  - `woodev site enable <slug> [--json]` / `woodev site disable <slug> [--json]`
  - `woodev site delete <slug> [--export-db] [--yes] [--json]` (requires `--yes` in non-TTY mode or typed slug confirmation in TTY)
  - `woodev wp <slug> -- <args...>` (enforces non-root `UID ∈ [20001..59999]`, explicit `--user <uid>:<uid>`, `--workdir /srv/sites/<slug>/public`, per-site `HOME` & `WP_CLI_CACHE_DIR`, shell-free discrete argv, automatic `-t` when stdin/stdout are TTYs, preserves WP-CLI exit code)
  - `woodev logs [slug|service] [--list] [--source php-error|nginx-error|nginx-access|wp-debug] [-f|--follow] [--level] [--q] [--tail] [--json]`

## Commands Run & Results

1. **Local CI (`./scripts/ci-local.sh ci`):**
   - `golangci-lint` (`0 issues`), all unit tests including `cmd/woodev` (`TestBuildWPExecArgsNonRootAndDiscrete`, `TestResolveLogSourceID`) PASS, reproducible build PASS.
2. **Real-Binary Full-Stack Integration Test (`go test -v -tags=integration -run TestCLISiteWPLogsEndToEnd ./internal/app/...`):**
   - Built real `woodev` binary (`CGO_ENABLED=0`), ran `woodev init`, `woodev site create`, `woodev site list` (table + JSON), `woodev site info`, `woodev wp cli-shop -- option get home`, `woodev wp cli-shop -- eval "echo posix_getuid().':'.posix_getgid();"` (verified `20001:20001`), `woodev logs --list`, `woodev logs nginx`, `woodev logs cli-shop --json`, `woodev site disable`, `woodev site enable`, non-TTY `site delete` rejection, and `woodev site delete --yes --export-db`.
   - Result: `--- PASS: TestCLISiteWPLogsEndToEnd (16.23s)`.

## Unverified / Notes

- Host lacks `gcc`, so unit tests ran without `-race`.

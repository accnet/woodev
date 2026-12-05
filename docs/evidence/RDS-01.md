# Evidence — RDS-01 (Valkey/Redis Service & Per-Site ACL + Live `ACL LOAD`)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/RDS-01-valkey-per-site-acl`

## Summary of Implementation

- Implemented `internal/cache/valkey.go` aligned with `SPK-04` and `ADR-010` (`valkey/valkey:8-alpine`, `databases 256`):
  - `RenderACLFile(adminPass, sites)` locking `default` to `-@all +ping` (for Compose healthcheck), configuring `woodev_admin`, and issuing per-site ACL users (`site_<slug>`) scoped to `~<slug>:* +@all -@dangerous +flushdb +info +client|setname -flushall`.
  - `Manager.EnsureAdminPassword` persisting `0600` secret in `state/secrets/valkey_admin_password` (also seeded during `settings.InitWorkspace` into `users.acl`).
  - `Manager.SyncACLs` atomically writing `generated/valkey/users.acl` and executing `ACL LOAD` via stdin `AUTH` (zero secrets in argv, zero container restart).
  - `Manager.FlushSiteDB(ctx, redisDB)` (`SELECT <db>` + `FLUSHDB`, strictly single DB, never `FLUSHALL`) and `Manager.SiteDBStats(ctx, redisDB)`.

## Commands Run & Results

1. **Local CI (`./scripts/ci-local.sh ci`):**
   - `golangci-lint` (`0 issues`), unit test `TestRenderACLFileDeterministicAndScoped` PASS, reproducible build PASS.
2. **Real Valkey 8 ACL Integration Test (`go test -v -tags=integration -run TestValkeyPerSiteACLIsolationAndLiveACLLoad ./internal/cache/...`):**
   - Verified anonymous user can `PING` but gets `NOPERM` on `GET`/`FLUSHALL`.
   - Dynamically added `site-b` via `SyncACLs` (`ACL LOAD`) with identical container ID (zero restart).
   - Verified `site-a` and `site-b` read/write their own prefixed keys independently while cross-site reads, `FLUSHALL`, and `CONFIG GET` all return `NOPERM`.
   - Verified `FlushSiteDB(1)` cleared DB 1 (`KeyCount=0`) while DB 2 remained untouched (`KeyCount=1`).
   - Result: `--- PASS: TestValkeyPerSiteACLIsolationAndLiveACLLoad (1.57s)`.

## Unverified / Notes

- Host lacks `gcc`, so Go unit tests ran without `-race`.

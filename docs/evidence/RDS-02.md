# Evidence — RDS-02 (WordPress Redis Object Cache Toggle, Flush & Stats)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/RDS-02-object-cache`

## Summary of Implementation

- Added `Repository.SetRedisEnabled` (`internal/site/repo.go`) and wired `cacheMgr` into `Daemon` (`internal/app/daemon.go`):
  - `EnableSiteRedis` (`site.redis_enable` job): syncs per-site Valkey ACL via live `ACL LOAD`, sets `WP_REDIS_HOST`/`PORT`/`DATABASE`/`PREFIX`/`PASSWORD` (array `[user, pass]`) & `WP_CACHE=true` via non-root WP-CLI (`<uid>:<uid>`), installs/activates `redis-cache` plugin, runs `wp redis enable`, fixes `tmp/` ACL mask, and sets `sites.redis_enabled=1` (with rollback `Undo`).
  - `DisableSiteRedis` (`site.redis_disable` job): runs `wp redis disable`, deactivates `redis-cache`, removes `WP_REDIS_*` constants, flushes strictly the site's `RedisDB`, and sets `sites.redis_enabled=0`.
  - `FlushSiteRedis` (`FLUSHDB` on site's DB index only) & `GetSiteRedisStats` (live key count + Valkey memory usage).
- Added **Redis Object Cache** card to Site Database tab (`internal/web/views/site_detail.templ`) + `POST /sites/{slug}/redis/{toggle,flush}` handlers (`internal/web/db_handlers.go`).

## Commands Run & Results

1. **Local CI (`./scripts/ci-local.sh ci`):**
   - `golangci-lint` (`0 issues`), all unit tests PASS, reproducible build PASS (`assets=2d795d89b117`).
2. **Real 2-WP-Site Full-Stack Integration Test (`go test -v -tags=integration -run TestRedisObjectCacheAndCrossSiteFlushIsolation ./internal/app/...`):**
   - Enabled Redis Object Cache on `rds-a` (DB 1) and `rds-b` (DB 2), verified `wp_cache_set`/`wp_cache_get` & `GetSiteRedisStats` (`KeyCount > 0`), verified Panel `FLUSHDB` & `wp cache flush` isolation, and verified `DisableSiteRedis` removed `object-cache.php` cleanly.
   - Result: `--- PASS: TestRedisObjectCacheAndCrossSiteFlushIsolation (45.14s)`.

## Unverified / Notes

- Host lacks `gcc`, so Go unit tests ran without `-race`.

# Evidence — RDS-03 (Mandatory Cross-Site Cache Isolation Verification)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/RDS-02-object-cache`

## Mandatory Isolation Scenarios Proven (`TestRedisObjectCacheAndCrossSiteFlushIsolation`)

Executed against 2 real WordPress websites (`rds-a` in Valkey DB 1, `rds-b` in Valkey DB 2) sharing one `valkey/valkey:8-alpine` container (`woodev-test-gemini-rds02-*`):

| Scenario | Action on `rds-a` | `rds-a` Result | `rds-b` Result | Verdict |
|---|---|---|---|---|
| 1. Independent writes | `wp_cache_set('woodev_sentinel', 'VAL_A', 'woodev_grp')` | `'VAL_A'` | `'VAL_B'` | **PASS** |
| 2. Panel Clear Cache (`FLUSHDB`) | `Daemon.FlushSiteRedis("rds-a")` | `false` (cleared) | `'VAL_B'` (untouched) | **PASS** |
| 3. WP-CLI / WP Admin Flush (`wp_cache_flush()`) | `wp cache flush` as `rds-a` UID | `false` (cleared) | `'VAL_B'` (untouched) | **PASS** |
| 4. Disable Object Cache on `rds-a` | `Daemon.DisableSiteRedis("rds-a")` | `object-cache.php` removed | `'VAL_B'` (untouched) | **PASS** |

- Plus `TestValkeyPerSiteACLIsolationAndLiveACLLoad` (`RDS-01`) verified `NOPERM` when `site-a` attempts `SELECT 2` + `GET site-b:*`, `FLUSHALL`, or `CONFIG GET`.
- Command: `go test -v -tags=integration -run TestRedisObjectCacheAndCrossSiteFlushIsolation ./internal/app/...` → **`PASS (45.14s)`**.

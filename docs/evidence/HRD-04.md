# Evidence — HRD-04 · Port change migration

- **Task:** HRD-04 (Phase P9)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `Daemon.MigratePorts` (`internal/app/port_migration.go`): mandatory DB backup of all sites (`pre-port-migrate`) → save settings, render `compose.yaml` & new site vhosts, recreate Nginx/Mailpit with Undo → update `WP_HOME`/`WP_SITEURL`/`woodev-loopback.php` and run WP-CLI `search-replace` on all WordPress/WooCommerce sites.
- Unlocked Shared Stack Ports on `/settings` even when sites exist, routing through the confirmation modal + `MigratePorts` job.

## Verification
- `TestHardeningDriftStatsRecoveryAndPortMigration`: PASS (`39.08s`) — verified pre-migration DB backup saved, WP `home` URL migrated to new port, and Nginx served HTTP 200 on the migrated port!

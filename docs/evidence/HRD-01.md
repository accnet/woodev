# Evidence — HRD-01 · Drift detection & repair

- **Task:** HRD-01 (Phase P9)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `Daemon.DetectDrift` & `Daemon.RepairDrift` (`internal/app/hardening.go`) comparing desired vs observed SHA-256 of `compose.yaml`, per-site Nginx vhosts, and active site PHP-FPM pools.
- Added Drift Detected warning banner + **Repair Drift** button (`POST /stack/repair-drift`) to `/services` (`internal/web/views/services.templ`, `services_handlers.go`).
- Bonus integrity hardening: fixed `backup.VerifyArchive` (`internal/backup/format.go`) to drain `gzip.Reader` so gzip CRC32/ISIZE trailers are always verified on archive tamper checks.

## Verification
- `TestHardeningDriftStatsRecoveryAndPortMigration`: PASS (`39.08s`) — detected deliberate compose & vhost drift and repaired cleanly to 0 drift.

# Evidence — HRD-02 · Service recovery

- **Task:** HRD-02 (Phase P9)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `Daemon.DetectServiceRecoveryAlerts` (`internal/app/hardening.go`) detecting unexpectedly stopped, restarting/crash-looping, missing, or unhealthy managed containers, capturing the last 25 scrubbed log lines and guided recovery advice.
- Rendered **Service Recovery Needed** alert cards with recent logs and **Repair Config & Recover** action on `/services`.

## Verification
- `TestHardeningDriftStatsRecoveryAndPortMigration`: PASS (`39.08s`) — stopping `mailpit` triggered guided recovery alert and `RepairDrift` restored service health.

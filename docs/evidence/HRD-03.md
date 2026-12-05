# Evidence — HRD-03 · CPU/RAM monitoring

- **Task:** HRD-03 (Phase P9)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented 5-second sparse-cached `Daemon.SampleServiceStats` (`internal/app/hardening.go`) calling `docker.Engine.ContainerStats` for running managed containers.
- Added **CPU / RAM** column on `/services` (`internal/web/views/services.templ`).

## Verification
- `TestHardeningDriftStatsRecoveryAndPortMigration`: PASS (`39.08s`) — verified real non-zero `MemBytes` and formatted `CPU% · RAM` display for running stack services.

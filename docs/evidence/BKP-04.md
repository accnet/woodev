# Evidence — BKP-04 · Retention & storage

- **Task:** BKP-04 (Phase P7)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `Manager.EnforceRetention`, `Manager.StorageStats`, and `Manager.DeleteBackup` (`safeDeleteArchiveFile` verifying path inside `backupsDir` AND presence of valid WooDev `manifest.json` before deletion) in `internal/backup/manager.go`.
- Wired automatic retention enforcement into `Daemon.CreateSiteBackup` using `settings.RetentionCount` (default 5).

## Verification
- `TestRetentionAndSafeManifestDelete`: PASS — verified keeping last `N` backups, rejecting non-WooDev files inside `backups/`, and rejecting paths outside `backups/`.
- `TestBackupRestoreRoundTripMandatoryScenario`: PASS (`30.03s`) — verified `BackupStorageStats` and `DeleteBackup`.

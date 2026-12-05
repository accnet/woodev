# Evidence — BKP-02 · Backup jobs

- **Task:** BKP-02 (Phase P7)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `internal/backup/repo.go` (SQLite `backups` persistence) and `internal/backup/manager.go` (`CreateArchive` staging into `.stage-*` + `.tmp-*`, verifying archive checksums BEFORE atomic `os.Rename`).
- Implemented `Daemon.CreateSiteBackup` in `internal/app/backup.go` as a durable `backup.create` job supporting `db`, `files`, and `full` kinds.

## Verification
- Unit test `TestCancelMidBackupLeavesZeroCorruptArchives`: PASS — cancelling mid-backup leaves zero `.woodev.tar.gz` or `.tmp-*` files behind.
- Real full-stack integration `TestBackupRestoreRoundTripMandatoryScenario`: PASS (`30.03s`).

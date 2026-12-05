# Evidence — BKP-03 · Restore

- **Task:** BKP-03 (Phase P7)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `Daemon.RestoreBackup` (`backup.restore` durable job) in `internal/app/backup.go` supporting:
  1. Restore into existing site: requires `confirm_slug == target_slug`, creates mandatory pre-restore safety backup (`pre-restore`), verifies archive checksums, safely swaps `public` dir, imports DB via `ImportSQLSafe`, reconciles `wp-config.php`, and applies `FixSitePermissions` (`ADR-004`).
  2. Restore into brand-new site (`CreateNewSite: true`): provisions new site (UID/DB/pool/vhost), restores files & DB, updates `sites.kind`, reconciles `wp-config.php`, runs non-root WP-CLI `search-replace` for new domain/port, and verifies permissions.

## Verification
- `go test -v -tags=integration -timeout 5m -run TestBackupRestoreRoundTripMandatoryScenario ./internal/app`: PASS (`30.03s`) — verified mandatory backup → mutate DB & files → restore → compare byte-for-byte + restore into brand-new site serving HTTP 200 with original content!

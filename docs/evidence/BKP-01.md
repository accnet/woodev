# Evidence — BKP-01 · Backup format & manifest [contract]

- **Task:** BKP-01 (Phase P7)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Updated `docs/contracts/lifecycle.md` §4 with canonical `.woodev.tar.gz` backup archive structure (`manifest.json`, `db.sql.gz`, `files.tar.gz`), SHA-256 verification rules, TarSlip/symlink safety rules, and external mount exclusion policy.
- Implemented `internal/backup/format.go`: `Manifest`, `SiteSnapshot`, `ExternalMountRef`, `ValidateManifest`, `ReadManifest`, `VerifyArchive`, `PackFilesTarGz` (excludes `wp-content/cache` and external symlinks, recording them in `excluded_external_mounts`), and `ExtractFilesTarGzSafe` (TarSlip/symlink escape rejection via `fsutil.SafeJoin`).

## Verification
- `go test -v ./internal/backup/...`: PASS (`TestCreateVerifyTamperAndExternalMountExclusion`, `TestExtractFilesTarGzRejectsTarSlip`).
- `./scripts/ci-local.sh ci`: PASS (`0 issues`, reproducible build).

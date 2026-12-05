# Evidence — BKP-05 · Backups page & CLI

- **Task:** BKP-05 (Phase P7)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- **API v1 (`internal/api/{server,client,types}.go`):** Added `GET /api/v1/backups`, `POST /api/v1/backups`, `POST /api/v1/backups/{id}/verify`, `POST /api/v1/backups/{id}/restore`, `DELETE /api/v1/backups/{id}`.
- **CLI (`cmd/woodev/cli_backup.go`, `cmd/woodev/main.go`):** Implemented `woodev backup list|create|verify|restore|delete` with table/JSON output and safe `--yes` confirmation gates.
- **Web UI (`internal/web/backups_handlers.go`, `internal/web/views/backups.templ`):** Implemented `/backups` page with storage/retention summary, Create Backup form, site filter, archive table with Verify/Restore/Delete actions, dual-mode Restore Modal (existing site with typed slug confirmation + pre-restore safety backup, or brand-new site with domain search-replace), and Delete confirmation modal.

## Verification
- `./scripts/ci-local.sh ci`: PASS (`0 issues`, reproducible build).
- `go test -v -tags=integration -run TestBackupsPagePlaywright ./internal/web`: PASS (`2.13s`).
- Screenshots inspected: `test-results/bkp-05/backups-light.png`, `backups-dark.png`, `backups-restore-modal.png` (and added `whitespace-nowrap` polish to Site/Size/Created columns).
- `./bin/woodev backup --help`: Verified all 5 subcommands (`create`, `delete`, `list`, `restore`, `verify`).

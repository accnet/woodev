# Evidence — SITE-20 · Clone site

- **Task:** SITE-20 (Phase P7)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `Daemon.CloneSite` (`internal/app/site_clone_edit.go`): creates internal unrecorded backup archive → provisions isolated new site (new slug/domain/UID/DB/RedisDB) → restores files & DB → runs WP-CLI `search-replace` source URL → target URL → re-attaches external mount symlink references (never copies external repos) → applies ADR-004 `FixPermissions` → deletes internal temp archive.
- Exposed via `POST /api/v1/sites/{slug}/clone`, CLI `woodev site clone <src> <new-name>`, and Site Settings tab **Clone Website** card (`POST /sites/{slug}/clone`).

## Verification
- `go test -v -tags=integration -run TestSiteCloneEditAndBlankPHPIntegration ./internal/app`: PASS (`28.14s`) — verified mutating cloned site DB & files leaves source site 100% unchanged, and external plugin symlink is re-attached as a symlink rather than copied!

# Evidence — SITE-21 · Edit site

- **Task:** SITE-21 (Phase P7)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `site.Repository.UpdateMetadata` (`internal/site/repo.go`), `Orchestrator.RefreshVhostAndAliases` (`internal/site/orchestrator.go`), and `Daemon.EditSite` (`internal/app/site_clone_edit.go`).
- Changing domain creates a mandatory pre-domain-change backup (`pre-domain`), updates Nginx vhost + Docker network aliases (with Undo), manages `woodev-loopback.php` mu-plugin for `.localhost` vs `.test`, updates `WP_HOME`/`WP_SITEURL`, runs WP-CLI `search-replace`, and updates `WP_ENVIRONMENT_TYPE`.
- Exposed via `PATCH /api/v1/sites/{slug}` and Site Settings tab **Edit Website** form (`POST /sites/{slug}/edit`).

## Verification
- `go test -v -tags=integration -run TestSiteCloneEditAndBlankPHPIntegration ./internal/app`: PASS (`28.14s`) — verified pre-domain-change backup created, `WP_ENVIRONMENT_TYPE=staging` applied, `home` URL updated, and HTTP 200 served on `renamed-store.localhost`.

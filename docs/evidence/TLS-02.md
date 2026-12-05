# Evidence — TLS-02 · HTTPS vhost & URL migration

- **Task:** TLS-02 (Phase P8)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Added `SetHTTPSEnabled` to `internal/site/repo.go`, optional `HTTPSRedirect` 301 block in `internal/webserver/vhost.go`, and `Daemon.ToggleSiteHTTPS` (`internal/app/tls.go`).
- Toggling HTTPS issues/verifies the leaf cert, updates Nginx TLS vhost with Undo, updates `WP_HOME`, `WP_SITEURL`, `FORCE_SSL_ADMIN`, and runs non-root WP-CLI `search-replace`.
- Wired `POST /sites/{slug}/https/toggle` and dynamic HTTPS header URLs in Site Details.

## Verification
- `go test -v -tags=integration -run TestLocalCAAndSiteHTTPSToggleIntegration ./internal/app`: PASS (`16.66s`) — verified strict TLS handshake (`InsecureSkipVerify: false`) using ONLY `rootCA.crt`, HTTP 301 redirect, WP URL & `FORCE_SSL_ADMIN` migration, and clean disable back to HTTP.

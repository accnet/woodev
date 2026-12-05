# Evidence — SITE-22 · Blank PHP environment

- **Task:** SITE-22 (Phase P7)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Added `GenericPHP bool` to `webserver.VhostSpec` (`internal/webserver/vhost.go`) rendering generic `try_files $uri $uri/ =404;` (no WP front-controller rewrite) for `KindBlank` sites while keeping all existing WP/Woo golden tests intact.
- Added `SkipDB bool` to `site.CreateRequest` and `Site.HasDatabase()` (`internal/site/model.go`) using unique sentinel `none:<siteID>` so unlimited no-DB blank sites coexist cleanly without schema changes.
- Exposed `--no-db` flag on `woodev site create` and checkbox in Create Site UI Advanced options.

## Verification
- `go test -v -tags=integration -run TestSiteCloneEditAndBlankPHPIntegration ./internal/app`: PASS (`28.14s`) — verified creating 2 concurrent no-DB blank sites (`HasDatabase()==false`), and missing path returns HTTP 404 (confirming generic PHP vhost with zero WP rewrite).

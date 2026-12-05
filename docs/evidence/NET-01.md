# Evidence — NET-01 · LAN access / bind address

- **Task:** NET-01 (Phase P8)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Exposed opt-in `LANAccess` (`lan_access`) toggle on `/settings` (`internal/web/settings_handlers.go` & `views/settings.templ`) with explicit amber security warning and mandatory shared-stack restart confirmation modal.
- `internal/stack/render.go` publishes Nginx HTTP/HTTPS on `0.0.0.0` / `[::]` when `LANAccess=true` (verified by golden `lan_access.golden.yaml`), while `internal/web/server.go` ALWAYS binds the WooDev panel strictly to `127.0.0.1:<port>` (asserted in `TestXdebugToggleAndDBGpConnection`).

## Verification
- `go test ./internal/stack/...` (including `lan_access.golden.yaml`): PASS.
- `TestSettingsPagePlaywrightImpactAndReadOnlyPorts`: PASS (`1.71s`).

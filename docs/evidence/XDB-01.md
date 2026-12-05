# Evidence — XDB-01 · Xdebug toggle per site

- **Task:** XDB-01 (Phase P8)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `internal/runtime/xdebug.go` (`DetectXdebugHost` for Linux/WSL2, `RenderXdebugOverrideINI`, `BuildVSCodeLaunchJSON`, `BaseAndDebugRuntimeIDs`) and `internal/app/xdebug.go` (`GetSiteXdebugInfo`, `ToggleSiteXdebug`, `ensureDebugRuntimeReady`).
- Uses ADR-011 dedicated `<base>-debug` runtime profile reusing the base runtime's already-built Docker image (zero rebuild!) with `WOODEV_XDEBUG_PROFILE=1` and `host.docker.internal:host-gateway` so non-debug sites incur zero Xdebug overhead.
- Added **Xdebug Step Debugger** card in Site PHP tab (`internal/web/views/site_detail.templ` + `internal/web/xdebug_handlers.go`) with client host/port, WSL2 hint, path mappings, and copyable VS Code `launch.json`.

## Verification
- `go test -v -tags=integration -run TestXdebugToggleAndDBGpConnection ./internal/app`: PASS (`15.57s`):
  - Verified real PHP-FPM Xdebug connected via TCP DBGp to host listener and delivered valid `urn:debugger_protocol_v1` XML init packet on `?XDEBUG_TRIGGER=1`.
  - Verified sibling site `xdb-off` stayed `XDEBUG=OFF` (0% overhead) and disabling Xdebug cleanly returned `xdb-on` to `XDEBUG=OFF`.

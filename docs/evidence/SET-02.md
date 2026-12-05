# Evidence — SET-02 · Settings còn lại

- **Task:** SET-02 (Phase P8)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Added `DefaultIDE` (wired into `Daemon.OpenSiteIDE`), `DefaultSiteKind`, `DefaultWPDebug`, and `RetentionCount` to `internal/settings/settings.go`, `internal/web/settings_handlers.go`, and `internal/web/views/settings.templ`.
- Implemented redacted `.tar.gz` Diagnostics Bundle streaming in `internal/app/diagnostics.go` (`ScrubSecrets`, `BuildDiagnosticsBundle`) and `GET /settings/diagnostics.tar.gz` download button in Settings UI.

## Verification
- `TestScrubSecretsAndDiagnosticsBundleRedaction`: PASS — verified passwords, Bearer tokens, session cookies, bootstrap tokens, and CA private keys NEVER leak into diagnostics bundle entries.
- `TestSettingsPagePlaywrightImpactAndReadOnlyPorts` & `./scripts/ci-local.sh ci`: PASS (`0 issues`).

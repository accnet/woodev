# Evidence — TLS-03 · Trust helpers

- **Task:** TLS-03 (Phase P8)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `internal/tls/trust.go` (`InspectTrust`): detects Linux system trust store status and generates zero-sudo copyable commands for AlmaLinux/RHEL/Fedora, Ubuntu/Debian, Arch Linux, Windows (WSL2 PowerShell `Import-Certificate` auto-using `$WSL_DISTRO_NAME`), and Firefox NSS guidance.
- Added downloadable `GET /tls/root-ca.crt` and collapsible Trust Helper Commands panel inside Site Settings tab (`internal/web/views/site_detail.templ`).

## Verification
- `go test -v ./internal/tls/...` & `./scripts/ci-local.sh ci`: PASS (`0 issues`).

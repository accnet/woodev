# Evidence — TLS-01 · Local CA & cert issuance

- **Task:** TLS-01 (Phase P8)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented pure-Go ECDSA P-256 Local CA & per-site SAN leaf certificate manager in `internal/tls/ca.go`:
  - `EnsureRootCA()` creates/loads 10-year `WooDev Local Development CA` in `<workspace>/state/ca/rootCA.crt` (`0644`) & `rootCA.key` (`0600`).
  - `EnsureSiteCert(slug, domain)` issues 825-day SAN certificates (`[domain, *.domain]`) in `state/ca/sites/<slug>.crt` & `.key` (`0600`), automatically renewing when missing, domain SAN changed, or within 30 days of expiry.

## Verification
- `go test -v ./internal/tls/...`: PASS (`TestEnsureRootCAAndSiteCertAndTrustHelpers`).
- `TestLocalCAAndSiteHTTPSToggleIntegration`: PASS (`16.66s`).

# Evidence — DNS-01: Domain resolution

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/DNS-01-domain-resolution`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, Docker Engine 29.9.1, `nginx:1.27-alpine`, `php:8.3-fpm`, golangci-lint v2.15.0

## Deliverables

- `internal/dns/dns.go`:
  - `Manager.SyncNginxAliases`: dynamically updates Nginx container network aliases on `<project>_woodev_net`, always preserving `"nginx"` (SPK-05 finding).
  - `InstallLoopbackMUPlugin` / `RemoveLoopbackMUPlugin`: manages `wp-content/mu-plugins/woodev-loopback.php` with managed WooDev header routing `*.localhost` via `CURLOPT_CONNECT_TO` to `nginx` (ADR-009 / R19); refuses to delete user-owned files lacking the managed header.
  - `CheckResolvable`: host resolution check honoring RFC 6761 for `*.localhost` and verifying loopback resolution for `.test`.
- `internal/dns/hosts.go`: `# woodev begin` / `# woodev end` block editor (`RenderHostsBlock`, `ApplyHostsBlockToContent`, `ApplyHostsBlockToFile`, `RenderWindowsHostsHelperPS1`) preserving all external lines verbatim.
- `cmd/woodev/main.go`: explicit opt-in `woodev hosts [render|ps1|apply]` CLI helper (never auto-elevates).
- `internal/dns/{dns_test.go,dns_integration_test.go}`: unit + real PHP → Nginx container cURL integration tests.

## Commands & Results

### 1. Local CI
```bash
./scripts/ci-local.sh ci
```
Result: `golangci-lint` **0 issues**, all unit tests **PASS**, reproducible build **PASS**.

### 2. Real PHP → Nginx Container Loopback Integration Test
```bash
./scripts/ci-local.sh test-integration ./internal/dns
```
Result:
```text
=== RUN   TestContainerCurlLoopbackLocalhostAndTestDomains
--- PASS: TestContainerCurlLoopbackLocalhostAndTestDomains (1.57s)
=== RUN   TestHostsBlockEditorPreservesExternalLinesAndIsIdempotent
--- PASS: TestHostsBlockEditorPreservesExternalLinesAndIsIdempotent (0.00s)
=== RUN   TestLoopbackMUPluginInstallAndSafeRemove
--- PASS: TestLoopbackMUPluginInstallAndSafeRemove (0.00s)
=== RUN   TestCheckResolvableLocalhost
--- PASS: TestCheckResolvableLocalhost (0.06s)
PASS
```

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

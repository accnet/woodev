# Evidence — WEB-02: Nginx apply pipeline

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/WEB-02-nginx-pipeline`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, Docker Engine 29.9.1, `nginx:1.27-alpine`, golangci-lint v2.15.0

## Deliverables

- `internal/webserver/pipeline.go`: `Manager` (`ApplyVhost`, `RemoveVhost`, `VhostExists`) with mutex serialization, atomic swap, `nginx -t` full config-tree validation inside container, `nginx -s reload`, live HTTP probe verifying vhost routing (or 503 disabled page), and automatic rollback on validation/reload/probe failure.
- `internal/arch_test.go`: fixed prefix check so `internal/webserver` is not mistakenly matched as `internal/web`.
- `internal/webserver/{pipeline_test.go,pipeline_integration_test.go}`: unit + real `nginx:1.27-alpine` container integration tests using ADR-004 POSIX ACLs (no `chmod 777`).

## Commands & Results

### 1. Local CI
```bash
./scripts/ci-local.sh ci
```
Result: `golangci-lint` **0 issues**, `TestModuleBoundaries` **PASS**, all unit tests **PASS**, reproducible build **PASS**.

### 2. Real Nginx Container Apply, Broken `custom.conf` Rollback, Disabled 503, & Removal
```bash
./scripts/ci-local.sh test-integration ./internal/webserver
```
Result:
```text
=== RUN   TestNginxApplyPipelineAndBrokenCustomConfRollbackRealContainer
--- PASS: TestNginxApplyPipelineAndBrokenCustomConfRollbackRealContainer (1.85s)
PASS
```
Verified:
1. Valid `site-a` vhost applied and serves `200 OK HELLO-SITE-A`.
2. `site-b` with intentionally broken `conf/nginx/custom.conf` (`unknown_user_directive`) rejected by `nginx -t` with exact error message, rolled back automatically (`site-b.conf` removed), and `site-a.localhost` continued serving `200 OK`.
3. Disabling `site-a` serves `503 Site Disabled`.
4. `RemoveVhost` cleanly removes `site-a.conf` and reloads Nginx.

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

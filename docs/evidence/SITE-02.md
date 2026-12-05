# Evidence — SITE-02: Site lifecycle contract [contract]

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/SITE-02-lifecycle-contract`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, golangci-lint v2.15.0

## Deliverables

- `docs/contracts/lifecycle.md`: updated with Go bindings (`site.Lifecycle`, `site.Health`, `site.StatusView`, `site.CanTransition`, `site.ComputeStatusView`, `site.Step*`).
- `internal/site/lifecycle.go`: shared lifecycle state machine, step name constants, and separated health computation distinguishing `Lifecycle`, `SiteHealth`, and `DependencyWarning` (e.g. `degraded: database service stopped`).
- `internal/site/lifecycle_test.go`: unit tests verifying allowed/disallowed state transitions and MariaDB-stopped vs pool-missing health separation.

## Commands & Results

```bash
./scripts/ci-local.sh ci
```
Result: `golangci-lint` **0 issues**, `internal/site` **PASS**, reproducible build **PASS**.

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

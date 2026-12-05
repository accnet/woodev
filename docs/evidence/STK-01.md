# Evidence — STK-01: Stack spec & compose generation [contract]

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/STK-01-stack-spec`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, Docker Engine 29.9.1, Compose v5.6.0, golangci-lint v2.15.0

## Deliverables

- `docs/contracts/stack.md`: `stack.Spec` & `stack.Render(Spec) ([]byte, string, error)` contract documenting directory-only bind mounts, dual-stack loopback publish, managed labels, pinned images, healthchecks, and default non-published DB/Redis/FPM.
- `internal/stack/spec.go`: `Spec`, `PHPRuntimeSpec`, `ExternalMountSpec`, `ImagePins`, `WithDefaults()`, `Validate()`.
- `internal/stack/render.go`: deterministic zero-dependency YAML renderer returning `compose.yaml` bytes + SHA-256 hex digest.
- `internal/stack/testdata/`: 4 golden files (`default_mvp.golden.yaml`, `multi_php_debug.golden.yaml`, `adminer_and_db_ports.golden.yaml`, `lan_access.golden.yaml`).
- `internal/stack/render_test.go`: golden comparison, determinism check, ADR-016 default security invariants, validation error cases.
- `internal/stack/render_integration_test.go`: real `docker compose config --quiet` validation on all 4 configurations.

## Commands & Results

### 1. Local CI
```bash
./scripts/ci-local.sh ci
```
Result:
- `golangci-lint run ./...`: **0 issues**
- `go test -timeout 60s ./...`: **PASS** (`internal/stack` 0.010s)
- Reproducible build: `assets=10b6ed421cae` identical across two consecutive builds.

### 2. Real Docker Compose Validation
```bash
./scripts/ci-local.sh test-integration ./internal/stack
```
Result:
```text
=== RUN   TestRenderedComposePassesDockerComposeConfig
    --- PASS: TestRenderedComposePassesDockerComposeConfig/default_mvp (0.10s)
    --- PASS: TestRenderedComposePassesDockerComposeConfig/multi_php_debug (0.11s)
    --- PASS: TestRenderedComposePassesDockerComposeConfig/adminer_and_db_ports (0.10s)
    --- PASS: TestRenderedComposePassesDockerComposeConfig/lan_access (0.10s)
--- PASS: TestRenderedComposePassesDockerComposeConfig (0.42s)
PASS
```

## Unverified / Notes

- `go test -race` pending host `gcc` installation (logged in `docs/planning/progress.md` → Needs human).

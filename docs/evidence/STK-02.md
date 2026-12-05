# Evidence — STK-02: Stack lifecycle jobs

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/STK-02-stack-lifecycle`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, Docker Engine 29.9.1, Compose v5.6.0, golangci-lint v2.15.0

## Deliverables

- `internal/stack/manager.go`: `Manager` orchestrating persisted jobs (`stack.start|stop|restart`, `service.start|stop|restart <name>`) under canonical locks (`stack` W, or `stack` R + `runtime:<id>` W for PHP runtimes), staging + `docker compose config --quiet` + atomic swap, healthcheck polling with timeout, and failure log tail collection from unhealthy/stopped containers.
- `internal/stack/render.go` (+ golden files): added explicit `command: ["php-fpm", "-F"]` so PHP-FPM stays in foreground when `/usr/local/etc/php-fpm.d` is bind-mounted (real bug caught by Docker integration test).
- `internal/jobs/engine.go`: fixed rollback final status so failed jobs with zero `Undo` handlers transition to `failed` (or `cancelled`) rather than `rolled_back`.
- `internal/docker/fake.go`: extended `FakeEngine` with optional `Details` and `Logs` maps for unit tests.
- `internal/stack/manager_test.go` & `internal/stack/lifecycle_integration_test.go`: unit + real 5-container Docker Compose integration tests.

## Commands & Results

### 1. Real Docker 5-Container Stack Integration Test
```bash
./scripts/ci-local.sh test-integration ./internal/stack
```
Result:
```text
=== RUN   TestStackLifecycleRealDockerIntegration
--- PASS: TestStackLifecycleRealDockerIntegration (15.52s)
=== RUN   TestStackLifecycleStartStopRestartAndFailureLogs
--- PASS: TestStackLifecycleStartStopRestartAndFailureLogs (0.63s)
=== RUN   TestRenderedComposePassesDockerComposeConfig
--- PASS: TestRenderedComposePassesDockerComposeConfig (0.44s)
PASS
ok  	github.com/accnet/woodev/internal/stack	16.606s
```
Verified on real Docker Engine 29.9.1 + Compose v5.6.0 (isolated project `woodev-test-gemini-stk02-*`, cleaned up on exit):
1. `StartStack` #1 brings all 5 services (`nginx`, `php-8.3`, `mariadb`, `redis`, `mailpit`) healthy.
2. `StartStack` #2 is idempotent (all 5 container IDs unchanged).
3. `RestartService("mailpit")` restarts only `mailpit` (other 4 container IDs unchanged).
4. `StopStack` stops containers while preserving all 3 named volumes (`woodev_mariadb`, `woodev_redis`, `woodev_fpm_sockets`).
5. Failure case (bad image pull + unit unhealthy container) transitions job to `failed` and attaches container tail logs.

### 2. Local CI
```bash
./scripts/ci-local.sh ci
```
Result: `golangci-lint` **0 issues**, all unit tests **PASS**, reproducible build **PASS**.

## Unverified / Notes

- `go test -race` pending host `gcc` installation (logged in `docs/planning/progress.md` → Needs human).

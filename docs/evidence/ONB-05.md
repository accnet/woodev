# Evidence — ONB-05: CLI init/start/stop/status

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/ONB-05-cli-lifecycle`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, Docker Compose v5.6.0, golangci-lint v2.15.0

## Deliverables

- `internal/api/{types.go,server.go,client.go}`: added `POST /api/v1/init`, `GET /api/v1/services`, `POST /api/v1/stack/{start|stop|restart}`, `POST /api/v1/services/{name}/{start|stop|restart}` (`202 Accepted` + `{job_id}`), and `Client.WaitJob` polling helper.
- `internal/app/daemon.go`: wired `Daemon.Services`, `Daemon.InitAPI`, and live observed service statuses in `Daemon.Status()` (sharing the exact same `stack.Manager`, `stack.Watcher`, and `settings.InitWorkspace` application services used by the Web UI).
- `cmd/woodev/main.go`: added `woodev init` (flags `--http-port`, `--https-port`, `--mailpit-port`, `--domain-suffix`, `--php`, `--project`, `--auto-start`, `--no-start`, `--json`), `woodev start [service]`, `woodev stop [service]`, `woodev restart [service]`, and enhanced `woodev status` showing per-service health & sites summary.
- `internal/app/cli_lifecycle_integration_test.go`: real binary CLI ↔ daemon integration test executing `woodev init --no-start --json` (including real POSIX ACL check + real `docker compose config --quiet` validation) and `woodev status` (JSON & human output).

## Commands & Results

### 1. Local CI
```bash
./scripts/ci-local.sh ci
```
Result: `golangci-lint` **0 issues**, all unit tests **PASS**, reproducible build **PASS** (`assets=c27503cb6d43`).

### 2. Real Binary CLI E2E Integration Test
```bash
./scripts/ci-local.sh test-integration ./internal/app -run TestCLIInitAndStatusEndToEnd
```
Result:
```text
=== RUN   TestCLIInitAndStatusEndToEnd
--- PASS: TestCLIInitAndStatusEndToEnd (0.71s)
PASS
```

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

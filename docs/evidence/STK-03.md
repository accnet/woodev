# Evidence — STK-03: Observed state & health

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/STK-03-observed-state`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, Docker Engine 29.9.1, Compose v5.6.0, golangci-lint v2.15.0

## Deliverables

- `internal/stack/observer.go`:
  - `ServiceStatus` & `Snapshot` models separating `Desired`, `Observed`, `Health`, `Unexpected`, `DisplayState` (`running`, `stopped`, `stopped (unexpected)`, `unhealthy`, `starting`, `docker unavailable`), `Since`, `LastError`.
  - Pure reducers `ReduceServiceStatus` and `ReduceStackHealth`.
  - `Watcher` subscribing to Docker Engine `/events` stream (with bounded exponential backoff reconnect 300ms..5s on Docker daemon interruption) + periodic container inspect fallback, publishing `events.ServiceStatusChangedPayload` on every state delta.
- `internal/stack/manager.go`: wired optional `Manager.Watcher` so intentional start/stop jobs update `Desired` state cleanly.
- `internal/stack/observer_test.go`: unit tests for all reducer transitions, SSE publishing, and Docker down/up recovery.
- `internal/stack/observer_integration_test.go`: real Docker Engine integration test starting a managed nginx container and running external `docker stop -t 1`.

## Commands & Results

### 1. Local CI
```bash
./scripts/ci-local.sh ci
```
Result: `golangci-lint` **0 issues**, all unit tests **PASS**, reproducible build **PASS** (`assets=10b6ed421cae`).

### 2. Real Docker External Stop Integration Test
```bash
./scripts/ci-local.sh test-integration ./internal/stack -run TestWatcherDetectsExternalStopWithin3Seconds
```
Result:
```text
=== RUN   TestWatcherDetectsExternalStopWithin3Seconds
    observer_integration_test.go:129: External docker stop detected in 5ms after stop (total 299ms from stop start); state="stopped (unexpected)"
--- PASS: TestWatcherDetectsExternalStopWithin3Seconds (0.97s)
PASS
```
Detected in **5ms** after `docker stop` completed (well below the ≤ 3,000ms AC).

## Unverified / Notes

- Restarting the host Docker daemon itself is forbidden by `AGENTS.md` §7 (no sudo / no modifying host Docker daemon); stream interruption & reconnect recovery was verified via unit tests with `FakeEngine.PingErr`.
- `go test -race` pending host `gcc` installation.

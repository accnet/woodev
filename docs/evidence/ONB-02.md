# Evidence — ONB-02: Port allocation & conflict resolution

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/ONB-02-port-allocation`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, golangci-lint v2.15.0

## Deliverables

- `internal/platform/ports.go`:
  - `PortPlan`, `IsPortAvailable` (dual-stack `127.0.0.1` + `[::1]` TCP listen probe), `SuggestPorts` / `SuggestPortsWithProbe` preferring `8080/8443/8025/8081/7070` with non-colliding priority fallbacks.
  - `CheckPortsBeforeStart`: race-guard port check immediately before `docker compose up`, returning typed `core.ConflictError` enriched with holding process name from `/proc/net/tcp` when readable.
- `internal/stack/manager.go`: default `defaultPreStartPortCheck` wired into `StartStack` (skips ports already bound by running containers of the same WooDev project so idempotent `StartStack` stays safe).
- `internal/platform/ports_test.go` & `internal/stack/port_conflict_test.go`: unit + real loopback socket conflict tests.

## Commands & Results

```bash
./scripts/ci-local.sh ci
```
Result:
- `golangci-lint`: **0 issues**
- `internal/platform`: **PASS** (`0.034s`) — `TestSuggestPortsWithSimulatedBusyDefaults` & `TestCheckPortsBeforeStartDetectsRealOccupiedSocket`.
- `internal/stack`: **PASS** (`0.681s`) — `TestStartStackFailsCleanlyWhenPortGrabbedBeforeUp` verifies real TCP listener grabbed before `StartStack` causes job `failed` with code `conflict` and exact port number.
- Reproducible build: **PASS** (`assets=10b6ed421cae`).

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

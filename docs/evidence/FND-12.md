# Evidence — FND-12: JSON API, Unix socket, CLI skeleton (ADR-006)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/FND-12-api-cli`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, golangci-lint v2.15.0

## Deliverables

- `internal/api/`:
  - `types.go`: `/api/v1` DTOs (`VersionResponse`, `StatusResponse`, `JobsResponse`, `ErrorEnvelope`) matching `docs/contracts/api.md`.
  - `server.go`: Unix-socket JSON HTTP server (`0600` socket inside `0700` dir), `X-WooDev-Daemon-Version` / `X-WooDev-API-Version` headers, rejects incompatible API versions with `412 Precondition Failed`, maps `core.AppError` to structured JSON error envelopes. Endpoints: `/api/v1/version`, `/api/v1/status`, `/api/v1/jobs`, `/api/v1/jobs/{id}`, `POST /api/v1/jobs/{id}/cancel`.
  - `client.go`: Go HTTP-over-Unix-socket client + `CheckVersionCompat` used by CLI.
  - `api_test.go`: socket `0600` permission verification, JSON round-trip, `ErrNotFound` decoding, `412` API mismatch rejection, socket removal on shutdown.
- `internal/app/`:
  - `lock.go`: `InstanceLock` via `unix.Flock(LOCK_EX|LOCK_NB)` on `state/woodev.lock` (`0600`), persists PID, returns `ErrConflict` with running PID on second acquisition.
  - `daemon.go`: `Daemon` composition root (`InstanceLock` → `store.Store` → persisted `state/bootstrap.token` (`0600`) → `events.Bus` → `jobs.Engine` + `RecoverOnStartup` → `docker.Client` → `web.Server` on `127.0.0.1:7070` → `api.Server` on Unix socket `0600`), implementing `api.Backend`.
  - `daemon_test.go`: `InstanceLock` conflict test + full real-binary subprocess CLI ↔ daemon E2E test.
- `cmd/woodev/main.go`: cobra commands `woodev serve`, `woodev version [--daemon]`, `woodev status [--json] [--no-autostart]`, `woodev open [--no-browser]`, with transparent detached daemon auto-start (`Setsid: true`).

## Commands & Results

```bash
./scripts/ci-local.sh ci
```
Result:
- `golangci-lint run ./...` (including `depguard` verifying `internal/api` never imports `internal/store` or `internal/docker`): **0 issues**
- `internal/api`: **PASS** (`0.027s`) — verified socket mode `0600`, round-trip RPC, `412` incompatible API version rejection, socket cleanup.
- `internal/app`: **PASS** (`0.785s`) — built real `woodev` binary, verified:
  1. `woodev serve` creates Unix socket with mode `0600`.
  2. Second `woodev serve` exits with code `4` (`ErrConflict`) reporting running daemon PID.
  3. `woodev status --json --no-autostart` queries daemon over Unix socket and returns matching PID.
  4. `woodev open --no-browser` prints valid `http://127.0.0.1:<port>/auth?token=...` verified via HTTP `302`.
  5. Stopping daemon and running `woodev status --json` auto-starts detached daemon and returns live JSON status.
- Reproducible build: `assets=10b6ed421cae` identical across two consecutive builds.

## Unverified / Notes

- `go test -race` pending host `gcc` installation (logged in `docs/planning/progress.md` → Needs human).

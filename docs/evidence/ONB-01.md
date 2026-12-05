# Evidence — ONB-01: Preflight checks

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/ONB-01-preflight`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, Docker Engine 29.9.1, Compose v5.6.0, golangci-lint v2.15.0

## Deliverables

- `internal/platform/preflight.go`: 9 structured preflight checks (`docker.daemon`, `compose.version`, `workspace.fs`, `workspace.acl`, `disk.free`, `ports.host_services`, `ports.woodev_defaults`, `selinux.mode`, `systemd.autostart`) with `ok`/`info`/`warn`/`blocker` severity and remediation hints.
- `internal/platform/preflight_test.go`: unit tests covering every check and severity branch with synthetic fixtures.
- `internal/platform/preflight_integration_test.go`: real host integration test verifying port 80/3306 reported as `warn` with 0 blockers.
- `internal/api/{server.go,client.go}` & `internal/app/daemon.go`: `GET /api/v1/doctor` returning `platform.PreflightReport` JSON.
- `cmd/woodev/main.go`: `woodev doctor [--json]` printing formatted preflight table (exits code 5 if any blocker exists).

## Commands & Results

### 1. Local CI + Real Host Integration + `woodev doctor`
```bash
./scripts/ci-local.sh ci
./scripts/ci-local.sh test-integration ./internal/platform
./bin/woodev doctor
```
Result:
- `golangci-lint`: **0 issues**
- `TestRunPreflightRealDevMachine`: **PASS** (`0.09s`)
- `./bin/woodev doctor` output on real AlmaLinux 9.8 WSL2 host:
```text
WooDev Preflight Report (AlmaLinux 9.8 (Olive Jaguar) amd64, WSL2)

[OK]      docker.daemon          Docker Engine 29.9.1 reachable
[OK]      compose.version        Docker Compose v5.6.0 (>= v2.20)
[OK]      workspace.fs           /home/accnet/WooDev on ext4
[OK]      workspace.acl          Default POSIX ACLs verified (ADR-004)
[OK]      disk.free              862.2 GiB available
[WARN]    ports.host_services    Host ports already in use: 80, 3306
          hint: WooDev defaults to 8080/8443 and keeps MariaDB internal so existing host services remain untouched.
[OK]      ports.woodev_defaults  Default ports 8080 (HTTP), 8443 (HTTPS), 8025 (Mailpit), 7070 (Panel) are available
[OK]      selinux.mode           SELinux mode: disabled
[OK]      systemd.autostart      systemd active — user service autostart supported
```

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

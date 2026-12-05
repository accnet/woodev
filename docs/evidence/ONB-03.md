# Evidence — ONB-03: Workspace init

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/ONB-03-workspace-init`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, golangci-lint v2.15.0

## Deliverables

- `internal/settings/settings.go`: typed `Config` model (default `8080/8443/7070/8025/8081`, `.localhost`, `php-8.3`, `uid-acl`), validation, transactional SQLite `Service` (`Load`, `Save`, `SetKey`).
- `internal/settings/init.go`: `InitWorkspace` creating `~/WooDev/{sites,backups,state,state/secrets,state/ca,generated/{compose,nginx,php/<rt>/{pools,conf},valkey},cache/wp}` with `0700`/`0750` permissions, rejecting `/mnt/*` and DrvFS mounts, verifying real POSIX default ACL support (`fsutil.TestACLSupport`), seeding non-overwriting secrets/base configs (`mariadb_root_password`, `valkey.conf`, `users.acl`, `00-default.conf`, FPM `00-global.conf` + `01-default.conf`), and seeding default runtime row in SQLite.
- `internal/settings/init_test.go`: unit + real ext4 POSIX ACL tests verifying `/mnt/*` rejection, `0700`/`0750` permissions, idempotency, preservation of existing secrets & user files, and SQLite settings persistence.

## Commands & Results

```bash
./scripts/ci-local.sh ci
```
Result:
- `golangci-lint`: **0 issues**
- `internal/settings`: **PASS** (`0.116s`)
- Reproducible build: **PASS** (`assets=10b6ed421cae`).

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

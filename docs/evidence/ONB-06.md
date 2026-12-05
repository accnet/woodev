# Evidence — ONB-06: Startup reconcile & autostart

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/ONB-06-reconcile-autostart`
- **Environment:** AlmaLinux 9.8 (WSL2, systemd active), Go 1.27.4, golangci-lint v2.15.0

## Deliverables

- `internal/app/reconcile.go`: `Daemon.ReconcileOnStartup` comparing desired `compose.yaml` SHA-256 hash against both SQLite `compose_hash` and on-disk `compose.yaml`, re-applying cleanly on drift, and submitting `stack.start` when `Initialized && AutoStart && DockerReachable && StackHealth != "healthy"`. Wired into `Daemon.Run` alongside FND-07 `RecoverOnStartup`.
- `internal/platform/autostart.go`: user-level systemd unit (`~/.config/systemd/user/woodev.service`, no sudo, never touches `/etc/systemd/system/`) with `RenderUserSystemdUnit`, `InspectAutostart`, `InstallUserSystemdUnit`, `UninstallUserSystemdUnit`, and clear fallback guidance when systemd is inactive.
- `cmd/woodev/main.go`: `woodev autostart [status|install|uninstall]`.
- `internal/app/reconcile_test.go` & `internal/platform/autostart_test.go`: tests covering compose drift recovery, `AutoStart` true/false honoring, unit rendering/install/uninstall, and non-systemd fallback error/hint.

## Commands & Results

```bash
./scripts/ci-local.sh ci
./bin/woodev autostart status
```
Result:
- `golangci-lint`: **0 issues**
- `internal/platform`: **PASS** (`0.042s`)
- `internal/app`: **PASS** (`0.956s`)
- `./bin/woodev autostart status`:
```text
Systemd active: true
Installed:      false
Unit path:      /home/accnet/.config/systemd/user/woodev.service
```

## Manual Verification Checklist (WSL Reboot — `Needs human`)

Per `AGENTS.md` §7, the agent does not run `wsl --shutdown`. Human operator verification steps:
1. Run `woodev autostart install` (installs & enables `~/.config/systemd/user/woodev.service`).
2. From Windows PowerShell run `wsl --shutdown`, then open a new WSL2 AlmaLinux shell.
3. Run `systemctl --user status woodev.service` and `woodev status` — verify daemon & shared stack come up automatically and existing sites respond.

## Unverified / Notes

- `wsl --shutdown` reboot test recorded in `docs/planning/progress.md` → Needs human.
- `go test -race` pending host `gcc` installation.

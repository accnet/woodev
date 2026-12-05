# Evidence — REL-02 (Release `v0.1.0` MVP)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/REL-02-release-v0.1`
- **Commit Base:** `c536d53`

## Release Deliverables Created

- `scripts/release.sh` — Reproducible cross-compiler (`CGO_ENABLED=0 -trimpath -buildvcs=false`) producing `linux/amd64` and `linux/arm64` static single binaries + verified `SHA256SUMS`.
- `scripts/install.sh` — Zero-sudo user-space installer (`~/.local/bin/woodev`) with mandatory `sha256sum` verification, architecture detection, and PATH guidance.
- `README.md` — Quickstart, requirements, CLI cheat sheet, architecture & security summary, and troubleshooting guide.
- `CHANGELOG.md` — Complete `v0.1.0` MVP release changelog (P0–P4).
- `.gitignore` — Added `dist/` to ensure release binaries are never committed to Git.

## Build & Clean-Install Verification

Command:
```bash
VERSION=v0.1.0 ./scripts/release.sh
WOODEV_VERSION=v0.1.0 WOODEV_DIST_DIR=./dist WOODEV_INSTALL_DIR=/tmp/woodev-rel02-install-test ./scripts/install.sh
/tmp/woodev-rel02-install-test/woodev doctor
```

Results (AlmaLinux 9.8 WSL2, Go `go1.27.4`):
- `woodev-v0.1.0-linux-amd64` (`18M`): `e7117d2f1bbb4ea65faf249cf25b54aae345920b17f03d7c869bd17095d8e2fb` (`OK`)
- `woodev-v0.1.0-linux-arm64` (`17M`): `478e06c70178718947b4717b7aba0347ff06c69b7b4b83f164e9bf752188f2a7` (`OK`)
- Installed `woodev version`: `woodev v0.1.0 (commit=c536d53 built=2026-12-05T02:58:25Z go=go1.27.4 linux/amd64 assets=2ffe7ebba295)`
- Installed `woodev doctor`: all prerequisites `[OK]` (`docker.daemon`, `compose.version`, `workspace.fs`, `workspace.acl`, `disk.free`, `ports.woodev_defaults`, `selinux.mode`, `systemd.autostart`) and non-blocking `[WARN]` noting host ports `80, 3306` are untouched.

## Threat-Model Security Review Sign-Off (`v0.1.0`)

| Control / Threat | Verification | Status |
|---|---|---|
| Localhost-only panel binding (`127.0.0.1:<port>`) | `internal/web/server.go`, `security_test.go` | PASS |
| DNS-rebinding defense (Host allowlist → `421`) | `internal/web/security.go`, `security_test.go` | PASS |
| CSRF & Origin enforcement (`SameSite=Strict`, `X-CSRF-Token`, Origin allowlist) | `internal/web/security.go`, `security_test.go` | PASS |
| Unix socket API `0600` permissions + version header checks | `internal/api/server.go`, `api_test.go` | PASS |
| Zero host-shell endpoints; container PTY & WP-CLI strictly non-root `UID:GID` (`20001..59999`) | `internal/terminal/service.go`, `cmd/woodev/cli_site_wp_logs.go`, `TERM-01`, `CLI-01` | PASS |
| Zero shell interpolation with user inputs (`exec.Command` / Docker exec `[]string`) | `internal/execx`, `internal/platform/launcher.go`, `cmd/woodev/` | PASS |
| Per-site filesystem & DB isolation (ADR-004 default ACLs, `open_basedir`, blocked `custom.ini` directives, `^wp_`/`^u_` drop guard) | `FS-01`, `DB-01`, `RT-02`, `REL-01` | PASS |
| Safe deletion without following symlinks (`unlinkSymlinksSafely`, `fsutil.SafeRemoveAll`) | `SITE-08`, `REL-01` | PASS |
| Secrets masked by default & audit-logged on reveal; zero plaintext secrets in initial HTML | `SITE-06`, `internal/site/orchestrator.go` | PASS |
| Strict Docker container/network/volume scoping (`dev.woodev.managed=true`) | `internal/docker`, `internal/stack`, all integration tests | PASS |

## Unverified / Deferred to Human

- Clean-machine verification on **Ubuntu WSL2** (only AlmaLinux 9.8 WSL2 is available on this host).
- Manual **WSL reboot (`wsl --shutdown`)** autostart check (tracked in `progress.md` → `Needs human`).
- `-race` detector run pending host `gcc` installation.

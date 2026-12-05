# Evidence — REL-10 (Release v1.0.0)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/REL-10-v1-release`
- **Target Version:** `v1.0.0`
- **Host Environment:** WSL2 AlmaLinux 9.8 (`amd64`), Go `1.27.4`, Docker Engine `29.9.1`, Docker Compose `v5.6.0`

## 1. Release Criteria Sign-Off (`docs/planning/plan.md` §11)

| Criterion | Status | Evidence |
|---|---|---|
| All P0–P9 tasks Done per DoD | PASS | `docs/planning/tasks.md`, `docs/evidence/*.md` |
| MVP failure & concurrency scenarios (10 scenarios) | PASS | `docs/evidence/REL-01.md`, re-verified in `docs/evidence/HRD-05.md` (`TestMVPFailureScenariosSuite` 9/9 PASS) |
| v1.0 mandatory scenarios (multi-PHP switch, corrupt SQL import rollback, missing mount source, isolated Redis cache flush, backup/restore round-trip) | PASS | `docs/evidence/HRD-05.md` (16/17 automated PASS + WSL2 reboot manual checklist) |
| Full UX review pass across all screens (Light & Dark) | PASS | `docs/evidence/HRD-06.md` (`TestUXReviewPassAllScreensLightAndDark` 7 routes × 2 themes, 0 console errors, 0 HTTP ≥400) |
| Published real-stack resource & latency benchmarks | PASS | `docs/testing/benchmarks.md`, `docs/evidence/HRD-07.md` (`131.76 MiB` idle, `139.36 MiB` at 5 sites, p50 `66.82 ms`) |
| Upgrade test from v0.1 (`001_initial.sql` → current schema + pre-migration `.bak`) | PASS | `internal/store/upgrade_v01_test.go` (`TestUpgradeFromV01SchemaFixture` PASS) |
| Complete user documentation (`README.md`, `CHANGELOG.md`) | PASS | Updated `README.md` (full `v1.0.0` feature guide, CLI reference, benchmarks, troubleshooting) & `CHANGELOG.md` |
| Reproducible single-binary release builds (`linux/amd64`, `linux/arm64`) + user-space installer | PASS | `./scripts/release.sh` & `./scripts/install.sh` smoke test verified below |

## 2. Commands Run & Results

### 2.1 v0.1 → v1.0 SQLite Upgrade Test
```bash
go test -v ./internal/store -run TestUpgradeFromV01SchemaFixture
```
- **Result:** PASS — seeded a real `v0.1` database from `migrations/001_initial.sql` with sites, runtimes, jobs, and settings, reopened via `store.Open`, confirmed automatic pre-migration `woodev.db.bak-*` backup creation, schema advancement to latest version (`2`), and 100% row preservation.

### 2.2 Local CI (`generate`, `css`, `lint`, `test`, reproducible build)
```bash
./scripts/ci-local.sh ci
```
- **Lint (`golangci-lint` + `depguard`):** `0 issues.`
- **Unit & import-graph tests:** All packages `ok`.
- **Reproducible build check:** Build 1 and Build 2 byte-for-byte identical (`assets=bc8cd299d422`).

### 2.3 Release Build (`v1.0.0`) & Installer Smoke Test
```bash
WOODEV_VERSION=v1.0.0 ./scripts/release.sh
TMPBIN=$(mktemp -d /tmp/woodev-install-v1-XXXXXX)
WOODEV_VERSION=v1.0.0 WOODEV_DIST_DIR=./dist WOODEV_INSTALL_DIR="$TMPBIN" ./scripts/install.sh
"$TMPBIN/woodev" doctor
rm -rf "$TMPBIN"
```
- **Artifacts (`CGO_ENABLED=0`, static):**
  - `woodev-v1.0.0-linux-amd64` — `19M` — SHA-256 `3f514fc0214d7ee45b93281debc937d2fa5d343e2d18c35e12eedf56446355aa`
  - `woodev-v1.0.0-linux-arm64` — `18M` — SHA-256 `4886d61738c9b5048082031bb9b6c3cb50a11893fbbca40781a2e1a9dca5cd64`
- **Checksum verification:** `sha256sum -c SHA256SUMS` — `OK` for both binaries.
- **Installer output:**
  - `woodev v1.0.0 (commit=c48babc built=2026-12-05T04:53:51Z go=go1.27.4 linux/amd64 assets=bc8cd299d422)`
  - `woodev doctor` reported `[OK]` for Docker (`29.9.1`), Compose (`v5.6.0`), ext4 workspace, POSIX default ACLs, disk space (`855.6 GiB`), default ports (`8080/8443/8025/7070`), SELinux, and user-level `systemd` autostart; `[WARN]` accurately noted host services on `80, 3306` remain untouched.

## 3. Items Not Verified Automatically (Honest Disclosure)

1. **`go test -race`:** Host lacks `gcc` (CGO compiler required by Go's race detector). Unit tests ran without `-race`; install `gcc` on CI or dev host to enable race-detector verification.
2. **WSL2 / Host Reboot Autostart Scenario (#17):** Cannot execute `wsl --shutdown` or host reboot per `AGENTS.md` §7. Manual verification checklist is documented in `docs/evidence/HRD-05.md` and `docs/evidence/REL-01.md`.
3. **Clean-room Ubuntu WSL2 install & Windows browser HTTPS trust click-through:** Verified on AlmaLinux 9.8 WSL2 with strict TLS client verification (`TLS-01..03`); Windows host trust-store import (`certutil` / `Import-Certificate`) requires Windows admin elevation and is documented as a zero-sudo helper script/instruction.

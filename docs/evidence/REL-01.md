# Evidence — REL-01 (MVP Failure-Scenario Suite)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/REL-01-mvp-failure-scenarios`

## Summary & Bug Found + Fixed

- Built comprehensive real-stack automated failure-scenario integration test suite in `internal/app/mvp_failure_scenarios_integration_test.go` (`TestMVPFailureScenariosSuite`) running on an isolated Docker Compose project (`woodev-test-gemini-rel01-*`) with random free ports and full cleanup.
- **Real bug caught & fixed during REL-01:** `Orchestrator.ApplyPool` call sites in `internal/site/orchestrator.go` and `internal/site/enable_disable.go` were not loading `sites/<slug>/conf/php/custom.ini` into `runtime.PoolSpec.CustomINIContent`. Added `Orchestrator.readSiteCustomINI` and wired it into create, enable, and disable-undo paths so user PHP overrides are both applied and syntax-validated with line numbers.

## Automated Scenarios Verified (`go test -v -tags=integration -run TestMVPFailureScenariosSuite ./internal/app/...`)

| # | Subtest | Result | Duration | What Was Proven |
|---|---|---|---|---|
| 1 & 2 | `01_MultiSiteAndConcurrentCreate` | PASS | 4.66s | 3 sites (`alpha-wp`, `beta-blank`, `gamma-blank`) created concurrently under canonical locks; unique UIDs allocated; all 3 return HTTP 200. |
| 3 | `02_RestartSharedServiceRecoversCleanly` | PASS | 9.85s | Restarted `mariadb` and `php-8.3` sequentially via daemon; `alpha-wp` returns HTTP 200 with intact WordPress content. |
| 4 | `03_OccupiedPortDetectedCleanly` | PASS | 0.01s | Bound a live TCP listener on a host port; `platform.CheckPortsBeforeStart` returned typed `core.ErrConflict`. |
| 5 | `04_DockerUnreachableGracefulDegradation` | PASS | 0.09s | Pointed `docker.Client` at nonexistent socket; preflight flagged blocker and `Daemon.Status` cleanly returned `DockerReachable=false`, `StackHealth="docker_unavailable"` without panicking. |
| 6 | `05_BrokenNginxAndPHPConfigRejectedWithoutDowntime` | PASS | 4.55s | Injected broken `custom.conf` (`nginx -t` failed with line 1 error, rolled back) and broken `custom.ini` (`ParseCustomINI` failed with line 1 error, rolled back); healthy site `alpha-wp` remained HTTP 200 throughout; fixing configs restored `gamma-blank` to HTTP 200. |
| 7 | `06_PermissionIsolationAndHostEditability` | PASS | 0.24s | File created inside `php-8.3` as `alpha` UID was edited directly by host user (ADR-004 default ACL); `beta` UID attempting to write into `alpha-wp/public` received `DENIED`. |
| 8 | `07_SafeSiteDeleteSymlinkAnd0700AndDBExport` | PASS | 0.89s | Deleted `beta-blank` containing symlink to external temp dir and PHP-owned `0700` dir; external target untouched, site dir fully removed, pre-delete `.sql.gz` verified valid gzip. |
| 9 | `08_ForceRecreateContainersZeroDataLoss` | PASS | 5.25s | Ran `docker compose up -d --force-recreate` on all shared services; MariaDB volume & site files survived intact, `alpha-wp` recovered to HTTP 200. |
| 10 | `09_DaemonShutdownMidProvisioningRecoveryOnRestart` | PASS | 0.33s | Inserted simulated interrupted `running` job in SQLite, stopped daemon, booted fresh daemon on same workspace; `RecoverOnStartup` transitioned orphan job out of `running`; `alpha-wp` remained HTTP 200. |

Total suite duration: **`37.85s`** — **100% PASS**.

## Manual Verification Checklist (WSL Reboot — Deferred to Human per AGENTS.md §7)

Because agents must never run `wsl --shutdown` on the user's host:
1. Run `woodev init` and `woodev autostart install` (`~/.config/systemd/user/woodev.service`).
2. Create a WordPress site (`woodev site create demo`).
3. From Windows PowerShell, run `wsl --shutdown`, then reopen WSL2.
4. Verify `systemctl --user status woodev.service` is `active (running)`, `woodev status` shows stack `healthy`, and `http://demo.localhost:8080` returns HTTP 200.

## Unverified / Notes

- Host lacks `gcc`, so unit tests ran without `-race`.
- Manual WSL reboot item tracked in `docs/planning/progress.md` → `Needs human`.

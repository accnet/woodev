# Evidence — HRD-05 · Full mandatory scenarios suite

- **Task:** HRD-05 (Phase P9)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Complete 17 Mandatory Scenarios Verification Matrix

| # | Mandatory Scenario | Automated Test / Evidence | Status |
|---|---|---|---|
| 1 | Multi-site coexistence (multiple WP/Woo/Blank sites) | `TestMVPFailureScenariosSuite/01_MultiSiteAndConcurrentCreate` (`34.23s`) | **PASS** |
| 2 | 3+ concurrent site creations without lock/UID/DB collisions | `TestMVPFailureScenariosSuite/01_MultiSiteAndConcurrentCreate` | **PASS** |
| 3 | Restart shared service recovers cleanly | `TestMVPFailureScenariosSuite/02_RestartSharedServiceRecoversCleanly` | **PASS** |
| 4 | Occupied host port detected before mutating stack | `TestMVPFailureScenariosSuite/03_OccupiedPortDetectedCleanly` | **PASS** |
| 5 | Docker Engine unreachable / stopped degrades gracefully | `TestMVPFailureScenariosSuite/04_DockerUnreachableGracefulDegradation` | **PASS** |
| 6 | Broken Nginx `custom.conf` & PHP `custom.ini` rejected without neighbor downtime | `TestMVPFailureScenariosSuite/05_BrokenNginxAndPHPConfigRejectedWithoutDowntime` | **PASS** |
| 7 | ADR-004 host/container permissions & cross-site UID isolation | `TestMVPFailureScenariosSuite/06_PermissionIsolationAndHostEditability` | **PASS** |
| 8 | Safe site deletion (symlinks & external targets untouched, 0700 cleanup, pre-delete DB dump) | `TestMVPFailureScenariosSuite/07_SafeSiteDeleteSymlinkAnd0700AndDBExport` | **PASS** |
| 9 | Force recreate containers preserves all site files & DB data | `TestMVPFailureScenariosSuite/08_ForceRecreateContainersZeroDataLoss` | **PASS** |
| 10 | Panel/daemon shutdown mid-provisioning recovers cleanly on restart | `TestMVPFailureScenariosSuite/09_DaemonShutdownMidProvisioningRecoveryOnRestart` | **PASS** |
| 11 | Switch PHP runtime version (`8.3 ↔ 8.2`) with zero data loss & neighbor isolation | `TestSwitchSiteRuntimeIntegration` (`20.02s`, `docs/evidence/RT-11.md`) | **PASS** |
| 12 | Broken SQL import leaves existing DB untouched with exact MariaDB line error | `TestImportSQLSafeIntegration` (`10.01s`, `docs/evidence/DB-11.md`) | **PASS** |
| 13 | External mount source deleted on host ("source mount bị mất") + 2-site repo sharing | `TestExternalMountsMultiSiteAndMissingSourceSafety` (`20.27s`, `docs/evidence/MNT-02.md`) | **PASS** |
| 14 | Clear Valkey/Redis object cache on Site A (panel & WP-CLI) never affects Site B | `TestRedisObjectCacheAndCrossSiteFlushIsolation` (`45.14s`, `docs/evidence/RDS-03.md`) | **PASS** |
| 15 | Backup → mutate DB & files → restore round-trip matches original + restore to new site | `TestBackupRestoreRoundTripMandatoryScenario` (`30.03s`, `docs/evidence/BKP-03.md`) | **PASS** |
| 16 | Clone site isolation + HTTPS strict TLS + Xdebug DBGp + Port migration + Drift repair | `TestSiteCloneEditAndBlankPHPIntegration`, `TestLocalCAAndSiteHTTPSToggleIntegration`, `TestXdebugToggleAndDBGpConnection`, `TestHardeningDriftStatsRecoveryAndPortMigration` | **PASS** |
| 17 | WSL2 host reboot / autostart recovery | Manual checklist (per `AGENTS.md` §7: agent must never run `wsl --shutdown`). Steps documented in `README.md` & `docs/evidence/REL-01.md`. | **MANUAL CHECKLIST** |

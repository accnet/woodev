# Evidence — MNT-02 · Apply mounts

- **Task:** MNT-02 (Phase P8)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `internal/app/mounts.go` (`MountImpact`, `AttachSiteMount`, `DetachSiteMount`) and wired `ActiveExternalMountSpecs` (`MountInNginx: true`) into `buildCurrentSpec` and `SiteMountContainerDirs` into `site.Orchestrator.buildPoolSpec` (`open_basedir`).
- `AttachSiteMount` renders compose + selectively recreates `nginx` + PHP runtimes with health checks (rolling back `compose.yaml` on error), refreshes PHP-FPM `open_basedir`, and symlinks `sites/<slug>/public/<target_rel> → /srv/ext/<id>`.
- `DetachSiteMount` unlinks strictly the symlink (`os.ModeSymlink` check) without touching host repo files.

## Verification
- `go test -v -tags=integration -run TestExternalMountsMultiSiteAndMissingSourceSafety ./internal/app`: PASS (`20.27s`):
  - Verified mounting 1 host repo into 2 sites simultaneously + live edit reflection (`V1 → V2`).
  - Verified detaching site A leaves host repo untouched & site B operational.
  - Verified mandatory "source mount bị mất" scenario: deleting host repo sets `SourceMissing: true` and does NOT crash shared stack Compose render!

# Evidence — MNT-03 · Mounts tab UI

- **Task:** MNT-03 (Phase P8)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Replaced placeholder Mounts tab in `internal/web/views/site_detail.templ` with `internal/web/views/site_mounts.templ` and `internal/web/mounts_handlers.go`:
  - Shared Container Impact notice, Attached External Repositories list (with `Mounted` / `Source Missing on Host` badges, `ACLUndoCmd`, and safe `Unlink`), Attach Repository form (with `rw` ACL confirmation checkbox), and Shared Host Repositories registry.

## Verification
- `go test -v -tags=integration -run TestMountsTabUIPlaywright ./internal/web`: PASS (`1.98s`).
- Screenshots inspected (Light & Dark): `test-results/mnt-03/mounts-light.png`, `test-results/mnt-03/mounts-dark.png`.

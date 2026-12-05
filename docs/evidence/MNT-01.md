# Evidence — MNT-01 · Mount model & validation [contract]

- **Task:** MNT-01 (Phase P8)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary of Changes
- Implemented `internal/mounts/model.go`, `validate.go`, `repo.go`, `mounts_test.go`:
  - `Mount{ID, HostPath, ContainerDir, Kind(plugin|theme|custom), Mode(ro|rw), ACLApplied, SourceMissing, ACLUndoCmd, Sites[]}` persisted in SQLite `mounts` & `site_mounts`.
  - `ValidateHostPath` enforces absolute existing directory, rejects forbidden roots (`/`, `$HOME`, `/etc`, `/mnt/c`, etc.), rejects overlap with WooDev workspace/sites, rejects nested mounts while allowing exact same repo to be shared across multiple sites.
  - `ApplyHostACLs` applies reversible POSIX ACLs (`u:<uid>:rX|rwX`, `u:101:rX`) and displays exact `ACLUndoCommand`; `rw` requires explicit `ConfirmACL`.

## Verification
- `go test -v ./internal/mounts/...`: PASS (`TestValidateHostPathSecurityRules`, `TestResolveTargetRel`).

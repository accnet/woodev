# Evidence — SITE-08: Safe site deletion with pre-delete DB export & symlink safety

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/SITE-08-delete-site` (`/home/accnet/woodev-gemini-SITE-08`)

## Summary of Changes
- Implemented `internal/site/delete.go`:
  - `Orchestrator.Delete(ctx, slug, exportDB, actor)`: executes a resumable `site.delete` job under canonical locks (`R(stack)`, `R(runtime:<rt>)`, `W(site:<slug>)`):
    1. `mark_deleting`
    2. `optional_export_db` (when `exportDB == true`, streams gzipped `mariadb-dump` into `<workspace>/backups/pre-delete/<slug>-<ts>.sql.gz`)
    3. `remove_nginx_vhost_and_alias`
    4. `remove_fpm_pool`
    5. `drop_database_and_user` (strictly guarded by `^wp_` / `^u_`)
    6. `unlink_external_mount_symlinks` (Lstat/ReadDir walk unlinking symlinks inside `sites/<slug>` without ever following targets)
    7. `unlock_and_safe_remove_dir` (container-assisted `-xdev ! -type l` unlock for restrictive PHP-owned `0700` dirs + `fsutil.SafeRemoveAll`)
    8. `delete_registry_and_release_allocations` (`ReleaseAndDelete` freeing `uid`/`redis_db` + cascading `site_secrets`)
  - Added `site.delete` reconstruction to `BuildRecoverySpec`.
- Wired `DELETE /api/v1/sites/{slug}?export_db=...` in `internal/api/{server,client}.go`, `internal/app/daemon.go`, and HTMX `POST /sites/{slug}/delete` & `DELETE /sites/{slug}` enforcing typed slug confirmation (`confirm_slug == slug`, 422 on mismatch) in `internal/web/sites_handlers.go`.
- Added unit safety test (`internal/site/delete_test.go`) and real Docker integration safety test (`internal/site/delete_integration_test.go`).

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-SITE-08 && ./scripts/ci-local.sh ci && go test -v -tags=integration -run TestSiteDeleteSafety ./internal/site
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
=== [3/4] Unit & Import-Graph Tests ===
ok  	github.com/accnet/woodev/internal/site	0.960s
[OK] Local CI passed (assets=5a375e20f8ba).
=== RUN   TestSiteDeleteSafetyRealStackPreDeleteExportAndPHPOwned0700
--- PASS: TestSiteDeleteSafetyRealStackPreDeleteExportAndPHPOwned0700 (13.88s)
PASS
ok  	github.com/accnet/woodev/internal/site	13.889s
```

Verified:
1. Pre-delete gzipped SQL dump saved in `backups/pre-delete/` containing real MariaDB table data.
2. Restrictive `0700` directory owned by container UID `20001` cleanly deleted without `sudo`.
3. External directory and file symlinked inside `sites/<slug>/public/ext-mount` remained **100% untouched**.
4. Vhost, FPM pool, MariaDB DB/user, SQLite site/secrets/allocations cleanly removed; freed UID & RedisDB reused cleanly by subsequent site creation.

## Unverified / Notes
- Delete confirmation dialog UI (`ConfirmDestructive`) will be wired and tested in Playwright during `SITE-05`, `SITE-06`, and `E2E-01`.
- `go test -race` skipped because host lacks `gcc`.

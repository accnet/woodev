# Evidence — SITE-09: Cross-platform Folder, Browser & IDE Launcher

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/SITE-09-open-folder-ide` (`/home/accnet/woodev-gemini-SITE-09`)

## Summary of Changes
- Implemented `internal/platform/launcher.go` with strictly discrete exec args (zero shell interpolation):
  - `WSLUNCPath(distro, linuxPath)`: builds `\\wsl.localhost\<distro>\<path>` for Windows Explorer on WSL2.
  - `BuildFolderCommand`: uses `explorer.exe` (fallback `wslview`) on WSL2 and `xdg-open` on native Linux; returns `DisplayPath` + `core.ErrPrecondition` when missing so UI falls back gracefully to path display + Copy button.
  - `BuildIDECommand`: defaults to `code`, supports configurable `ide_command` validated strictly against `^[a-zA-Z0-9._/@+-]+$` (blocking all shell injection), returns fallback `DisplayPath` if binary not found.
  - `BuildBrowserCommand`: validates strictly `http://`/`https://` URLs and chooses `wslview`/`explorer.exe` (WSL2) or `xdg-open` (Linux).
  - `StartDetached`: non-blocking detached process launch.
- Wired `OpenSiteFolder` & `OpenSiteIDE` into `Daemon`, `web.SiteDetailsExtras`, `POST /sites/{slug}/open-folder`, `POST /sites/{slug}/open-ide` (with graceful path + Copy fallback banner on missing tool), and Folder/IDE buttons in `internal/web/views/site_detail.templ`.
- Added unit tests (`internal/platform/launcher_test.go`).

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-SITE-09 && ./scripts/ci-local.sh ci
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
=== [3/4] Unit & Import-Graph Tests ===
ok  	github.com/accnet/woodev/internal/platform	0.040s
ok  	github.com/accnet/woodev/internal/web	0.133s
[OK] Local CI passed (assets=9950544112d1).
```

Verified:
- WSL2 UNC conversion + `explorer.exe` args, native Linux `xdg-open`, default `code` + custom `phpstorm` IDE launch specs, missing-binary `ErrPrecondition` fallback with `DisplayPath`, and strict rejection of shell injection (`;`, `&&`, `$()`, `|`) and unsafe URL schemes (`javascript:`, `file:`).

## Unverified / Notes
- `go test -race` skipped because host lacks `gcc`.

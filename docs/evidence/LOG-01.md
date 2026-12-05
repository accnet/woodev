# Evidence — LOG-01: Log Source Registry, File Tail/Rotate & Docker Log Streaming

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/LOG-01-log-sources-streaming` (`/home/accnet/woodev-gemini-LOG-01`)

## Summary of Changes
- Implemented `internal/logs/{types,tail,service}.go`:
  - `Service.ListSources` & `ResolveSource`: canonical registry for per-site logs (`site:<slug>:{nginx-error,nginx-access,php-error,wp-debug}` resolved strictly via `fsutil.SafeJoin`), managed Docker service containers (`service:<name>`), and daemon log (`daemon:woodev`); blocks path traversal and invalid IDs.
  - `TailFile`: backward-seeking tail (bounded initial read 256KB), live polling follow, automatic log rotation detection (inode comparison via `syscall.Stat_t`), in-place truncation detection (`size < offset`), delayed file creation handling, and line rate limiting (default 500 lines/sec).
  - Server-side `DetectLevel` (`error|warn|info`) and `Matches` (level threshold + case-insensitive substring filter).
  - `Download`: streams full log files or last 5000 lines of Docker container logs with safe attachment filenames.
- Wired HTTP & API endpoints:
  - Web SSE & download: `GET /logs/sources`, `GET /logs/stream` (SSE `LogLine` + heartbeat), `GET /logs/download` (`internal/web/logs_handlers.go`).
  - Unix-socket API: `GET /api/v1/logs/sources`, `GET /api/v1/logs/stream` (NDJSON for CLI) (`internal/api/server.go`, `internal/app/daemon.go`).
- Added unit tests (`internal/logs/logs_test.go`) and Docker integration test (`internal/logs/docker_integration_test.go`).

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-LOG-01 && ./scripts/ci-local.sh ci && go test -v -tags=integration ./internal/logs
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
[OK] Local CI passed (assets=1cd2e3802170).
=== RUN   TestResolveSourceSecurityAndLevelFilter
--- PASS: TestResolveSourceSecurityAndLevelFilter (0.00s)
=== RUN   TestTailFileHandlesRotationAndTruncation
--- PASS: TestTailFileHandlesRotationAndTruncation (0.49s)
=== RUN   TestDownloadSiteFileLog
--- PASS: TestDownloadSiteFileLog (0.00s)
=== RUN   TestDockerContainerLogFollowAndServerSideFilter
--- PASS: TestDockerContainerLogFollowAndServerSideFilter (2.48s)
PASS
ok  	github.com/accnet/woodev/internal/logs	2.967s
```

## Unverified / Notes
- `go test -race` skipped because host lacks `gcc`.

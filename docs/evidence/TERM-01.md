# Evidence — TERM-01: Per-Site Container PTY WebSocket Backend

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/TERM-01-terminal-backend` (`/home/accnet/woodev-gemini-TERM-01`)

## Dependency Addition (`AGENTS.md` §6)
- Added `github.com/coder/websocket v1.8.15` (pure Go, zero CGO, context-native WebSocket library selected in `SPK-09` & `plan.md` §3).

## Summary of Changes
- Implemented `internal/terminal/service.go`:
  - `BuildSiteExecConfig`: strictly validates site slug and enforces `UID ∈ [20001..59999]` with explicit `User: "<uid>:<uid>"` (preventing root UID and Docker's missing-GID `gid=0(root)` trap found in `SPK-09`), sets `WorkingDir=/srv/sites/<slug>/public`, `HOME=/srv/sites/<slug>/tmp`, `WP_CLI_CACHE_DIR`, `TERM=xterm-256color`, `PS1=woodev@<slug>:\w$ `, and launches `bash --norc --noprofile -i` strictly inside the site's PHP container (zero host shell endpoints).
  - `ServeSiteWS`: validates `Origin` against strict localhost allowlist, requires ready site lifecycle, opens PTY exec before upgrading to WebSocket, handles JSON resize control frames (`{"type":"resize","cols":W,"rows":H}`), enforces idle timeout (30m default), and guarantees clean process teardown (`\x03` + `exit\n` + `ExecInspect` check).
- Added `Hijack()` and `Unwrap()` to `statusWriter` in `internal/web/security.go` so `GET /terminal/site/{slug}` upgrades cleanly to HTTP `101` while remaining protected by session cookie, Host allowlist, and Origin enforcement.
- Wired `GET /terminal/site/{slug}` in `internal/web/terminal_handlers.go`, `internal/web/server.go`, and `internal/app/daemon.go`.
- Added unit tests (`internal/terminal/terminal_test.go`) and real Docker + WebSocket integration test (`internal/terminal/terminal_integration_test.go`).

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-TERM-01 && ./scripts/ci-local.sh ci && go test -v -tags=integration ./internal/terminal
```

```text
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
[OK] Local CI passed (assets=52fb7f307c3c).
=== RUN   TestBuildSiteExecConfigEnforcesNonRootUIDAndSiteIsolation
--- PASS: TestBuildSiteExecConfigEnforcesNonRootUIDAndSiteIsolation (0.00s)
=== RUN   TestParseControlFrameAndOriginAllowlist
--- PASS: TestParseControlFrameAndOriginAllowlist (0.00s)
=== RUN   TestTerminalWebSocketAuthOriginPTYResizeAndZeroLeakRealContainer
--- PASS: TestTerminalWebSocketAuthOriginPTYResizeAndZeroLeakRealContainer (1.89s)
PASS
ok  	github.com/accnet/woodev/internal/terminal	1.898s
```

Verified against real `woodev/php-8.3:<hash>` container:
1. Unauthenticated WS → `401 Unauthorized`; cross-origin WS (`http://evil.example`) → `403 Forbidden`.
2. Authenticated WS → `101 Switching Protocols`; `id` confirmed `uid=20001 gid=20001` (zero root groups); `pwd` confirmed `/srv/sites/term-shop/public`.
3. Resize frame `120x40` → `stty size` confirmed `40 120`.
4. Closing WS left **0 leaked `bash` processes** inside the container.

## Unverified / Notes
- `go test -race` skipped because host lacks `gcc`.

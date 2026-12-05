# Evidence — MAIL-01: Mailpit integration & PHP msmtp verification

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch / Worktree:** `feat/MAIL-01-mailpit` (`/home/accnet/woodev-gemini-MAIL-01`)

## Summary of Changes
- Fixed two real-world `msmtp` issues discovered during live container testing in `internal/runtime/templates/msmtprc`:
  1. Added `account default` block (without it, `msmtp -t -i -C /etc/msmtprc` exited `78` with `account default not found`).
  2. Changed `auto_from on` → `auto_from off` with `from wordpress@woodev.localhost` and `set_from_header auto` (with `auto_from on` under a numeric UID `20001`, `msmtp` sent `MAIL FROM:<unknown>`, which Mailpit rejected with SMTP `553 5.1.3 The address is not a valid RFC 5321 address`).
- Added `internal/stack/mailpit.go`: `MailpitURL(port)` and `MailpitClient.ListMessages(ctx)` querying Mailpit's `/api/v1/messages` HTTP API.
- Added `WebURL` to `stack.ServiceStatus` in `internal/stack/observer.go` (populated for `mailpit` and optional `adminer`) and added an "Open UI" external link action in `internal/web/views/services.templ` when the service is running.
- Added unit tests (`internal/stack/mailpit_test.go`) and real Docker integration test (`internal/stack/mailpit_integration_test.go`).

## Commands & Results

```bash
cd /home/accnet/woodev-gemini-MAIL-01 && go test -v -tags=integration -run TestMailpit ./internal/stack && ./scripts/ci-local.sh ci
```

```text
=== RUN   TestMailpitURLAndClientListMessages
--- PASS: TestMailpitURLAndClientListMessages (0.00s)
=== RUN   TestMailpitReceivesPHPMailFromManagedRuntime
--- PASS: TestMailpitReceivesPHPMailFromManagedRuntime (13.21s)
PASS
ok  	github.com/accnet/woodev/internal/stack	13.218s
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
[OK] Local CI passed (assets=5a375e20f8ba).
```

Verified inside real `axllent/mailpit:latest` + rebuilt `woodev/php-8.3:<hash>` containers on an isolated test network:
- Executing `php -r 'mail("admin@shop.localhost", "[Shop] Password Reset", ...)'` as non-root UID `20001:20001` exited `0` via `sendmail_path = "/usr/bin/msmtp -t -i -C /etc/msmtprc"`.
- Polling Mailpit `/api/v1/messages` confirmed delivery with matching recipient `admin@shop.localhost` and subject `[Shop] Password Reset`.

## Unverified / Notes
- Site Overview Mailpit link will be wired alongside the Site Details page in `SITE-06` (using `stack.MailpitURL`).
- `go test -race` skipped because host lacks `gcc`.

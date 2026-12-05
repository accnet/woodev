# Evidence — ONB-04: First-run wizard UI

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/ONB-04-onboarding-ui`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, templ v0.3.1118, tailwindcss v4.3.5, golangci-lint v2.15.0, Playwright Chromium 1.65.2

## Deliverables

- `internal/web/views/onboarding.templ`: `OnboardingPage`, `OnboardingPreflightList`, `OnboardingForm` (workspace, ports 8080/8443/8025, `.localhost`/`.test`, `php-8.3`, auto-start), `OnboardingJobPanel`, `OnboardingCompleteBanner`, and `WebsitesPlaceholderPage` (`/sites` empty state + CTA).
- `internal/web/onboarding_handlers.go`: `OnboardingService` interface + routes `GET /{$}` (redirects to `/onboarding` until initialized, then `/sites`), `GET /onboarding`, `GET /onboarding/preflight`, `POST /onboarding/init` (with 422 inline field validation + server-side blocker guard), `GET /onboarding/status-cta`, `GET /sites`.
- `internal/app/daemon.go`: wired `Daemon.StartInitJob` (idempotent `onboarding.init` job executing workspace init + ACL check, compose render/validate, stack up, watcher refresh).
- `internal/app/onboarding_ui_integration_test.go`: Playwright E2E test verifying root redirect, Docker blocker disabling submit, resolving blocker, submitting onboarding job, **refreshing mid-job** without losing progress or duplicating job, live SSE completion, and navigating to `/sites` empty state.

## Commands & Results

### 1. Local CI
```bash
./scripts/ci-local.sh ci
```
Result: `golangci-lint` **0 issues**, all unit tests **PASS**, reproducible build **PASS** (`assets=c27503cb6d43`).

### 2. Playwright Full Onboarding E2E (Light + Dark)
```bash
./scripts/ci-local.sh test-integration ./internal/app -run TestOnboardingPlaywrightBlockerMidJobRefreshAndSitesRedirect
```
Result:
```text
=== RUN   TestOnboardingPlaywrightBlockerMidJobRefreshAndSitesRedirect
    onboarding_ui_integration_test.go:178: ONBOARDING_OK=true CONSOLE_ERRORS=[] FAILED_REQS=[]
--- PASS: TestOnboardingPlaywrightBlockerMidJobRefreshAndSitesRedirect (3.86s)
PASS
```
Visually inspected `test-results/onb04-light.png` & `test-results/onb04-dark.png` via image viewer: crisp typography, readable check badges (`ok`/`warn`) and hints, completed `onboarding.init` card, clean Light & Dark contrast.

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

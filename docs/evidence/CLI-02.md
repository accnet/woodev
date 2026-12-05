# Evidence — CLI-02 (`woodev php` CLI)

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/CLI-02-woodev-php-cli`

## Summary of Implementation

- Implemented `cmd/woodev/cli_php.go` and registered `phpCmd` in `cmd/woodev/main.go`:
  - `woodev php list [--json]` — displays installed PHP runtimes and supported catalog (`8.1..8.4`).
  - `woodev php install <version> [--json]` — builds & starts an additional PHP runtime via `/api/v1/runtimes`.
  - `woodev php remove <version> [--json]` — safely removes an unused runtime without deleting other runtime images.
  - `woodev php default <version>` — sets the default PHP runtime for new websites.
  - `woodev php set <slug> <version> [--json]` — switches a site's PHP version via `PATCH /api/v1/sites/{slug}/runtime`.
  - `woodev php <slug> -- <args...>` — executes PHP CLI directly inside the site's active runtime container strictly as non-root `<uid>:<uid>` (`UID ∈ [20001..59999]`), `WorkingDir=/srv/sites/<slug>/public`, auto-TTY, discrete shell-free args, preserving exit code.

## Commands Run & Results

1. **Local CI (`./scripts/ci-local.sh ci`):**
   - `golangci-lint` (`0 issues`), unit tests including `TestBuildPHPExecArgsNonRootAndDiscrete` PASS, reproducible build PASS.
2. **Real-Binary Full-Stack Integration Test (`go test -v -tags=integration -run TestCLIPHPCommandsEndToEnd ./internal/app/...`):**
   - Ran compiled `woodev` binary through `init`, `php list`, `php install 8.2`, `site create cli-php`, `php set cli-php 8.2`, `php cli-php -- -r "echo PHP_MAJOR_VERSION.'.'.PHP_MINOR_VERSION.':'.posix_getuid();"` (verified `8.2:20001`), `php set cli-php 8.3`, and `php remove 8.2`.
   - Result: `--- PASS: TestCLIPHPCommandsEndToEnd (16.03s)`.

## Unverified / Notes

- Host lacks `gcc`, so Go unit tests ran without `-race`.

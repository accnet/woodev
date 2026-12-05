# Evidence — SITE-01: Site model & allocations [contract]

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/SITE-01-site-model`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, golangci-lint v2.15.0

## Deliverables

- `docs/contracts/site.md`: formal contract for `site.Site`, validation rules, atomic SQLite allocation semantics, and `site.Service` interface.
- `internal/site/model.go`: `Kind`, `Lifecycle`, `SecretKind`, `Site`, `CreateRequest`, `ListFilter`, `Service` interface.
- `internal/site/validate.go`: `Slugify`, `ValidateSlug` (`^[a-z0-9][a-z0-9-]{1,40}$`, reserved list), `ValidateDomain` (`.localhost`/`.test`, rejects bare `localhost`), `NormalizeCreateRequest`, deterministic `DeriveDBIdentifiers`.
- `internal/site/repo.go`: SQLite `Repository` with transactional `AllocateAndInsert` (unique UID `20001..59999`, unique RedisDB `1..255`, 32-char crypto-random secrets in `site_secrets`), `ReleaseAndDelete`, `GetBySlug`, `List`, `UpdateLifecycle`, `GetSecret`/`SetSecret`.
- `internal/site/site_test.go`: validation table tests + 20-goroutine concurrent allocation uniqueness test + 5-goroutine duplicate slug race test + release/reuse verification.

## Commands & Results

```bash
./scripts/ci-local.sh ci
```
Result:
- `golangci-lint`: **0 issues**
- `internal/site`: **PASS** (`0.103s`) — 20/20 concurrent allocations unique, 1/5 duplicate slug race succeeded & 4/5 returned `ErrConflict`, release freed UID & RedisDB cleanly.
- Reproducible build: **PASS** (`assets=5a375e20f8ba`).

## Unverified / Notes

- `go test -race` pending host `gcc` installation.

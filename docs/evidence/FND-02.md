# Evidence — FND-02 (Config Paths, Logging, Typed Errors)

- **Task:** FND-02 · Config paths, logging, errors
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

- [internal/core/paths.go](../../internal/core/paths.go): Chuẩn hóa toàn bộ đường dẫn workspace (`~/WooDev` mặc định, override qua `--workspace` flag hoặc `WOODEV_WORKSPACE`, Unix socket `WOODEV_SOCKET` → `$XDG_RUNTIME_DIR/woodev.sock` → `state/woodev.sock`).
- [internal/core/errors.go](../../internal/core/errors.go): Typed errors (`ErrNotFound`, `ErrConflict`, `ErrValidation{Field}`, `ErrPrecondition`, `ErrExternal{Tool}`), ánh xạ sang HTTP status (`422/404/409/412/502/500`), CLI exit codes (`2/3/4/5/6/1`) và `ErrorPayload` JSON an toàn kèm `message` + `hint`.
- [internal/core/logging.go](../../internal/core/logging.go): `slog` dual-output (text ra console + JSON ra file `0600`), helper `WithOp(l, op, site, jobID)`, và tự động redact các trường nhạy cảm (`password`, `secret`, `token`, `*_key`).
- [internal/core/core_test.go](../../internal/core/core_test.go): Unit tests cho path precedence, error mapping, dual logging & secret redaction.

## Lệnh đã chạy & kết quả

- `./scripts/ci-local.sh ci`: `golangci-lint` 0 issues · `go test ./...` PASS (`internal`, `internal/core`) · reproducible build PASS.

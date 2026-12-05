# Evidence — FND-09 (HTTP Server & Security Middleware — ADR-013)

- **Task:** FND-09 · HTTP server & security middleware (ADR-013)
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

- [internal/web/security.go](../../internal/web/security.go): Middleware stack đầy đủ theo ADR-013 (`RequestID → Recover → StructuredLog → SecurityHeaders → HostAllowlist → OriginCheck(non-GET + WS) → SessionAuth(HttpOnly, SameSite=Strict) → Double-Submit CSRF`), bootstrap auth `GET /auth?token=`.
- [internal/web/server.go](../../internal/web/server.go): HTTP server bind cứng `127.0.0.1:<panel_port>`, phục vụ `/assets/` từ `go:embed`, `/healthz`, và graceful shutdown qua context cancellation.
- [internal/web/security_test.go](../../internal/web/security_test.go): 16 table tests kiểm chứng chặn DNS rebinding (`Host: evil.com` → `421`), POST thiếu/sai `Origin` → `403`, POST thiếu/sai `X-CSRF-Token` → `403`, WebSocket thiếu/sai `Origin` → `403`, unauthenticated → `401`, panic recovery → `500`, và luồng bootstrap cookie hợp lệ.

## Lệnh đã chạy & kết quả

- `./scripts/ci-local.sh ci`: `golangci-lint` 0 issues · `ok github.com/accnet/woodev/internal/web` (16/16 subtests PASS).

# Evidence — FND-04 (Store: SQLite + Embedded Migrations)

- **Task:** FND-04 · Store: SQLite + migrations
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

- [internal/store/migrations/001_initial.sql](../../internal/store/migrations/001_initial.sql): Schema v1 đầy đủ 11 bảng (`settings`, `runtimes`, `sites`, `site_secrets`, `allocations`, `mounts`, `site_mounts`, `jobs`, `job_steps`, `activity`, `backups`) khớp [data-model.md](../architecture/data-model.md).
- [internal/store/store.go](../../internal/store/store.go): `modernc.org/sqlite v1.64.0` (pure Go, `CGO_ENABLED=0`), WAL mode, 1 writer connection + 4 read-only connections (`query_only=ON`), file mode `0600`, `PRAGMA quick_check` phát hiện DB hỏng kèm gợi ý restore, tự động backup `woodev.db.bak-*` (`0600`) trước khi áp dụng migration mới.
- [internal/store/store_test.go](../../internal/store/store_test.go): Unit tests migration từ DB rỗng, idempotent khi mở lại, tạo backup trước upgrade v1→v2, phát hiện DB hỏng, concurrent reads khi write.

## Lệnh đã chạy & kết quả

- `./scripts/ci-local.sh ci`: `golangci-lint` 0 issues · `ok github.com/accnet/woodev/internal/store 0.068s` · `CGO_ENABLED=0` static build PASS.

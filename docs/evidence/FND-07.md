# Evidence — FND-07 (Keyed Locks & Crash Recovery)

- **Task:** FND-07 · Keyed locks & crash recovery
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

- [internal/jobs/locks.go](../../internal/jobs/locks.go): `LockManager` keyed RW lock theo thứ tự khóa bắt buộc `stack → runtime:<id> → site:<slug>`, deduplicate khóa trùng (coalesce sang `W`, không nâng cấp khóa giữa chừng), hỗ trợ hủy qua `context.Context`.
- [internal/jobs/recovery.go](../../internal/jobs/recovery.go): `RecoverOnStartup` chuyển mọi job `queued`/`running` sau crash sang `interrupted`, ghi nhận vào bảng `activity`, tự động resume từ bước chưa hoàn tất nếu mọi bước còn lại `Resumable`, ngược lại chạy reverse `Undo` cho các bước đã xong.
- [internal/jobs/locks_recovery_test.go](../../internal/jobs/locks_recovery_test.go):
  - 2 job cùng site chạy tuần tự (`maxConcurrent=1`).
  - 2 job khác site chạy song song.
  - `stack:W` chặn hoàn toàn job site cho tới khi release.
  - 50 job ngẫu nhiên đồng thời với thứ tự lock xáo trộn → 0 deadlock, 50/50 `succeeded`.
  - Subprocess `SIGKILL` test giữa step 2 cho cả 2 nhánh: resumable → tự resume tới `succeeded`; non-resumable → tự chạy `Undo` step 1 tới `rolled_back`.

## Lệnh đã chạy & kết quả

- `./scripts/ci-local.sh ci`: `golangci-lint` 0 issues · `ok github.com/accnet/woodev/internal/jobs` (toàn bộ 50-job concurrency + subprocess `SIGKILL` recovery PASS).

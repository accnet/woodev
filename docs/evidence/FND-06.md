# Evidence — FND-06 (Job Engine Core — ADR-007)

- **Task:** FND-06 · Job engine core
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

- [internal/jobs/types.go](../../internal/jobs/types.go): `Job`, `JobStepView`, `Step{Name, Weight, Resumable, Timeout, Do, Undo}`, `StepContext` với log output giới hạn 64 KiB/step, `LockRequest`, state enum khớp [contracts/lifecycle.md](../contracts/lifecycle.md).
- [internal/jobs/engine.go](../../internal/jobs/engine.go): Worker pool, persist SQLite (`jobs`, `job_steps`, `activity`), progress % theo weight, `Submit`/`Cancel`/`Get`/`List`/`Wait`, publish SSE `JobUpdated`, reverse `Undo` khi step fail/timeout/cancel, trạng thái `failed_rollback` giữ nguyên cả lỗi gốc lẫn lỗi undo.
- [internal/jobs/engine_test.go](../../internal/jobs/engine_test.go): Unit tests cho success + 64 KiB output cap + SSE events, fail giữa → reverse Undo (`[s2, s1]`), Undo fail → `failed_rollback`, step timeout, explicit cancel.

## Lệnh đã chạy & kết quả

- `./scripts/ci-local.sh ci`: `golangci-lint` 0 issues · `ok github.com/accnet/woodev/internal/jobs`.

## Chưa kiểm chứng

- Chưa chạy `-race` trực tiếp trên host do máy dev thiếu `gcc` (`Needs human`).

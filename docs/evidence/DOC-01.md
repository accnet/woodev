# Evidence — DOC-01 (Product Docs)

- **Task:** DOC-01 · Product docs
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

1. [docs/product/requirements.md](../product/requirements.md) — Toàn bộ Functional Requirements (`FR-01.1`…`FR-13.4` map đầy đủ về `F01`–`F13`, phân rõ mốc `MVP`/`v1.0`/`v1.x` và Task IDs) và Non-Functional Requirements (`NFR-01`–`NFR-06`), cập nhật đúng các quyết định đã chốt ngày 2026-12-05 (port `8080/8443` mặc định, `.localhost` mặc định / `.test` tùy chọn, ADR-004 UID+ACL).
2. [docs/product/features.md](../product/features.md) — Feature inventory đầy đủ từ `docs/planning/plan.md` §5 theo 13 nhóm `F01`–`F13`, ánh xạ tới mốc phát hành và Task IDs.
3. [docs/product/user-flows.md](../product/user-flows.md) — 6 user flows cốt lõi (`UF-01` Onboarding, `UF-02` Create Website, `UF-03` Debug Lỗi Website, `UF-04` Switch PHP Version, `UF-05` Backup & Restore, `UF-06` Delete Website). Mỗi flow đều có Preconditions, Happy Path (`UF-XX-H`) và 2–3 Failure Paths (`UF-XX-F1..F3`) kèm cơ chế phục hồi để tham chiếu từ acceptance tests.

## Kiểm chứng đã chạy

- Kiểm tra liên kết markdown nội bộ bằng Python script trên toàn bộ 6 file tài liệu (`docs/product/*.md`, `docs/design/*.md`): `Checked files: 6`, `Broken links: []`.
- Đối chiếu thủ công với `plan.md`, `docs/planning/plan.md`, `docs/architecture/decisions.md` và `docs/planning/tasks.md`:
  - Đủ 13 Feature IDs `F01`–`F13`.
  - Đủ 6 user flows bắt buộc, mỗi flow ≥ 2 failure paths.
  - Phản ánh nhất quán 4 quyết định người dùng 2026-12-05.

## Chưa kiểm chứng / Chờ tiếp theo

- Tham chiếu chéo trực tiếp từ `docs/testing/acceptance-tests.md` sẽ được hoàn tất trong task **DOC-04** (phụ thuộc **DOC-02** sau khi các spike P0 hoàn tất).

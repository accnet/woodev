# Evidence — DOC-02 (Architecture, Data Model & Security Docs)

- **Task:** DOC-02 · Architecture docs
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo / cập nhật

1. [docs/architecture/architecture.md](../architecture/architecture.md) — Kiến trúc tổng thể (Mermaid diagram), cấu trúc workspace trên host, luồng desired/observed state, pipeline apply an toàn, locking/recovery và ranh giới module, tích hợp toàn bộ phát hiện thực tế từ 11 spikes (`SPK-01`…`SPK-11`).
2. [docs/architecture/data-model.md](../architecture/data-model.md) — ERD đầy đủ 11 bảng (`settings`, `runtimes`, `sites`, `site_secrets`, `allocations`, `mounts`, `site_mounts`, `jobs`, `job_steps`, `activity`, `backups` + `schema_migrations`) kèm quy tắc toàn vẹn và chiến lược migration.
3. [docs/architecture/security.md](../architecture/security.md) — Trust model, 5 trust boundaries, bảng phân tích **STRIDE Threat Model** gồm 12 mối đe dọa (`T-01`–`T-12`) ánh xạ trực tiếp tới Task IDs (bao gồm phát hiện `User: "<uid>:<uid>"` từ `SPK-09`) và checklist sign-off trước release.
4. [docs/architecture/decisions.md](../architecture/decisions.md) — Toàn bộ 17/17 ADR (`ADR-001`…`ADR-017`) đã chuyển sang trạng thái **Accepted** với bằng chứng đầy đủ.

## Kiểm chứng

- Kiểm tra liên kết nội bộ và trạng thái bảng ADR: 0 ADR còn trạng thái `Proposed`; mọi mitigation trong STRIDE đều gắn Task ID cụ thể.

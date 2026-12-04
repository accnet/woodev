# Evidence — ENV-01 (Development Environment Setup)

- **Task:** ENV-01 · Chuẩn bị môi trường phát triển
- **Agent:** Gemini (tiếp nhận toàn bộ plan theo chỉ dẫn trực tiếp của người dùng)
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

1. Khởi tạo Git repository `main` với `.gitignore` (`bin/`, `test-results/`, `node_modules/`, `*.db`, secrets, tmp workspaces) và commit đầu tiên chứa `plan.md`, `AGENTS.md`, `GEMINI.md`, `docs/`.
2. [scripts/dev-setup.sh](../../scripts/dev-setup.sh): Script cài đặt idempotent (không dùng `sudo`), tải vào thư mục tạm + xác minh SHA256 chính thức trước khi swap atomic vào `~/.local/go` và `~/.local/bin`:
   - Go `1.27.4` (`7226736c...24840`)
   - `templ v0.3.1118` (`9dbe3b1d...5bc8a`)
   - `tailwindcss v4.3.5` standalone CLI (`e47695ce...4d6cc`)
   - `golangci-lint v2.15.0` (`9b7fe6a6...ebcea`)
   - `@playwright/test` trong `e2e/` (`1.65.2`)
3. [e2e/package.json](../../e2e/package.json): Khai báo `@playwright/test` cho E2E/visual testing.

## Lệnh đã chạy & kết quả

```text
$ ./scripts/dev-setup.sh  # Pass 1 & Pass 2 (idempotency check)
[OK] Verified SHA256 for Go 1.27.4.
[OK] Verified SHA256 for templ v0.3.1118.
[OK] Verified SHA256 for tailwindcss v4.3.5.
[OK] Verified SHA256 for golangci-lint v2.15.0.
...
=== SECOND RUN ===
[SKIP] Go 1.27.4 already installed at /home/accnet/.local/go.
[SKIP] templ v0.3.1118 already installed.
[SKIP] tailwindcss v4.3.5 already installed.
[SKIP] golangci-lint v2.15.0 already installed.
[SKIP] Playwright already installed in .../e2e/node_modules.

=== Verification ===
go version go1.27.4 linux/amd64
v0.3.1118
≈ tailwindcss v4.3.5
golangci-lint has version 2.15.0 built with go1.27.0 ...
Version 1.65.2
```

## Chưa kiểm chứng

- Chưa chạy trình duyệt Playwright Chromium trên ứng dụng thực (sẽ kiểm chứng ở `FND-10` và `E2E-01`; `~/.cache/ms-playwright` đã có Chromium sẵn).
- Script hiện pin checksum cho `linux/amd64`; sẽ mở rộng `arm64` khi đóng gói release (`REL-02`).

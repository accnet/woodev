# WooDev — Test Strategy

> Nguồn: [/plan.md](../../plan.md) §12 · [Master Plan](../planning/plan.md) §10 · [Acceptance Tests](acceptance-tests.md)
> Cập nhật lần cuối: 2026-12-05

## 1. Test Pyramid & Công cụ

| Tầng | Lệnh chuẩn | Phạm vi & Mục tiêu | Môi trường |
|---|---|---|---|
| **Static & Boundary** | `make lint` | `golangci-lint`, `depguard` cấm `internal/web`/`internal/api` import `internal/docker`, cấm shell interpolation / `os.RemoveAll` ngoài `fsutil` / `chmod 777`. | Không cần Docker |
| **Unit Tests** | `make test` (`go test -race ./...`) | Config renderers (golden files), validation, state machines, Job Engine + Undo, Keyed Locks (50 job ngẫu nhiên chống deadlock), `fsutil` path traversal/symlink/atomic write, security middleware (Host/Origin/CSRF), typed error mapping, templ component render. | Không cần Docker |
| **Config Validation** | `go test -tags=integration ./internal/webserver ./internal/runtime ./internal/stack` | Ma trận template Nginx/FPM/Compose được validate thật bằng `nginx -t`, `php-fpm -t`, `docker compose config`. | Docker thật |
| **Integration Tests** | `make test-integration` (`go test -tags=integration -race ./...`) | Stack lifecycle, FPM pool apply + rollback, POSIX ACL + container fix-permissions, MariaDB provision/import/export, Valkey ACL isolation, WP-CLI install, terminal WS exec, safe delete, backup/restore round-trip. | Docker thật (project `woodev-test-<agent>-<rand>`, port ngẫu nhiên) |
| **Failure Injection** | `go test -tags=integration ./internal/site ./internal/jobs ./internal/stack` | Kill daemon subprocess giữa step provisioning → recovery; `docker stop` container đột ngột; chiếm port trước `up`; `custom.conf` / `custom.ini` hỏng cú pháp; dump SQL hỏng; xóa thư mục external mount trên host. | Docker thật |
| **E2E & Visual UI** | `make e2e` (Playwright + `axe-core`) | Toàn bộ luồng người dùng thật qua trình duyệt (onboarding, tạo WP/Woo, enable/disable, delete, services impact dialog, logs realtime, terminal WP-CLI, settings), chụp screenshot **Light + Dark** vào `test-results/` để review trực quan + 0 lỗi a11y Critical/Serious. | Daemon thật + Docker test project |
| **Resource Benchmark** | `scripts/bench.sh` (`SPK-11`, `HRD-07`) | Đo RAM/CPU idle với 1/5/10 site WP trên binary thật so với baseline. | Docker thật |
| **Manual Checklist** | `docs/testing/acceptance-tests.md` §3 | Xác nhận trên trình duyệt Windows (Chrome/Edge/Firefox `*.localhost`, khóa xanh HTTPS, PowerShell hosts helper) và kịch bản reboot WSL (`wsl --shutdown`). | Người dùng thực hiện |

## 2. Quy tắc an toàn bắt buộc khi chạy Test (`AGENTS.md` §7)

- Mọi integration/E2E test **bắt buộc** dùng compose project ngẫu nhiên `woodev-test-<agent>-<rand>`, workspace tạm trong `/tmp`, và port ngẫu nhiên trống (`net.Listen("tcp", "127.0.0.1:0")`).
- Tuyệt đối **không dùng** project tên `woodev` (dành cho instance thật của người dùng) và không đụng container không có label `dev.woodev.managed=true` (như `saas-*`, `fulfillment-core-*`).
- Cleanup sau mỗi test chỉ xóa container/network/volume mang đúng project test đó; cấm tuyệt đối `docker system/volume/image prune`.
- Không bao giờ sửa test để che giấu lỗi implementation; không skip test mà không ghi lý do trong `docs/evidence/<TASK-ID>.md`.

# Evidence — FND-05 (Typed In-Process Events Pub/Sub Bus)

- **Task:** FND-05 · Events pub/sub
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

- [internal/events/bus.go](../../internal/events/bus.go): Typed pub/sub bus cho 4 sự kiện chuẩn (`JobUpdated`, `SiteStatusChanged`, `ServiceStatusChanged`, `LogLine`), lọc theo topic (`jobs`, `sites`, `services`, `logs`), buffer per-subscriber, drop + log cảnh báo khi subscriber chậm mà không bao giờ block publisher.
- [internal/events/bus_test.go](../../internal/events/bus_test.go): Unit tests topic filtering, slow subscriber non-blocking + drop warning, và concurrent publish/subscribe/unsubscribe.

## Lệnh đã chạy & kết quả

- `./scripts/ci-local.sh ci`: `golangci-lint` 0 issues · `ok github.com/accnet/woodev/internal/events`.

## Chưa kiểm chứng

- Chưa chạy `-race` trực tiếp trên host do máy dev thiếu `gcc` (đã ghi `sudo dnf install -y make gcc` trong `Needs human`).

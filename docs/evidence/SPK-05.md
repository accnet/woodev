# Evidence — SPK-05 (Networking, Domains & Ports trên WSL2 — ADR-009, ADR-016)

- **Task:** SPK-05 · Networking, domains & ports trên WSL2 (ADR-009, ADR-016)
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 kernel 6.18.58.1 (NAT mode, default route `172.26.80.1`), AlmaLinux 9.8, Docker 29.9.1, Compose v5.6.0, `nginx:1.27-alpine`, `php:8.3-fpm` (`php 8.3.37`, `libcurl 8.14.1`), Playwright Chromium, project `woodev-test-gemini-spk05`.

## Lệnh đã chạy

```bash
./spikes/SPK-05/run.sh
```

## Ma trận kết quả

| Hạng mục | Kết quả | Chi tiết đo được |
|---|---|---|
| Host AlmaLinux 9.8 resolve `*.localhost` | **PASS (phát hiện IPv6-first)** | `getent ahosts shop.localhost` trả `::1` trước, `127.0.0.1` sau. Khi publish cả `127.0.0.1:<port>` lẫn `[::1]:<port>` + `listen [::]:<port>`, cả `curl` mặc định lẫn `curl -4` trả `HTTP 200` tức thời không cần sửa `/etc/hosts`. |
| Playwright Chromium (Linux WSL) mở `http://shop.localhost:<port>/` | **PASS** | `Chromium status=200 body={"ok":true,"http_host":"shop.localhost:<port>",...}` (zero-config). |
| Nginx listen cùng port với port publish | **PASS** | `127.0.0.1:24273->24273/tcp, [::1]:24273->24273/tcp`; URL giữ nguyên port ở cả trong lẫn ngoài container. |
| PHP/libcurl gọi `http://shop.localhost:<port>` **không** có fix (R19) | **XÁC NHẬN R19** | Dù Docker DNS resolve `gethostbyname(shop.localhost)=172.20.0.3`, `libcurl 8.14.1` vẫn ép về container loopback và fail ngay sau 0ms: `Failed to connect to shop.localhost port 24273 after 0 ms: Could not connect to server`. |
| PHP/libcurl gọi `http://shop.test:<port>` qua Docker network alias | **PASS** | `code=200 ip=172.20.0.3`, `http_host=shop.test:<port>`. |
| Phương án (a): mu-plugin `CURLOPT_CONNECT_TO` cho `*.localhost` | **PASS (CHỌN)** | `CURLOPT_CONNECT_TO = ["shop.localhost:<port>:nginx:<port>"]` trả `code=200 ip=172.20.0.3` với đúng `Host: shop.localhost:<port>`. Prototype nằm tại [spikes/SPK-05/woodev-loopback.php](../../spikes/SPK-05/woodev-loopback.php) (hook `http_api_curl` của WordPress). |
| Cập nhật network alias động không recreate nginx | **PASS (lưu ý `--alias nginx`)** | `docker network disconnect` + `docker network connect --alias nginx --alias <domains...>` giữ nguyên Container ID và PID (`29123 == 29123`), 0 recreate. **Bắt buộc giữ lại `--alias nginx`** vì `disconnect` xóa alias mặc định của service name. |
| Script Windows hosts helper cho `.test` | **Đã viết** | [spikes/SPK-05/windows-hosts-helper.ps1](../../spikes/SPK-05/windows-hosts-helper.ps1) — chỉ sửa block `# woodev begin` … `# woodev end`, tự tạo backup `.woodev.bak`. |

## Quyết định chốt cho ADR-009 & ADR-016

1. **Chọn phương án (a) — mu-plugin `woodev-loopback.php` (`CURLOPT_CONNECT_TO`)** cho `.localhost`: gọn nhẹ, hoạt động cho cả HTTP và HTTPS (giữ nguyên SNI & `Host` header), không cần tiến trình proxy phụ trong container PHP, do WooDev quản lý (có header `Managed-By: woodev`, gỡ khi xóa/đổi `.test`).
2. **Publish dual-stack loopback** (`127.0.0.1:<port>:<port>` và `[::1]:<port>:<port>` khi IPv6 khả dụng) + `listen [::]:<port>` trong Nginx vhost để tránh lỗi `Connection refused` trên các distro/trình duyệt resolve `*.localhost` sang `::1` trước.
3. **`DNS-01` network alias sync** luôn bảo toàn `--alias nginx` khi chạy `network disconnect`/`connect`.

## Chưa kiểm chứng (Needs human)

- Mở `http://shop.localhost:8080` từ trình duyệt Windows thật (Chrome, Edge, Firefox) trong cả NAT và mirrored networking mode.
- Chạy thử `spikes/SPK-05/windows-hosts-helper.ps1` bằng PowerShell Administrator cho `.test`.
- Kiểm chứng WP Site Health loopback trên bản WordPress thật sẽ chạy tự động trong integration test của `WP-01` / `DNS-01`.
- Đã ghi mục tương ứng vào `docs/planning/progress.md` → **Needs human**.

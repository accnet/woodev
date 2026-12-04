# Evidence — SPK-06 (Local Go CA & Trust Store — ADR-014)

- **Task:** SPK-06 · Local CA & trust store (ADR-014)
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 AlmaLinux 9.8, Go 1.27.4, Docker 29.9.1, `nginx:1.27-alpine`, `php:8.3-fpm`, project `woodev-test-gemini-spk06`.

## Lệnh đã chạy

```bash
./spikes/SPK-06/run.sh
```

## Kết quả kiểm thử

| Kịch bản | Kết quả | Chi tiết |
|---|---|---|
| Sinh Root CA + leaf cert bằng Go `crypto/x509` (ECDSA P-256, không `mkcert`) | **PASS** | `ca.key` mode `0600`; leaf cert thời hạn 397 ngày (< 398 ngày giới hạn trình duyệt); SAN gồm `demo.localhost`, `*.demo.localhost`, `demo.test`, `*.demo.test`; `openssl verify -CAfile ca.crt site.crt` → `OK`. |
| Host `curl --cacert ca.crt https://demo.localhost:<port>/` | **PASS** | `{"https":true,"host":"demo.localhost","tls":"TLSv1.3"}`. |
| PHP container trust CA (`update-ca-certificates`) + HTTPS loopback `.localhost` (`CURLOPT_CONNECT_TO` + `CURLOPT_SSL_VERIFYPEER=true`) | **PASS** | `PASS code=200 body={"https":true,"host":"demo.localhost","tls":"TLSv1.3"}` (giữ nguyên xác thực TLS strict + SNI). |
| PHP container HTTPS tới `demo.test` qua Docker alias | **PASS** | `PASS code=200 body={"https":true,"host":"demo.test","tls":"TLSv1.3"}`. |
| Khả dụng `certutil.exe` từ WSL2 | **PASS (read-only check)** | `/mnt/c/WINDOWS/system32/certutil.exe` truy cập trực tiếp từ WSL2; lệnh `certutil.exe -user -addstore Root` cài vào CurrentUser Root (không cần quyền UAC admin, chỉ hiện hộp thoại xác nhận Windows). |
| Hướng dẫn trust store cho Windows/AlmaLinux/Ubuntu/Firefox | **Đã viết** | [spikes/SPK-06/trust-helpers.md](../../spikes/SPK-06/trust-helpers.md). |

## Quyết định ADR-014

- **Trạng thái:** **Accepted** — Go `crypto/x509` ECDSA P-256 CA + leaf cert 397 ngày + auto-trust bên trong PHP container qua `/usr/local/share/ca-certificates/woodev-local-ca.crt` + `update-ca-certificates`.

## Chưa kiểm chứng (Needs human)

- Chạy `certutil.exe -user -addstore Root` và mở `https://demo.localhost:8443` trên Chrome/Edge Windows để xác nhận trực quan biểu tượng khóa xanh (ghi vào `progress.md` → **Needs human**, không tự thay đổi trust store theo `AGENTS.md` §7).

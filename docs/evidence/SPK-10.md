# Evidence — SPK-10 (MariaDB Import/Export Streaming)

- **Task:** SPK-10 · MariaDB import/export streaming
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 AlmaLinux 9.8 (12 CPU, 13.6 GiB RAM), Docker 29.9.1, `mariadb:11.4`, project `woodev-test-gemini-spk10`.

## Lệnh đã chạy

```bash
./spikes/SPK-10/run.sh
```

## Kết quả đo được

| Kịch bản | Kết quả | Số liệu / Chi tiết |
|---|---|---|
| Stream Import **1.0 GiB** SQL qua `docker exec -i` stdin (không copy file vào container) | **PASS** | `1024.4 MiB` trong **16.19s** → **63.3 MiB/s** (có byte progress mỗi 256 MiB: 64.6 / 65.2 / 65.6 / 63.3 MiB/s). |
| Stream Export **1.0 GiB** qua `mariadb-dump --single-transaction --quick --default-character-set=utf8mb4` stdout → gzip on-the-fly trên host | **PASS** | `1024.4 MiB` raw → `6.05 MiB` `.sql.gz` trong **9.03s** → **113.4 MiB/s**. |
| Bảo toàn charset `utf8mb4` (Tiếng Việt + emoji) | **PASS** | `Cửa hàng Tiếng Việt 🚀 (imported_v2)` nguyên vẹn 100%. |
| Hủy giữa chừng / file SQL lỗi cú pháp khi import vào DB tạm | **PASS** | MariaDB báo chính xác `ERROR 1064 (42000) at line 3`; `wp_prod` giữ nguyên `original_v1`; `DROP DATABASE wp_cancel_tmp` sạch hoàn toàn. |
| Đánh giá khả thi swap DB tạm → DB chính | **KHẢ THI (với lưu ý views/triggers)** | MariaDB không có `RENAME DATABASE`, nhưng một lệnh `RENAME TABLE wp_prod.t TO wp_old.t, wp_import_tmp.t TO wp_prod.t` hoán đổi toàn bộ bảng nguyên tử. **Lưu ý thiết kế `DB-11`:** nếu `information_schema` phát hiện `VIEW`/`TRIGGER`/`ROUTINE` trong DB tạm, fallback sang safety-backup + import trực tiếp vào `wp_prod` (tự restore nếu lỗi). |

## Chưa kiểm chứng

- Chưa test hủy giữa chừng bằng Go `context.Cancel` qua Engine API hijacked stream (kiểm chứng trong integration test của `DB-10`/`DB-11`).

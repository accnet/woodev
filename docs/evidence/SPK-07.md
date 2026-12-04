# Evidence — SPK-07 (Compose Selective Recreate & Mounts — ADR-003, ADR-008)

- **Task:** SPK-07 · Compose selective recreate & mounts (ADR-003, ADR-008)
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 AlmaLinux 9.8, Docker Engine 29.9.1, Compose v5.6.0, project `woodev-test-gemini-spk07`, 4 services (`nginx:1.27-alpine`, `php83`, `php83_b`, `mariadb:11.4`).

## Lệnh đã chạy

```bash
./spikes/SPK-07/run.sh
```

## Kết quả đo được

| Thao tác | Thời gian (`--wait`) | Container IDs trước → sau | Kết quả |
|---|---|---|---|
| Initial `up -d --wait` (gồm pull `mariadb:11.4` + InnoDB init) | **24,284 ms** | `nginx=80d3a03ffbdb`, `php83=1b1c54bbe316`, `php83_b=470e8cccd520`, `mariadb=a81b88c676c9` | **PASS** — mọi healthcheck xanh |
| Thêm bind mount chỉ vào `php83` → `up -d --wait` | **1,589 ms** | Chỉ `php83` đổi (`1b1c54bbe316` → `e2cbb6b7beda`); `nginx`, `php83_b`, `mariadb` **giữ nguyên 100%** | **PASS** — selective recreate chính xác; đọc được `/srv/ext/my-plugin/readme.txt` |
| Thêm bind mount vào `nginx` → `up -d --wait` (kèm HTTP probe mỗi 50ms) | **1,672 ms** (HTTP downtime thực tế: **405 ms**, 8/196 probe lỗi) | Chỉ `nginx` đổi (`80d3a03ffbdb` → `0e038d6e5c22`); `php83`, `php83_b`, `mariadb` **giữ nguyên 100%** | **PASS** — downtime ngắn (~0.4s), chấp nhận tốt với impact analysis + gom batch |
| Độ bền dữ liệu volume MariaDB & cách ly label | — | Row `persist_test.v = 'alive'` nguyên vẹn; 16 container ngoài WooDev (`saas-*`, `fulfillment-core-*`) không bị chạm | **PASS** |

## Quyết định ADR-003 & ADR-008

- **ADR-003:** **Accepted** — Compose CLI (`docker compose -p woodev -f <generated> up -d --wait --remove-orphans`) kết hợp Engine API cho observe/exec/signals.
- **ADR-008:** **Accepted** — `workspace/sites` mount 1 lần vào `/srv/sites` (thêm/xóa site 0 recreate); external repo mount thực hiện batch recreate (~1.6s, downtime HTTP ~0.4s) kèm impact analysis.

## Chưa kiểm chứng

- Chưa đo với 10+ external mounts cùng lúc hoặc trên Compose v2.x cũ hơn (kiểm chứng tương thích min version trong `FND-08` / `STK-02`).

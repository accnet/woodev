# Evidence — SPK-11 (Benchmark Tài Nguyên Shared LEMP vs Isolated Stacks)

- **Task:** SPK-11 · Benchmark tài nguyên
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 kernel 6.18.58.1, AlmaLinux 9.8, 12 CPU, 13.59 GiB RAM, Docker Engine 29.9.1, WordPress latest thật, project `woodev-test-gemini-spk11-*`.

## Lệnh đã chạy

```bash
./spikes/SPK-11/run.sh
```

## Bảng số liệu thực đo (`docker stats --no-stream`)

| Cấu hình | Số container | Tổng RAM (MiB) | Breakdown chính | Tổng CPU (idle) |
|---|---|---|---|---|
| **Shared LEMP — 1 WP site** (idle sau request) | 5 | **178.7 MiB** | MariaDB 89.9 · PHP 54.8 · Mailpit 20.8 · Nginx 9.7 · Valkey 3.5 | 3.54% (InnoDB bg flush) |
| **Shared LEMP — 5 WP sites** (idle sau requests) | 5 | **358.6 MiB** | MariaDB 99.6 · PHP 225.1 · Mailpit 20.4 · Nginx 10.1 · Valkey 3.5 | 1.46% |
| **Shared LEMP — 10 WP sites** (idle sau requests) | 5 | **508.5 MiB** | MariaDB 111.6 · PHP 361.7 · Mailpit 21.1 · Nginx 10.6 · Valkey 3.5 | 3.74% |
| **Baseline 10 stack độc lập** (10× nginx + 10× php + 10× mariadb, cold idle, chưa chạy WP/Valkey/Mailpit) | **30** | **1,054.1 MiB** | ~105 MiB / site (chủ yếu 10× InnoDB pool + 10× FPM master) | 0.22% |

## Phân tích & Kết luận

1. **Xác nhận tiền đề tiết kiệm tài nguyên (R16):** Với 10 website WordPress thật, kiến trúc Shared LEMP (đã tính cả Valkey + Mailpit + page cache sau khi giải nén/cài đặt 10 site WP trong cgroup PHP) tiêu thụ **508.5 MiB** trên **5 container**, so với **1,054.1 MiB** trên **30 container** ở mô hình độc lập (thậm chí chưa tính RAM PHP worker & InnoDB warm cache khi thực sự mở 10 site trên baseline, ước tính vượt 2 GiB). Tiết kiệm **>51.8% RAM** ngay ở trạng thái tối thiểu và giảm **6× số container**.
2. **Quan sát kỹ thuật cho `RT-01`/`RT-02`:** Phần tăng RAM của container `php` (54.8 → 225.1 → 361.7 MiB) đến từ Linux cgroup file page cache tích lũy khi `tar` + `wp-cli` giải nén 10 bộ WordPress trong cùng container (bộ nhớ reclaimable bởi kernel khi hệ thống cần), trong khi tiến trình `php-fpm` `pm=ondemand` idle chỉ tốn ~10.5 MiB như đã đo ở `SPK-02`. MariaDB chỉ tăng +21.7 MiB từ 1 lên 10 DB (89.9 → 111.6 MiB).

## Chưa kiểm chứng

- Đo lại với binary sản phẩm WooDev hoàn chỉnh (bao gồm daemon Go) ở **HRD-07** (P9).

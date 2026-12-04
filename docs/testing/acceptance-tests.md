# WooDev — Acceptance Tests (17 Kịch Bản Bắt Buộc)

> Nguồn: [/plan.md](../../plan.md) §12 · [User Flows](../product/user-flows.md) · [Test Strategy](test-strategy.md)
> Cập nhật lần cuối: 2026-12-05

Tài liệu ánh xạ đầy đủ **17 kịch bản bắt buộc kiểm chứng** từ yêu cầu gốc `/plan.md` §12 sang `Test ID`, `Phase`, `User Flow`, loại kiểm thử (Tự động vs Manual) và tiêu chí đạt.

---

## 1. Ma trận 17 Kịch Bản Bắt Buộc

| Test ID | Kịch bản bắt buộc (`/plan.md` §12) | Phase | Task kiểm chứng | User Flow | Loại | Tiêu chí đạt (Pass Criteria) |
|---|---|---|---|---|---|---|
| **AT-01** | Tạo nhiều website trên shared stack | P3 (MVP) | `SITE-03`, `E2E-01`, `REL-01` | `UF-02-H` | Integration + E2E | Tạo ≥3 site (WP + Woo) trên cùng 1 stack (5 container), tất cả trả HTTP 200 độc lập, dữ liệu DB/UID/pool tách biệt. |
| **AT-02** | Tạo đồng thời nhiều website | P3 (MVP) | `SITE-01`, `SITE-03`, `REL-01` | `UF-02-H` | Concurrency (`-race`) | Submit 3 job `site.create` song song → 0 deadlock, 0 trùng UID/DB/RedisDB, cả 3 đạt `ready` và truy cập được. |
| **AT-03** | Đổi PHP version mà không mất dữ liệu | P5 (v1.0) | `RT-11`, `HRD-05` | `UF-04-H`, `UF-04-F1` | Integration + E2E | Đổi site 8.3 → 8.1 → 8.3: `phpversion()` phản ánh đúng, bài viết/DB/uploads nguyên vẹn; site khác không ảnh hưởng; probe fail tự rollback về PHP cũ. |
| **AT-04** | Restart shared service | P2/P4 (MVP) | `STK-02`, `STK-04`, `REL-01` | `UF-03-F2` | Integration + E2E | UI hiển thị `ImpactAnalysisDialog` liệt kê site bị ảnh hưởng; restart `php-8.3` hoặc `mariadb` không recreate service khác, không mất dữ liệu, site trở lại `ready` ≤5s. |
| **AT-05** | Port đang bị chiếm dụng | P2/P4 (MVP) | `ONB-02`, `REL-01` | `UF-01-H`, `UF-01-F3` | Unit + Integration | Preflight phát hiện port bận (như 80/3306 trên máy dev) và gợi ý port trống (8080/8443…); nếu port bị chiếm giữa chừng ngay trước `up` → job báo lỗi rõ tiến trình đang giữ. |
| **AT-06** | Docker bị dừng đột ngột | P2/P4 (MVP) | `FND-08`, `STK-03`, `REL-01` | `UF-03-F2` | Integration | Container bị `docker stop` từ bên ngoài → UI đổi `stopped (unexpected)` và site báo `degraded` trong ≤3s; mất kết nối Docker daemon → trả `ErrExternal{Docker}` và tự nối lại watcher khi Docker lên lại. |
| **AT-07** | Panel bị tắt giữa quá trình provisioning | P1/P3/P4 (MVP) | `FND-07`, `SITE-03`, `REL-01` | `UF-02-F2` | Failure injection (subprocess `SIGKILL`) | `SIGKILL` daemon tại từng bước của `site.create` → khởi động lại daemon phát hiện job `interrupted` → resume sạch về `ready` hoặc rollback sạch không để lại DB/pool/vhost/thư mục mồ côi. |
| **AT-08** | Nginx configuration không hợp lệ | P3/P4 (MVP) | `WEB-02`, `REL-01` | `UF-03-F1` | Integration | Ghi lỗi cú pháp vào `conf/nginx/custom.conf` → `nginx -t` chặn apply, báo rõ dòng lỗi, bản cấu hình cũ vẫn phục vụ bình thường cho mọi site khác. |
| **AT-09** | PHP-FPM configuration không hợp lệ | P3/P4 (MVP) | `RT-03`, `REL-01` | `UF-03-F1` | Integration | Ghi lỗi cú pháp vào `conf/php/custom.ini` hoặc pool lỗi → `php-fpm -t` chặn trước swap (hoặc probe fail tự rollback + `USR2`), các site khác trên runtime không bị đánh sập. |
| **AT-10** | Database import thất bại | P6 (v1.0) | `DB-11`, `HRD-05` | `UF-05-F1` | Integration | Import file `.sql` hỏng cú pháp giữa chừng → báo đúng dòng lỗi, DB hiện tại nguyên vẹn 100% (nhờ DB tạm + safety backup). |
| **AT-11** | Permission denied | P3/P4 (MVP) | `FS-01`, `REL-01` | `UF-03-F3` | Integration | Sau WP cài plugin/upload, host sửa/xóa được; sau `chmod 644`/`unzip` gây lỗi ghi cho PHP → `fix-permissions` khôi phục quyền sạch không dùng `chmod 777` và không `sudo`. |
| **AT-12** | Source mount bị mất | P8 (v1.0) | `MNT-02`, `HRD-05` | — | Integration | Xóa hoặc đổi tên thư mục external repo trên host → site báo cảnh báo `mount_missing` rõ ràng trên UI/CLI, không làm crash shared stack hay ảnh hưởng site khác. |
| **AT-13** | Clear cache không ảnh hưởng website khác | P6 (v1.0) | `RDS-02`, `RDS-03`, `HRD-05` | — | Integration | Bật Redis/Valkey Object Cache cho Site A & Site B; flush cache Site A từ Panel, WP Admin và `wp cache flush` → cache Site A bị xóa, toàn bộ key của Site B nguyên vẹn 100%; `FLUSHALL` bị từ chối. |
| **AT-14** | Xóa website không làm mất repository bên ngoài | P3/P4/P8 (MVP+) | `FND-03`, `SITE-08`, `MNT-02`, `REL-01` | `UF-06-H`, `UF-06-F1` | Integration + E2E | Trong site có symlink và external mount trỏ tới thư mục/git repo ngoài workspace; xóa site yêu cầu gõ slug → thư mục site bị xóa sạch, toàn bộ file trong repo bên ngoài nguyên vẹn 100%. |
| **AT-15** | Restore từ backup | P7 (v1.0) | `BKP-02`, `BKP-03`, `HRD-05` | `UF-05-H`, `UF-05-F2` | Integration + E2E | Tạo full backup (verify SHA-256) → sửa bài viết/file trên site → Restore in-place (tự tạo safety backup + xác nhận gõ slug) → dữ liệu DB & files khớp 100% trạng thái lúc backup; restore backup hỏng checksum bị chặn. |
| **AT-16** | Recreate container không mất dữ liệu | P2/P4 (MVP) | `STK-02`, `REL-01` | `UF-01-H` | Integration | Recreate `mariadb`, `php-8.3`, `nginx` (hoặc thêm external mount) → toàn bộ dữ liệu DB volume, uploads và cấu hình site vẫn nguyên vẹn và site truy cập bình thường. |
| **AT-17** | Khởi động lại toàn bộ máy tính / WSL | P2/P4 (MVP) | `ONB-06`, `REL-01`, `REL-02` | `UF-01-H` | **Manual checklist** | Người dùng chạy `wsl --shutdown` (hoặc reboot máy) → mở lại WSL, `woodev.service` (systemd user unit) tự chạy, stack tự reconcile lên `healthy`, mở lại website WordPress hoạt động bình thường. |

---

## 2. Phân bổ theo Mốc Phát Hành

- **MVP (`v0.1`, `REL-01`):** Bắt buộc xanh **11 kịch bản** (`AT-01`, `AT-02`, `AT-04`, `AT-05`, `AT-06`, `AT-07`, `AT-08`, `AT-09`, `AT-11`, `AT-14`, `AT-16`) tự động + **1 kịch bản manual** (`AT-17`).
- **Release (`v1.0`, `HRD-05`):** Bắt buộc xanh toàn bộ **17/17 kịch bản** (bổ sung `AT-03`, `AT-10`, `AT-12`, `AT-13`, `AT-15`).

## 3. Manual Verification Checklist (WSL2 / Windows — `Needs human`)

1. **`AT-17` Reboot / `wsl --shutdown`:** Sau khi bật autostart (`woodev.service`), chạy `wsl --shutdown` từ PowerShell, mở lại terminal WSL → kiểm tra `systemctl --user status woodev`, `woodev status`, và truy cập site trong trình duyệt.
2. **Windows Browsers (`SPK-05`, `SPK-06`):** Mở `http://<site>.localhost:8080` và `https://<site>.localhost:8443` (sau khi cài CA bằng `certutil.exe -user -addstore Root`) trên Chrome, Edge và Firefox trên Windows; kiểm tra SSE realtime và Terminal xterm.js WebSocket hoạt động ổn định.

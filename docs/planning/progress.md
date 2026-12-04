# Progress

## Trạng thái hiện tại (2026-12-05)

- Phase: **P0 — Discovery** (chưa bắt đầu spike).
- Đã xong: phân tích yêu cầu, khảo sát môi trường, master plan, ADR draft, task breakdown, risk register.
- Tiếp theo: ENV-01 → chạy song song SPK-01, SPK-02, SPK-05, SPK-07 (critical path) và DOC-01/DOC-03.

## Môi trường dev đã khảo sát

| Hạng mục | Kết quả |
|---|---|
| Kernel | 6.18.58.1-microsoft-standard-WSL2, x86_64, 12 CPU, 13 GiB RAM |
| Distro | AlmaLinux 9.8, systemd bật (`/etc/wsl.conf`) |
| Docker | Engine 29.9.1 native, cgroup v2, overlayfs, user trong group `docker` |
| Compose | v5.6.0 |
| Go | **chưa cài** (blocker cho FND, giải quyết bởi ENV-01) |
| Node | v22.23.3 (cho Playwright) |
| Port bận | 80 (nginx host), 3306 (MariaDB host); php-fpm host cũng đang chạy |
| Containers khác | `saas-*` (đang chạy), `fulfillment-core-*` (dừng) — không được động tới |
| Workspace | `/home` ext4, 863 GB trống |

## Quyết định của người dùng

| Ngày | Chủ đề | Quyết định | Ảnh hưởng |
|---|---|---|---|
| 2026-12-05 | Web port | **8080 / 8443** mặc định; WooDev chạy song song nginx/MariaDB trên host, không đụng tới chúng | ADR-016 Accepted; ONB-02 |
| 2026-12-05 | Domain suffix | **`.localhost` mặc định**; `.test` là tùy chọn (có hosts helper). Thay đổi so với yêu cầu gốc §F05 (`.test`) — đã được người dùng chấp thuận | ADR-009 Revised; SPK-05, DNS-01, ONB-04, SITE-01, SPK-06; R3, R19 |
| 2026-12-05 | Ownership fallback | Nếu SPK-01 thất bại: **dừng và hỏi người dùng**, không tự chuyển `shared-uid` | ADR-004; SPK-01 |
| 2026-12-05 | Merge policy | Agent **tự merge `--ff-only`** vào `main` khi đạt DoD; review chéo cuối mỗi phase | AGENTS.md §4 |

## Open questions

_(Không có câu hỏi mở. Agent thêm câu hỏi mới vào đây kèm đề xuất mặc định.)_

## Needs human

Việc agent không được tự làm (sudo, Windows admin, reboot, xác nhận bằng browser Windows). Người dùng làm xong thì đánh dấu Done.

| Ngày | Task | Việc cần làm | Script/hướng dẫn | Trạng thái |
|---|---|---|---|---|

## Handoffs

| Ngày | Từ → Đến | Task | Yêu cầu | Trạng thái |
|---|---|---|---|---|

## Nhật ký

| Ngày | Task | Kết quả | Bằng chứng |
|---|---|---|---|
| 2026-12-05 | Planning | Tạo plan.md, tasks.md, risks.md, decisions.md, progress.md | docs/ |
| 2026-12-05 | Planning | Người dùng chốt 4 quyết định (port, domain, ownership fallback, merge); cập nhật AGENTS.md, plan.md, decisions.md (ADR-004/009/016), tasks.md (SPK-01/05/06, ONB-02/04, SITE-01, DNS-01), risks.md (R3, thêm R19) | Mục "Quyết định của người dùng" |

# WooDev — User Flows

> Nguồn: [requirements.md](requirements.md) · [features.md](features.md) · [decisions.md](../architecture/decisions.md)
> Cập nhật lần cuối: 2026-12-05

Tài liệu mô tả 6 luồng người dùng cốt lõi (`UF-01`–`UF-06`). Mỗi luồng định nghĩa rõ **Preconditions**, **Happy Path**, và tối thiểu **2 Failure Paths** (kèm cơ chế phục hồi) để tham chiếu trực tiếp từ Thiết kế UI (`docs/design/ui-contracts.md`) và Acceptance Tests (`docs/testing/acceptance-tests.md`).

---

## UF-01 — Onboarding (First-Run Setup)

**Mục tiêu:** Đưa người dùng từ máy sạch (hoặc máy dev đã có dịch vụ host chiếm port 80/3306) tới trạng thái Shared LEMP Stack `healthy` và sẵn sàng tạo website đầu tiên.
**Tác nhân:** Developer (qua Web UI First-Run Wizard hoặc CLI `woodev init`).
**Preconditions:** Binary `woodev` đã cài; chưa có cấu hình khởi tạo hoàn chỉnh trong `state/woodev.db`.

### Happy Path (`UF-01-H`)
1. Người dùng chạy `woodev open` (hoặc `woodev serve` rồi mở URL bootstrap `/auth?token=...`).
2. Hệ thống phát hiện chưa hoàn tất onboarding → điều hướng tới **First-Run Setup Wizard**.
3. **Bước 1 — System Preflight:** Hệ thống tự chạy kiểm tra (OS/WSL2, Docker Engine, Compose version, quyền socket, disk trống, SELinux, systemd). Hiển thị danh sách check dạng bảng với badge `Pass` / `Warn` / `Blocker`.
   - Ví dụ trên máy dev chuẩn: port 80/3306 đang bận được đánh dấu `Warn` (không phải `Blocker`) với ghi chú WooDev sẽ chạy song song trên port riêng.
4. **Bước 2 — Configuration:** Người dùng xác nhận hoặc chỉnh:
   - Workspace path (mặc định `~/WooDev`).
   - HTTP / HTTPS ports (mặc định `8080` / `8443` — tự động gợi ý port trống kế tiếp nếu bận).
   - Domain suffix mặc định (`.localhost` mặc định; tùy chọn `.test`).
   - Default PHP runtime (ví dụ `PHP 8.3`).
   - Auto-start stack (tùy chọn bật systemd user unit nếu có systemd).
5. **Bước 3 — Initialize Stack:** Người dùng bấm **Initialize WooDev**.
   - Hệ thống tạo cấu trúc thư mục workspace + chạy ACL self-test + lưu settings vào SQLite.
   - Gửi job `stack.init` qua Job Engine: build image PHP mặc định (nếu chưa có), render `compose.yaml`, chạy `docker compose up -d --wait` (nginx, php mặc định, mariadb, redis, mailpit), chờ toàn bộ healthcheck xanh.
   - Giao diện hiển thị tiến độ từng bước realtime qua SSE (người dùng có thể refresh trình duyệt mà vẫn nối lại tiến độ job hiện tại).
6. Job hoàn tất `succeeded` → hiển thị tóm tắt stack healthy → chuyển người dùng sang trang **Websites** (empty state kèm CTA **Create your first website**).

### Failure Paths
- **`UF-01-F1` — Docker daemon chưa chạy hoặc thiếu quyền truy cập socket:**
  - *Triệu chứng:* Preflight báo check `docker.reachable` là `Blocker`.
  - *Hành vi hệ thống:* Nút **Continue** bị `disabled`. Hiển thị lệnh khắc phục chính xác theo distro (ví dụ `sudo systemctl enable --now docker` hoặc `sudo usermod -aG docker $USER`) và nút **Re-check**.
  - *Phục hồi:* Sau khi người dùng khắc phục và bấm **Re-check**, check chuyển `Pass`, nút **Continue** mở lại.
- **`UF-01-F2` — Workspace nằm trên `/mnt/c` (drvfs) hoặc FS không hỗ trợ POSIX ACL:**
  - *Triệu chứng:* Khi người dùng chọn đường dẫn trong `/mnt/*` hoặc chạy ACL self-test thất bại.
  - *Hành vi hệ thống:* Validate inline chặn tiếp tục, giải thích lý do kỹ thuật (hiệu năng thấp, thiếu inotify/POSIX ACL) và gợi ý đường dẫn Linux ext4 mặc định (`~/WooDev`).
  - *Phục hồi:* Người dùng đổi đường dẫn về phân vùng Linux → self-test pass → tiếp tục bình thường.
- **`UF-01-F3` — Port bị chiếm giữa chừng (race condition) hoặc build PHP image lỗi do mất mạng:**
  - *Triệu chứng:* Job `stack.init` fail tại bước `build.php` hoặc `compose.up`.
  - *Hành vi hệ thống:* Hiển thị lỗi cụ thể (tên tiến trình đang giữ port nếu đọc được, hoặc đoạn cuối build log). Workspace settings chưa bị hỏng; giữ nguyên wizard tại bước 3 kèm nút **Change Ports / Edit Config** hoặc **Retry**.
  - *Phục hồi:* Người dùng đổi port hoặc kiểm tra mạng rồi bấm **Retry**; các bước đã xong (như tạo thư mục, layer Docker đã cache) được tái sử dụng idempotent.

---

## UF-02 — Create Website (WordPress / WooCommerce)

**Mục tiêu:** Tạo một website WordPress hoặc WordPress + WooCommerce hoạt động đầy đủ, chỉnh sửa được code trên host ngay lập tức.
**Preconditions:** Shared stack đang ở trạng thái `healthy` (hoặc sẵn sàng khởi động).

### Happy Path (`UF-02-H`)
1. Tại trang **Websites**, người dùng bấm **New Website** (hoặc phím tắt).
2. Nhập tên website (ví dụ `My Shop`). Hệ thống tự gợi ý slug (`my-shop`) và domain (`my-shop.localhost`, hoặc `.test` theo setting) và validate inline qua HTMX (kiểm tra định dạng, trùng lặp, tên dành riêng).
3. Chọn loại site: **WordPress** hoặc **WordPress + WooCommerce**.
4. *(Tùy chọn)* Mở rộng mục **Advanced Options**: chọn WP version, PHP runtime, Admin username/email, bật sẵn `WP_DEBUG`.
5. Bấm **Create Website**.
6. Hệ thống tạo job `site.create` dưới lock (`runtime:<id>` R-lock / write khi apply pool, `site:<slug>` W-lock), trả về tiến độ inline (và hiện trong Bottom Drawer → Activity) mà không khóa toàn bộ giao diện — người dùng vẫn có thể duyệt trang khác hoặc tạo thêm site khác song song.
7. Các bước tuần tự chạy:
   1. Validate & cấp phát tài nguyên trong transaction SQLite (`UID`, `DBName`, `DBUser`, `RedisDB`).
   2. Tạo thư mục `sites/<slug>/{public,logs,tmp,conf/{nginx,php}}` & áp POSIX default ACL.
   3. Tạo database & user riêng trên MariaDB.
   4. Render & apply PHP-FPM pool (`php-fpm -t` → atomic swap → `USR2` → probe).
   5. Render & apply Nginx vhost (`nginx -t` → atomic swap → reload → probe) + gắn network alias.
   6. Cài WordPress bằng WP-CLI dưới UID site (dùng core zip cache nếu có) + cài mu-plugin loopback (cho `.localhost`) + cài WooCommerce (nếu chọn) + cấu hình `WP_DEBUG`.
   7. Chạy HTTP health check tới domain của site → chuyển trạng thái sang `ready`.
8. Job hoàn tất: hiển thị thông báo thành công kèm mật khẩu admin sinh ngẫu nhiên (cho phép sao chép), liên kết **Open Site**, **Open WP Admin**, **Open in IDE**, và chuyển tới trang **Site Details → Overview**.

### Failure Paths
- **`UF-02-F1` — Tải WordPress/WooCommerce thất bại do mất mạng (và chưa có cache):**
  - *Triệu chứng:* Bước `wp.install` trả lỗi `ErrExternal{WP-CLI}` do không tải được archive.
  - *Hành vi hệ thống:* Job chuyển sang chạy **Undo theo thứ tự ngược**: gỡ vhost + reload Nginx → gỡ FPM pool + reload FPM → drop DB & user vừa tạo → `SafeRemoveAll(sites/<slug>)` → giải phóng allocations trong DB. Trạng thái job chuyển `rolled_back` kèm thông điệp lỗi rõ ràng và gợi ý kiểm tra mạng.
  - *Phục hồi:* Không còn thư mục/DB/pool mồ côi. Khi có mạng lại, người dùng bấm **Retry** hoặc tạo lại với cùng slug mà không bị báo trùng.
- **`UF-02-F2` — Panel daemon bị tắt đột ngột giữa lúc provisioning (ví dụ đang ở bước tạo DB hoặc cài WP):**
  - *Triệu chứng:* Tiến trình `woodev` dừng khi job đang ở trạng thái `running`.
  - *Hành vi hệ thống:* Khi daemon khởi động lại, crash recovery phát hiện job `running` → đánh dấu `interrupted` → kiểm tra các step: nếu mọi step còn lại `Resumable` thì tự động resume; nếu không thì chạy `Undo` để dọn sạch về trạng thái nhất quán và ghi sự kiện vào Activity.
  - *Phục hồi:* Người dùng mở lại panel thấy rõ trạng thái cuối (`ready` sau resume hoặc `rolled_back` kèm nút Retry), không phải dọn tay trong Docker hay SQLite.
- **`UF-02-F3` — Shared stack (MariaDB hoặc PHP runtime) đang dừng khi bấm tạo site:**
  - *Triệu chứng:* Precondition check phát hiện service phụ thuộc không `healthy`.
  - *Hành vi hệ thống:* Từ chối chạy job ngay với lỗi `ErrPrecondition`, chỉ rõ service nào đang dừng kèm nút hành động **Start Stack** ngay trong banner lỗi.

---

## UF-03 — Debug Lỗi Website

**Mục tiêu:** Nhanh chóng tìm ra nguyên nhân khi website gặp lỗi HTTP 500/502, lỗi PHP, lỗi WP plugin hoặc lỗi cấu hình Nginx/PHP custom.
**Preconditions:** Đã có ít nhất 1 website đang tồn tại trong WooDev.

### Happy Path (`UF-03-H`)
1. Người dùng phát hiện website gặp lỗi (trang trả 500/502 hoặc badge trên bảng **Websites** chuyển `error` / `degraded`).
2. Nhấn vào website để mở **Site Details**:
   - Header hiển thị tách biệt **Site Status** và **Shared Service Health** (xác nhận ngay xem lỗi do site hay do MariaDB/PHP container đang dừng).
3. Tại tab **Overview**, người dùng bật nhanh toggle `WP_DEBUG` và `WP_DEBUG_LOG` (hệ thống gọi `wp config set` không sửa file bằng regex).
4. Chuyển sang tab **Logs** (hoặc mở **Bottom Drawer → Logs** để theo dõi song song khi sửa code):
   - Chọn nguồn log: `WP debug.log`, `PHP-FPM pool error`, `Nginx error`, hoặc `Nginx access`.
   - Bật **Follow**, lọc theo mức `ERROR` hoặc từ khóa, xem dòng stack trace được highlight.
5. Mở **Bottom Drawer → Terminal** (hoặc bấm nút **WP-CLI**): terminal kết nối trực tiếp vào PHP container dưới **UID của site** tại `/srv/sites/<slug>/public`. Người dùng chạy `wp plugin status`, `wp eval`, hoặc sửa lỗi trực tiếp trong IDE trên host (nhờ POSIX ACL không bị lỗi permission).
6. Reload website trong trình duyệt → log hết lỗi, health badge quay về `ready`.

### Failure Paths
- **`UF-03-F1` — Lỗi do người dùng viết sai cú pháp trong `conf/nginx/custom.conf` hoặc `conf/php/custom.ini`:**
  - *Triệu chứng:* Khi apply cấu hình, `nginx -t` hoặc `php-fpm -t` trả mã lỗi khác 0.
  - *Hành vi hệ thống:* Pipeline **từ chối swap**, tự động rollback về bản cấu hình hợp lệ gần nhất; các website khác trên cùng stack tiếp tục chạy bình thường không bị ảnh hưởng. UI hiển thị chính xác đường dẫn file custom và số dòng báo lỗi từ `nginx -t`/`php-fpm -t`.
  - *Phục hồi:* Người dùng mở file custom trong IDE, sửa lỗi cú pháp, rồi bấm **Re-apply / Retry**.
- **`UF-03-F2` — Lỗi xảy ra do shared service (ví dụ MariaDB) bị dừng bất ngờ từ bên ngoài:**
  - *Triệu chứng:* `docker stop` làm MariaDB tắt; WordPress báo `Error establishing a database connection`.
  - *Hành vi hệ thống:* Trong ≤3 giây, Docker watcher cập nhật trạng thái MariaDB thành `stopped (unexpected)` và toàn bộ site phụ thuộc đổi thành `degraded: database service stopped` (thay vì báo lỗi riêng lẻ gây hiểu nhầm).
  - *Phục hồi:* Người dùng nhấn liên kết sang **Services** (hoặc bấm **Start MariaDB**), service khởi động lại `healthy` và mọi site tự chuyển về `ready`.
- **`UF-03-F3` — Lỗi quyền file (Permission Denied) sau khi giải nén hoặc dùng công cụ làm hẹp ACL mask:**
  - *Triệu chứng:* PHP báo không ghi được vào `wp-content/uploads` hoặc host IDE báo không lưu được file.
  - *Hành vi hệ thống:* Gợi ý/cung cấp hành động **Fix Permissions** (Site Details → Settings hoặc `woodev site fix-permissions <slug>`).
  - *Phục hồi:* Job chạy áp lại default ACL chuẩn cho thư mục site một cách idempotent mà không dùng `chmod 777`.

---

## UF-04 — Đổi Phiên Bản PHP (Switch PHP Version) *(v1.0)*

**Mục tiêu:** Chuyển một website từ phiên bản PHP hiện tại (ví dụ PHP 8.3) sang phiên bản khác (ví dụ PHP 8.1) để kiểm thử tương thích mà không làm mất dữ liệu hay gián đoạn các website khác.
**Preconditions:** Website đang tồn tại; phiên bản PHP đích đã được cài đặt (hoặc cài mới từ trang **Runtimes**).

### Happy Path (`UF-04-H`)
1. *(Nếu runtime đích chưa cài)* Người dùng vào trang **Runtimes**, chọn phiên bản PHP cần cài (ví dụ `PHP 8.1`), bấm **Install Runtime**. Job build image + thêm service vào `compose.yaml` + selective `up -d php-8.1 --wait` chạy với tiến độ SSE (không recreate container PHP/MariaDB khác).
2. Người dùng mở **Site Details → PHP** (hoặc chạy `woodev php set <slug> 8.1`).
3. Chọn PHP Runtime mới từ dropdown; UI hiển thị bản xem trước thay đổi (cấu hình pool hiện tại sẽ được giữ nguyên, dữ liệu & DB không đổi).
4. Bấm **Switch PHP Version**.
5. Hệ thống chạy job `site.switch_php` dưới lock (`runtime:old`, `runtime:new`, `site:<slug>`):
   1. Render và áp dụng pool của site trên runtime đích (`php-fpm -t` → swap → `USR2` → probe).
   2. Cập nhật Nginx vhost trỏ `fastcgi_pass` sang upstream runtime đích (`nginx -t` → swap → reload).
   3. Chạy HTTP health probe xác nhận website phản hồi hợp lệ trên runtime mới.
   4. Gỡ pool của site khỏi runtime cũ + reload runtime cũ.
   5. Cập nhật `runtime_id` trong SQLite.
6. Giao diện cập nhật runtime mới; toàn bộ source code, uploads và database vẫn nguyên vẹn.

### Failure Paths
- **`UF-04-F1` — Health probe thất bại trên PHP mới (ví dụ plugin/theme gây fatal error trên PHP 8.4 hoặc pool không phản hồi):**
  - *Triệu chứng:* Bước HTTP probe trả 500/502 hoặc timeout sau khi đổi upstream.
  - *Hành vi hệ thống:* Job tự động **rollback**: chuyển Nginx upstream quay về runtime cũ (pool cũ vẫn chưa bị xóa ở bước 3), reload Nginx, gỡ pool vừa tạo ở runtime mới. Ghi rõ log lỗi PHP mới vào Job detail.
  - *Phục hồi:* Website quay về chạy bình thường trên PHP cũ không mất dữ liệu; người dùng xem lỗi trong Logs để xử lý mã nguồn trước khi thử lại.
- **`UF-04-F2` — Cố gỡ một PHP runtime vẫn còn website đang sử dụng:**
  - *Triệu chứng:* Người dùng bấm **Remove** tại trang **Runtimes** cho phiên bản đang có 2 website gắn vào.
  - *Hành vi hệ thống:* Impact analysis chặn xóa trực tiếp, liệt kê chính xác danh sách 2 website đang phụ thuộc và yêu cầu chuyển các website đó sang runtime khác (hoặc xóa chúng) trước khi gỡ runtime.
  - *Phục hồi:* Không có website nào rơi vào trạng thái mồ côi runtime.

---

## UF-05 — Backup & Restore *(v1.0)*

**Mục tiêu:** Sao lưu an toàn database/source của website, kiểm tra tính toàn vẹn và khôi phục lại trạng thái trước đó khi cần mà không gây mất dữ liệu ngoài ý muốn.
**Preconditions:** Website tồn tại; thư mục `backups/` khả dụng và đủ dung lượng trống.

### Happy Path (`UF-05-H`)
1. **Tạo Backup:** Người dùng mở trang **Backups** (hoặc tab Database/Overview của site), bấm **Create Backup**, chọn website và loại backup (`Full`, `Database only`, `Files only`).
2. Hệ thống chạy job `backup.create`:
   - Stream `mariadb-dump --single-transaction` qua exec gzip (nếu gồm DB).
   - Nén `sites/<slug>/public` (nếu gồm Files); **tự động loại trừ** các repository mount ngoài workspace và chỉ ghi tham chiếu mount vào `manifest.json`.
   - Tính SHA-256 checksum từng thành phần, ghi gói backup ra file tạm rồi `atomic rename` vào `backups/`.
   - Chạy bước verify tự động để xác nhận gói hợp lệ.
3. **Restore Backup:** Người dùng chọn 1 bản backup từ bảng **Backups**, bấm **Restore** và chọn chế độ:
   - *Restore in-place (ghi đè site hiện có)*: Hệ thống hiển thị hộp thoại xác nhận nguy hiểm (tóm tắt những gì sẽ bị ghi đè + cam kết tạo **Safety Backup** tự động trước khi chạy), yêu cầu người dùng gõ slug site để xác nhận.
   - *Restore as new site*: Nhập slug/domain mới.
4. Job `backup.restore` chạy: verify checksum gói backup → tạo safety backup (nếu in-place) → khôi phục files + `fix-permissions` → import DB vào DB tạm/khôi phục → chạy `wp search-replace` (nếu đổi domain) → HTTP health check.
5. Hoàn tất: website quay về đúng trạng thái thời điểm backup; nếu có external mount bị thiếu đường dẫn, UI hiển thị cảnh báo rõ để người dùng gắn lại.

### Failure Paths
- **`UF-05-F1` — File backup hoặc file SQL dump bị hỏng / sai checksum giữa chừng:**
  - *Triệu chứng:* Bước verify phát hiện sai checksum trong `manifest.json` hoặc câu lệnh SQL gặp lỗi cú pháp/EOF khi import.
  - *Hành vi hệ thống:* Hủy ngay thao tác restore trước khi thay đổi DB chính (hoặc tự động khôi phục từ Safety Backup vừa tạo nếu xảy ra ở bước cuối), hiển thị chính xác mã lỗi/dòng lỗi SQL.
  - *Phục hồi:* Website giữ nguyên 100% trạng thái trước khi bấm Restore; không bao giờ bị mất cả dữ liệu cũ lẫn dữ liệu mới.
- **`UF-05-F2` — Panel bị tắt hoặc hết dung lượng ổ đĩa giữa lúc đang tạo backup:**
  - *Triệu chứng:* Job `backup.create` bị ngắt giữa bước dump hoặc nén tar.
  - *Hành vi hệ thống:* Do ghi ra file tạm (`.tmp`) và chỉ rename sau khi đóng gói + checksum xong, bảng **Backups** không bao giờ hiển thị bản backup nửa vời là "hợp lệ". Recovery dọn file `.tmp` mồ côi và báo lỗi thiếu dung lượng / gián đoạn rõ ràng.
  - *Phục hồi:* Người dùng giải phóng dung lượng đĩa và tạo lại backup an toàn.

---

## UF-06 — Delete Website

**Mục tiêu:** Xóa hoàn toàn một website khỏi WooDev (DB, FPM pool, Nginx vhost, thư mục trong workspace) mà tuyệt đối không gây tổn hại tới dữ liệu hay repository bên ngoài workspace.
**Preconditions:** Website tồn tại trong registry WooDev.

### Happy Path (`UF-06-H`)
1. Từ bảng **Websites** (menu hành động) hoặc **Site Details → Settings**, người dùng bấm **Delete Website**.
2. Hệ thống mở **ConfirmDestructive Dialog**:
   - Liệt kê rõ những gì **sẽ bị xóa**: thư mục `~/WooDev/sites/<slug>`, database `wp_<slug>`, user DB, FPM pool, Nginx vhost.
   - Liệt kê rõ những gì **sẽ ĐƯỢC GIỮ NGUYÊN**: các external plugin/theme repositories đang mount (chỉ gỡ symlink) và các bản backup đã lưu trong `backups/`.
   - Tùy chọn checkbox **Export database before deleting** (mặc định bật ở v1.0; ở MVP dump nhanh SQL vào `backups/`).
   - Ô nhập bắt buộc gõ chính xác `<slug>` của website mới kích hoạt nút **Delete Permanently**.
3. Người dùng gõ đúng `<slug>` và bấm **Delete Permanently**.
4. Hệ thống chạy job `site.delete` dưới W-lock `site:<slug>`:
   1. *(Nếu chọn)* Export nhanh DB vào `backups/`.
   2. Gỡ Nginx vhost + network alias và reload Nginx.
   3. Gỡ PHP-FPM pool và reload runtime.
   4. Drop database `wp_<slug>` và user `u_<slug>` (xác minh thuộc registry WooDev).
   5. Gỡ các symlink external mounts (không chạm vào target ngoài workspace).
   6. Xóa thư mục `sites/<slug>` bằng `fsutil.SafeRemoveAll` (không follow symlink, không vượt `st_dev` mount boundary; xử lý file thuộc UID site qua ACL hoặc helper giới hạn đúng thư mục).
   7. Giải phóng allocations và xóa bản ghi site khỏi SQLite.
5. Job hoàn tất → toast thông báo đã xóa thành công (kèm đường dẫn file SQL export nếu đã chọn) → danh sách **Websites** cập nhật realtime qua SSE.

### Failure Paths
- **`UF-06-F1` — Phát hiện symlink hoặc bind mount trỏ ra ngoài workspace bên trong thư mục site:**
  - *Triệu chứng:* Developer từng tự tạo symlink `wp-content/plugins/my-repo -> /home/user/projects/my-repo` hoặc đang có external mount.
  - *Hành vi hệ thống:* `fsutil.SafeRemoveAll` chỉ unlink bản thân symlink, **không đi vào thư mục đích** và chặn mọi bước vượt ra ngoài root `~/WooDev/sites/<slug>` hoặc khác `st_dev`.
  - *Phục hồi:* Thư mục site được dọn sạch hoàn toàn trong khi `/home/user/projects/my-repo` còn nguyên vẹn 100%.
- **`UF-06-F2` — MariaDB container đang dừng hoặc lỗi permission trên một số file do user tự `chmod` tay:**
  - *Triệu chứng:* Bước drop DB không kết nối được MariaDB hoặc bước xóa file gặp `EACCES`.
  - *Hành vi hệ thống:* Job dừng tại bước lỗi, chuyển site sang trạng thái `deleting (failed)` thay vì xóa bản ghi DB registry sớm (tránh để lại rác không quản lý được). Hiển thị nguyên nhân cụ thể (ví dụ "MariaDB is stopped — start MariaDB and retry delete") kèm nút **Retry Delete**.
  - *Phục hồi:* Sau khi khởi động lại MariaDB (hoặc chạy `fix-permissions`), người dùng bấm **Retry Delete**; các bước đã xóa trước đó được bỏ qua idempotent và quá trình xóa hoàn tất sạch sẽ.
